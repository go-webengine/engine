// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dop251/goja"

	"github.com/go-webengine/engine/dom"
)

// isolatingSW answers every navigation with the headers that make the page
// cross-origin isolated. It never claims its clients.
const isolatingSW = `
	self.addEventListener('fetch', function(e) {
		e.respondWith(Promise.resolve(new Response('', {headers: {
			'Cross-Origin-Opener-Policy': 'same-origin',
			'Cross-Origin-Embedder-Policy': 'require-corp',
		}})));
	});
`

// claimingSW is isolatingSW, claiming the page once active.
const claimingSW = isolatingSW + `
	self.addEventListener('activate', function() { self.clients.claim(); });
`

// swLogs keeps the page's own console lines of logs, without their level.
func swLogs(logs []string) []string {
	var out []string
	for _, l := range logs {
		if i := strings.Index(l, "T:"); i >= 0 {
			out = append(out, l[i+len("T:"):])
		}
	}
	return out
}

// wantSWLogs fails unless the lines the scripts logged as 'T:…' are want.
func wantSWLogs(t *testing.T, logs []string, want ...string) {
	t.Helper()
	if got := swLogs(logs); !slices.Equal(got, want) {
		t.Fatalf("logged %q, want %q; logs=%v", got, want, logs)
	}
}

// --- Runaway scripts: Run must return shortly after its budget ---

func TestServiceWorkerRunawayScriptsAreInterrupted(t *testing.T) {
	const loop = `while (true) {}`
	for _, tc := range []struct {
		name, page string
		scripts    map[string]string
	}{
		{
			name:    "worker unregisters itself first",
			page:    `navigator.serviceWorker.register('/sw.js');`,
			scripts: map[string]string{"/sw.js": `self.registration.unregister();` + loop},
		},
		{
			name: "worker claims first and the page registers another",
			page: `navigator.serviceWorker.addEventListener('controllerchange', function() {
				navigator.serviceWorker.register('/other.js');
			});
			navigator.serviceWorker.register('/sw.js');`,
			scripts: map[string]string{
				"/sw.js":    `self.addEventListener('activate', function() { self.clients.claim(); ` + loop + ` });`,
				"/other.js": ``,
			},
		},
		{
			name: "two workers replace each other for ever",
			page: `var n = 0;
			navigator.serviceWorker.addEventListener('controllerchange', function() {
				navigator.serviceWorker.register(n++ % 2 ? '/sw.js' : '/other.js');
			});
			navigator.serviceWorker.register('/sw.js');`,
			scripts: map[string]string{"/sw.js": claimingSW, "/other.js": claimingSW},
		},
		{
			name: "response header getter",
			page: `navigator.serviceWorker.register('/sw.js').then(function() { location.reload(); });`,
			scripts: map[string]string{"/sw.js": `self.addEventListener('fetch', function(e) {
				e.respondWith(Promise.resolve({headers: {get: function() { ` + loop + ` }}}));
			});`},
		},
		{
			name: "response header getter after a runaway listener",
			page: `navigator.serviceWorker.register('/sw.js').then(function() { location.reload(); });`,
			scripts: map[string]string{"/sw.js": `self.addEventListener('fetch', function(e) {
				e.respondWith(Promise.resolve({get headers() { ` + loop + ` }}));` + loop + `
			});`},
		},
		{
			name:    "worker registered by a dedicated Worker",
			page:    `new Worker('/worker.js');`,
			scripts: map[string]string{"/worker.js": `navigator.serviceWorker.register('/sw.js');`, "/sw.js": loop},
		},
		{
			// upgradeElement used to clear the spent interrupt, leaving the
			// second constructor with nothing to stop it.
			name: "two custom element constructors",
			page: `document.body.innerHTML = '<x-a></x-a><x-a></x-a>';
			customElements.define('x-a', class extends HTMLElement { constructor() { super(); ` + loop + ` } });`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runSWPageExpectingPromptReturn(t, swServerWithPaths(t, tc.scripts), tc.page)
		})
	}
}

// TestCallbackDoesNotRunOnceContextCancelled: the watchdog interrupts only
// once, so a callback starting later must not clear that away.
func TestCallbackDoesNotRunOnceContextCancelled(t *testing.T) {
	b := newTestWorkerBinder()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b.opt.Ctx = ctx
	v, err := b.vm.RunString(`(function() { while (true) {} })`)
	if err != nil {
		t.Fatal(err)
	}
	fn, _ := goja.AssertFunction(v)
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.callSafely(fn, goja.Undefined())
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		b.vm.Interrupt("test over")
		t.Fatal("the callback ran although the context was cancelled")
	}
}

