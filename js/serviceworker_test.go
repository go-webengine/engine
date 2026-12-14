// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// coiSWServer serves a page with no COOP/COEP headers of its own, plus a
// ServiceWorker script implementing exactly the coi-serviceworker polyfill's
// own pattern: install -> skipWaiting, activate -> clients.claim, fetch ->
// respondWith(fetch(request).then(response injecting COOP/COEP)). Mirrors
// https://github.com/gzuidhof/coi-serviceworker's own documented shape,
// trimmed to what this test needs.
func coiSWServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page.html":
			w.Write([]byte("<html><body>hi</body></html>"))
		case "/sw.js":
			w.Write([]byte(`
				self.addEventListener('install', function(e) {
					self.skipWaiting();
				});
				self.addEventListener('activate', function(e) {
					self.clients.claim();
				});
				self.addEventListener('fetch', function(e) {
					if (e.request.cache === 'only-if-cached' && e.request.mode !== 'same-origin') {
						return;
					}
					e.respondWith(
						fetch(e.request).then(function(response) {
							if (response.headers.get('Cross-Origin-Embedder-Policy')) {
								return response;
							}
							var newHeaders = new Headers(response.headers);
							newHeaders.set('Cross-Origin-Embedder-Policy', 'require-corp');
							newHeaders.set('Cross-Origin-Opener-Policy', 'same-origin');
							return new Response('', {
								status: response.status,
								statusText: response.statusText,
								headers: newHeaders,
							});
						})
					);
				});
			`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// runSWPage runs script against a page served by srv at /page.html (no
// CrossOriginIsolated forced, unlike runJSCOI — the whole point is proving
// the real registration+fetch-interception path flips it, never
// Options.CrossOriginIsolated or Engine.ForceCrossOriginIsolated).
func runSWPage(t *testing.T, srv *httptest.Server, script string) (*dom.Node, []string, Result) {
	t.Helper()
	root, err := dom.Parse(page(script))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var logs []string
	res := Run(root, Options{
		PageURL:   srv.URL + "/page.html",
		UserAgent: "TestUA/1.0",
		Client:    http.DefaultClient,
		Timeout:   3 * time.Second,
		Log:       func(s string) { logs = append(logs, s) },
	})
	return root, logs, res
}

// TestServiceWorkerFetchInterceptionMakesCrossOriginIsolatedTrue is the
// required real end-to-end case: register() -> install/activate ->
// location.reload() -> the SW's own "fetch" listener intercepts the reload,
// injects COOP/COEP via a genuinely fetched-and-rebuilt Response, and that
// flips window.crossOriginIsolated to true through dispatchReloadFetchEvent
// (serviceworker.go) — never through Options.CrossOriginIsolated (left
// unset here) or Engine.ForceCrossOriginIsolated (not used by this package
// at all).
func TestServiceWorkerFetchInterceptionMakesCrossOriginIsolatedTrue(t *testing.T) {
	srv := coiSWServer(t)
	_, logs, res := runSWPage(t, srv, `
		console.log('before=' + window.crossOriginIsolated);
		navigator.serviceWorker.register('/sw.js').then(function(reg) {
			console.log('registered');
			location.reload();
			console.log('after=' + window.crossOriginIsolated);
		}, function(err) {
			console.log('register-failed: ' + err);
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "before=false", "registered", "after=true")
}

// TestServiceWorkerNotRegisteredLeavesCrossOriginIsolatedFalse is the
// required unchanged-behaviour case: with no ServiceWorker registered at
// all, location.reload() stays exactly the no-op it always was, and
// crossOriginIsolated stays false — no crash, no change.
func TestServiceWorkerNotRegisteredLeavesCrossOriginIsolatedFalse(t *testing.T) {
	srv := coiSWServer(t)
	_, logs, res := runSWPage(t, srv, `
		console.log('before=' + window.crossOriginIsolated);
		location.reload();
		console.log('after=' + window.crossOriginIsolated);
		console.log('hasSAB=' + (typeof SharedArrayBuffer));
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "before=false", "after=false", "hasSAB=undefined")
}

// runawaySWServer serves a page plus a ServiceWorker script whose top-level
// body never returns — proving the session watchdog (session.go) reaches
// into reg.swb.vm, a *goja.Runtime separate from the page's own b.vm, and
// not just b.vm itself.
func runawaySWServer(t *testing.T, swBody string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page.html":
			w.Write([]byte("<html><body>hi</body></html>"))
		case "/runaway-sw.js":
			w.Write([]byte(swBody))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// runSWPageExpectingPromptReturn runs script against srv with a short budget
// and fails if Run itself does not return within a generous safety margin —
// guarding the test itself against hanging forever if the watchdog fix
// regresses, rather than letting a broken build wedge the test binary.
func runSWPageExpectingPromptReturn(t *testing.T, srv *httptest.Server, script string) Result {
	t.Helper()
	root, err := dom.Parse(page(script))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	start := time.Now()
	done := make(chan Result, 1)
	go func() {
		done <- Run(root, Options{
			PageURL:   srv.URL + "/page.html",
			UserAgent: "TestUA/1.0",
			Client:    http.DefaultClient,
			Timeout:   40 * time.Millisecond,
		})
	}()
	select {
	case res := <-done:
		if el := time.Since(start); el > 2*time.Second {
			t.Fatalf("watchdog did not interrupt the runaway ServiceWorker promptly, took %v", el)
		}
		return res
	case <-time.After(2 * time.Second):
		t.Fatal("Run never returned: the ServiceWorker's own VM was not interrupted by the watchdog")
		return Result{}
	}
}

// TestServiceWorkerWatchdogInterruptsRunawayTopLevelScript is the watchdog
// gap this PR closes: before the fix, b.serviceWorker was only published
// AFTER the SW's top-level script finished running, so a script that never
// returns (synchronously nested under swRegister, itself called from the
// page's own script) ran on its own goja.Runtime that the session watchdog
// never touched, and Run would hang forever past its own Options.Timeout.
func TestServiceWorkerWatchdogInterruptsRunawayTopLevelScript(t *testing.T) {
	srv := runawaySWServer(t, `while (true) {}`)
	res := runSWPageExpectingPromptReturn(t, srv, `
		navigator.serviceWorker.register('/runaway-sw.js');
	`)
	if res.ScriptsFailed < 1 {
		t.Fatalf("expected the page script to fail once its own budget/interrupt propagates, got %+v", res)
	}
}

// TestServiceWorkerWatchdogInterruptsRunawayLifecycleListener covers the
// same gap one layer down: an "install" listener that never returns runs via
// dispatchLifecycle -> reg.swb.callSafely, again on reg.swb.vm, not b.vm.
func TestServiceWorkerWatchdogInterruptsRunawayLifecycleListener(t *testing.T) {
	srv := runawaySWServer(t, `
		self.addEventListener('install', function(e) {
			while (true) {}
		});
	`)
	runSWPageExpectingPromptReturn(t, srv, `
		navigator.serviceWorker.register('/runaway-sw.js');
	`)
}

// TestServiceWorkerWatchdogInterruptsSecondRunawayListener covers the gap the
// above two tests, each exercising only ONE runaway callback, could not: the
// watchdog's own timer (session.go) fires exactly ONCE. dispatchLifecycle
// (serviceworker.go) used to call callSafely once per listener in a loop with
// no b.expired() check between iterations, so a first listener whose own
// callSafely clears the already-fired interrupt (ClearInterrupt, js.go) could
// leave nothing armed for a second runaway listener dispatched right after
// it, on the same budget. Both "install" and "activate" listeners here run
// away, so without dispatchLifecycle's own pre-call b.expired() check
// (serviceworker.go) the second one would hang with the budget already spent
// and no interrupt left to catch it.
func TestServiceWorkerWatchdogInterruptsSecondRunawayListener(t *testing.T) {
	srv := runawaySWServer(t, `
		self.addEventListener('install', function(e) {
			while (true) {}
		});
		self.addEventListener('activate', function(e) {
			while (true) {}
		});
	`)
	runSWPageExpectingPromptReturn(t, srv, `
		navigator.serviceWorker.register('/runaway-sw.js');
	`)
}

// TestServiceWorkerSelfRegistrationReflectsLifecycleState covers
// self.registration (installServiceWorkerGlobals/swRegister,
// serviceworker.go): the SW's own regObj, built on reg.swb's runtime, starts
// with installing/waiting/active all null during "install" and flips active
// to the SW's own absolute script URL only once install has fully resolved
// -- distinct from (and built on a different *goja.Runtime than) the
// page-side registration object navigator.serviceWorker.register()'s own
// promise resolves with. self.registration.scope is also distinct from the
// page-side reg.scope: it reads swb.opt.PageURL, which swRegister rebinds to
// the SW's own resolved script URL (serviceworker.go:151), not the
// registering page's URL.
func TestServiceWorkerSelfRegistrationReflectsLifecycleState(t *testing.T) {
	srv := runawaySWServer(t, `
		self.addEventListener('install', function(e) {
			console.log('install-scope=' + self.registration.scope);
			console.log('install-installing=' + self.registration.installing);
			console.log('install-waiting=' + self.registration.waiting);
			console.log('install-active=' + self.registration.active);
			self.registration.update().then(function() {
				console.log('updated');
			});
		});
		self.addEventListener('activate', function(e) {
			console.log('activate-active=' + self.registration.active);
			self.registration.unregister().then(function(ok) {
				console.log('unregistered=' + ok);
			});
		});
	`)
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/runaway-sw.js').then(function(reg) {
			console.log('page-scope=' + reg.scope);
			console.log('page-active=' + reg.active);
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	scriptURL := srv.URL + "/runaway-sw.js"
	mustHave(t, logs,
		"install-scope="+scriptURL,
		"install-installing=null", "install-waiting=null", "install-active=null",
		"updated",
		"activate-active="+scriptURL,
		"unregistered=true",
		"page-scope="+srv.URL+"/page.html",
		"page-active="+scriptURL,
	)
}

// TestServiceWorkerScopeHasLocationAndURL covers self.location and self.URL
// (installServiceWorkerGlobals, serviceworker.go): before this fix,
// ServiceWorkerGlobalScope had neither, so a real SW script using either (a
// relative URL resolved via `new URL(path, self.location.href)`, the
// standard pattern) threw a ReferenceError and never reached install/
// activate. Both must resolve against the SW's own script URL, not the
// registering page's.
func TestServiceWorkerScopeHasLocationAndURL(t *testing.T) {
	srv := runawaySWServer(t, `
		self.addEventListener('install', function(e) {
			console.log('href=' + self.location.href);
			console.log('resolved=' + new URL('other.json', self.location.href).href);
		});
	`)
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/runaway-sw.js');
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs,
		"href="+srv.URL+"/runaway-sw.js",
		"resolved="+srv.URL+"/other.json",
	)
}

// TestServiceWorkerControllerChangeFiresOnceAcrossRepeatedClaim covers
// claimController's own b.swController == reg guard (serviceworker.go:105):
// per its own doc comment, a second clients.claim() call on an
// already-controlled page must be a no-op, so a page's controllerchange
// listener fires exactly once even though the SW's activate handler here
// calls clients.claim() twice.
func TestServiceWorkerControllerChangeFiresOnceAcrossRepeatedClaim(t *testing.T) {
	srv := runawaySWServer(t, `
		self.addEventListener('activate', function(e) {
			self.clients.claim();
			self.clients.claim();
		});
	`)
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.addEventListener('controllerchange', function() {
			console.log('controllerchange-fired');
		});
		navigator.serviceWorker.register('/runaway-sw.js').then(function(reg) {
			console.log('controller=' + navigator.serviceWorker.controller);
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	count := 0
	for _, l := range logs {
		if strings.Contains(l, "controllerchange-fired") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("controllerchange fired %d times, want exactly 1 (clients.claim() must be idempotent); logs=%v", count, logs)
	}
	mustHave(t, logs, "controller="+srv.URL+"/runaway-sw.js")
}

// TestServiceWorkerWatchdogInterruptsSecondRunawayControllerChangeListener is
// claimController's own copy (serviceworker.go:110-114) of the same
// dispatch-loop gap TestServiceWorkerWatchdogInterruptsSecondRunawayListener
// and TestServiceWorkerWatchdogInterruptsSecondRunawayFetchListener each cover
// for their own loops: without claimController's own pre-call b.expired()
// check, a first runaway controllerchange listener's callSafely would clear
// the already-fired interrupt and leave a second runaway one to hang
// unbounded on the same spent budget.
func TestServiceWorkerWatchdogInterruptsSecondRunawayControllerChangeListener(t *testing.T) {
	srv := runawaySWServer(t, `
		self.addEventListener('activate', function(e) {
			self.clients.claim();
		});
	`)
	runSWPageExpectingPromptReturn(t, srv, `
		navigator.serviceWorker.addEventListener('controllerchange', function() { while (true) {} });
		navigator.serviceWorker.addEventListener('controllerchange', function() { while (true) {} });
		navigator.serviceWorker.register('/runaway-sw.js');
	`)
}

// TestServiceWorkerWatchdogInterruptsSecondRunawayFetchListener is the same
// gap as the above, one dispatch loop over: dispatchReloadFetchEvent
// (serviceworker.go) has its own copy of the pre-call b.expired() check, in
// its own loop over "fetch" listeners, independent of dispatchLifecycle's.
// Two runaway "fetch" listeners, triggered by location.reload() after a
// normal (non-runaway) install/activate, prove that loop's own check is
// load-bearing: without it, the first listener's callSafely would clear the
// already-fired interrupt and leave the second one to hang unbounded on the
// same spent budget.
func TestServiceWorkerWatchdogInterruptsSecondRunawayFetchListener(t *testing.T) {
	srv := runawaySWServer(t, `
		self.addEventListener('install', function(e) {
			self.skipWaiting();
		});
		self.addEventListener('activate', function(e) {
			self.clients.claim();
		});
		self.addEventListener('fetch', function(e) {
			while (true) {}
		});
		self.addEventListener('fetch', function(e) {
			while (true) {}
		});
	`)
	runSWPageExpectingPromptReturn(t, srv, `
		navigator.serviceWorker.register('/runaway-sw.js').then(function(reg) {
			location.reload();
		});
	`)
}