func TestInServiceWorkerReturnsPanicAsError(t *testing.T) {
	b, swb := newTestWorkerBinder(), newTestWorkerBinder()
	err := b.inServiceWorker(swb, func() error {
		if b.runningServiceWorker != swb {
			t.Error("the worker is not reachable by an interrupt while it runs")
		}
		panic("boom")
	})
	if err == nil || err.Error() != "service worker panic: boom" {
		t.Fatalf("err = %v, want service worker panic: boom", err)
	}
	if b.runningServiceWorker != nil {
		t.Fatal("the worker is still marked as running")
	}
}

// --- Reload replay ---

// TestServiceWorkerReloadReplaysPageAsFreshlyLoaded requests the reload at
// each moment a page can: the replay sees the isolated page, and each of the
// two passes gets its own lifecycle events, delivered once.
func TestServiceWorkerReloadReplaysPageAsFreshlyLoaded(t *testing.T) {
	for _, tc := range []struct{ name, request string }{
		{"controllerchange", `
			navigator.serviceWorker.addEventListener('controllerchange', function() { location.reload(); });
			navigator.serviceWorker.register('/claiming.js');`},
		{"timer", `
			navigator.serviceWorker.register('/sw.js');
			setTimeout(function() { location.reload(); }, 10);`},
		{"load listener", `
			navigator.serviceWorker.register('/sw.js');
			window.addEventListener('load', function() { location.reload(); });`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := swServerWithPaths(t, map[string]string{"/sw.js": isolatingSW, "/claiming.js": claimingSW})
			_, logs, res := runSWPage(t, srv, `
				console.log('T:pass ' + crossOriginIsolated);
				document.addEventListener('DOMContentLoaded', function() { console.log('T:ready'); });
				window.addEventListener('load', function() { console.log('T:load'); });
				if (!crossOriginIsolated) {`+tc.request+`}`)
			wantSWLogs(t, logs, "pass false", "ready", "load", "pass true", "ready", "load")
			if res.ScriptsRun != 2 || res.ScriptsFailed != 0 {
				t.Fatalf("ScriptsRun=%d ScriptsFailed=%d, want 2 and 0; logs=%v", res.ScriptsRun, res.ScriptsFailed, logs)
			}
		})
	}
}

// TestServiceWorkerReloadDuringScriptsDropsPreviousPage requests the reload
// from the first script itself, so everything that pass left behind is still
// pending when it is replayed. Each "new" line is the control showing that
// the "old" one of the same kind would have been logged.
func TestServiceWorkerReloadDuringScriptsDropsPreviousPage(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{"/sw.js": isolatingSW, "/worker.js": ``})
	root, err := dom.Parse(page(`
		var age = crossOriginIsolated ? 'new' : 'old';
		(function(age) {
			document.addEventListener('ping', function() { console.log('T:' + age + ' listener'); });
			document.body.onclick = function() { console.log('T:' + age + ' handler'); };
			new MutationObserver(function() { console.log('T:' + age + ' observer'); }).observe(document.body, {childList: true});
			customElements.define('x-a', class extends HTMLElement {});
			setTimeout(function() { console.log('T:' + age + ' timer'); }, 0);
		})(age);
		if (age === 'old') {
			new Worker('/worker.js');
			navigator.serviceWorker.register('/sw.js').then(function() { location.reload(); });
		} else {
			console.log('T:controller ' + (navigator.serviceWorker.controller === location.origin + '/sw.js'));
			document.dispatchEvent(new Event('ping'));
			document.body.dispatchEvent(new Event('click'));
			document.body.appendChild(document.createElement('p'));
		}`))
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	sess := Begin(root, Options{
		PageURL: srv.URL + "/page.html",
		Client:  http.DefaultClient,
		Timeout: 3 * time.Second,
		Log:     func(s string) { logs = append(logs, s) },
	})
	defer sess.Close()
	sess.RunInitial()

	got := swLogs(logs)
	slices.Sort(got)
	want := []string{"controller true", "new handler", "new listener", "new observer", "new timer"}
	if !slices.Equal(got, want) {
		t.Fatalf("logged %q, want %q; logs=%v", got, want, logs)
	}
	if res := sess.Result(); res.ScriptsFailed != 0 {
		t.Fatalf("the replay failed: %+v logs=%v", res, logs)
	}
	if n := len(sess.b.workers); n != 1 {
		t.Fatalf("%d Workers, want the first pass's one", n)
	}
	select {
	case <-sess.b.workers[0].stopCh:
	default:
		t.Fatal("the first pass's Worker was not told to stop")
	}
}

// TestRunPendingReplaysReload covers a reload requested between two of the
// host's calls, and the cap on it: no replay and no second round of lifecycle
// events once it is reached.
func TestRunPendingReplaysReload(t *testing.T) {
	root, err := dom.Parse(page(`
		console.log('T:pass');
		window.addEventListener('load', function() { console.log('T:load'); });`))
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	sess := Begin(root, Options{PageURL: testURL, Timeout: 3 * time.Second, Log: func(s string) { logs = append(logs, s) }})
	defer sess.Close()
	sess.RunInitialScripts()

	// Before the page has had its lifecycle events, the replay owes it none.
	if sess.RunPending() {
		t.Fatal("RunPending reported work with nothing pending")
	}
	wantSWLogs(t, logs, "pass")
	sess.DispatchLifecycle()
	wantSWLogs(t, logs, "pass", "load")

	sess.b.coiReloadRequested = true
	if !sess.RunPending() {
		t.Fatal("RunPending did not report the replayed script")
	}
	wantSWLogs(t, logs, "pass", "load", "pass", "load")

	sess.b.coiReloadRequested = true
	if sess.RunPending() {
		t.Fatal("RunPending replayed past the cap")
	}
	wantSWLogs(t, logs, "pass", "load", "pass", "load")
	mustHave(t, logs, "coi reload replay cap reached")
}

func TestReloadBeforeLifecycleOwesNoEvents(t *testing.T) {
	root, err := dom.Parse(page(`window.addEventListener('load', function() { console.log('T:load'); });`))
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	sess := Begin(root, Options{PageURL: testURL, Timeout: 3 * time.Second, Log: func(s string) { logs = append(logs, s) }})
	defer sess.Close()
	sess.RunInitialScripts()
	sess.b.coiReloadRequested = true
	sess.RunPending()
	wantSWLogs(t, logs)
	sess.DispatchLifecycle()
	wantSWLogs(t, logs, "load")
}

// TestServiceWorkerReloadLogsOnlyAFailedDispatch: none of these answers
// isolates the page, but only the one whose script throws is a failure, and
// only it is reported. The others are ordinary answers: a "reload: " line for
// one of them would mean that reading it panicked.
func TestServiceWorkerReloadLogsOnlyAFailedDispatch(t *testing.T) {
	for _, tc := range []struct{ name, respond, want string }{
		{"headers getter throws", `e.respondWith(Promise.resolve({get headers() { throw new Error('boom'); }}));`, "boom"},
		{"no answer", ``, ""},
		{"answer is not an object", `e.respondWith(Promise.resolve('text'));`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := swServerWithPaths(t, map[string]string{"/sw.js": `
				self.addEventListener('fetch', function(e) { console.log('T:fetch'); ` + tc.respond + ` });`})
			_, logs, _ := runSWPage(t, srv, `
				console.log('T:pass');
				navigator.serviceWorker.register('/sw.js').then(function() {
					location.reload();
					console.log('T:isolated ' + crossOriginIsolated);
				});`)
			wantSWLogs(t, logs, "pass", "fetch", "isolated false")
			var reported []string
			for _, l := range logs {
				if strings.HasPrefix(l, "engine: reload: ") {
					reported = append(reported, l)
				}
			}
			if tc.want == "" && len(reported) != 0 {
				t.Fatalf("an ordinary answer was reported as a failure: %q", reported)
			}
			if tc.want != "" && (len(reported) != 1 || !strings.Contains(reported[0], tc.want)) {
				t.Fatalf("reported %q, want one line naming %q; logs=%v", reported, tc.want, logs)
			}
		})
	}
}

// --- register() ---

func TestServiceWorkerRegisterSameScriptAndScopeAgain(t *testing.T) {
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
	}))
	defer srv.Close()
	_, logs, _ := runSWPage(t, srv, `
		var sw = navigator.serviceWorker, first;
		sw.register('/sw.js').then(function(reg) {
			first = reg;
			return sw.register('/sw.js');
		}).then(function(reg) {
			console.log('T:same script ' + (reg === first));
			return sw.register('/sw.js', {scope: '/sub/'});
		}).then(function(reg) {
			console.log('T:other scope ' + (reg === first));
			return first.unregister();
		}).then(function(done) {
			console.log('T:replaced unregister ' + done);
			return sw.register('/sw.js', {scope: '/sub/'});
		}).then(function(reg) {
			return reg.unregister();
		}).then(function(done) {
			console.log('T:current unregister ' + done);
		});`)
	wantSWLogs(t, logs, "same script true", "other scope false", "replaced unregister false", "current unregister true")
	if n := fetches.Load(); n != 2 {
		t.Fatalf("the script was fetched %d times, want once per scope", n)
	}
}

func TestServiceWorkerRegisterInsideRegisterIsRejected(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{"/a.js": ``, "/b.js": ``})
	_, logs, _ := runSWPage(t, srv, `
		var sw = navigator.serviceWorker;
		sw.register('/a.js', {get scope() {
			sw.register('/b.js').catch(function(e) { console.log('T:' + e.name + ': ' + e.message); });
			return '/';
		}}).then(function(reg) {
			return sw.register('/b.js');
		}).then(function(reg) { console.log('T:afterwards ' + reg.active); });`)
	wantSWLogs(t, logs,
		"InvalidStateError: a ServiceWorker registration is already in progress",
		"afterwards "+srv.URL+"/b.js")
}

func TestServiceWorkerScopeOption(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{"/dir/sw.js": `console.log('T:worker ' + self.registration.scope);`})
	_, logs, _ := runSWPage(t, srv, `
		function show(reg) { console.log('T:page ' + reg.scope); }
		navigator.serviceWorker.register('/dir/sw.js').then(show).then(function() {
			return navigator.serviceWorker.register('/dir/sw.js', {scope: 'sub/'});
		}).then(show).then(function() {
			return navigator.serviceWorker.register('/dir/sw.js', {scope: undefined});
		}).then(show);`)
	wantSWLogs(t, logs,
		"worker "+srv.URL+"/dir/", "page "+srv.URL+"/dir/",
		"worker "+srv.URL+"/sub/", "page "+srv.URL+"/sub/",
		"worker "+srv.URL+"/dir/", "page "+srv.URL+"/dir/")
}

// TestServiceWorkerFailedRegisterKeepsPrevious: the first worker still
// answers the reload.
func TestServiceWorkerFailedRegisterKeepsPrevious(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{"/sw.js": isolatingSW, "/bad.js": `throw new Error('bad');`})
	_, logs, _ := runSWPage(t, srv, `
		if (crossOriginIsolated) {
			console.log('T:isolated');
		} else {
			navigator.serviceWorker.register('/sw.js').then(function() {
				return navigator.serviceWorker.register('/bad.js');
			}).catch(function() {
				console.log('T:rejected');
				location.reload();
			});
		}`)
	wantSWLogs(t, logs, "rejected", "isolated")
}

func TestServiceWorkerClaimBeforeActivationIsRejected(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{"/sw.js": `
		self.addEventListener('install', function() {
			self.clients.claim().catch(function(e) { console.log('T:' + e.name + ': ' + e.message); });
		});`})
	_, logs, _ := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw.js').then(function() {
			console.log('T:controller ' + navigator.serviceWorker.controller);
		});`)
	wantSWLogs(t, logs, "InvalidStateError: only an active ServiceWorker can claim clients", "controller null")
}

// --- Worker shutdown ---

// TestCloseInterruptsWorkerStuckInScript: Close must not leave the worker's
// goroutine spinning in an endless loop.
func TestCloseInterruptsWorkerStuckInScript(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{"/worker.js": `onmessage = function() { while (true) {} };`})
	root, err := dom.Parse(page(`new Worker('/worker.js').postMessage(1);`))
	if err != nil {
		t.Fatal(err)
	}
	sess := Begin(root, Options{PageURL: srv.URL + "/page.html", Client: http.DefaultClient, Timeout: 300 * time.Millisecond})
	sess.RunInitial()
	if n := len(sess.b.workers); n != 1 {
		sess.Close()
		t.Fatalf("%d Workers, want 1", n)
	}
	w := sess.b.workers[0]
	sess.Close()
	select {
	case <-w.done:
	case <-time.After(2 * time.Second):
		t.Fatal("the Worker is still running after Close")
	}
}
