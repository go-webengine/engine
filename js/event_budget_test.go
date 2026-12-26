// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// budgetSession opens a session on html and runs its scripts.
func budgetSession(t *testing.T, html string, opt Options) (sess *Session, root *dom.Node, logs *[]string) {
	t.Helper()
	root, err := dom.Parse(html)
	if err != nil {
		t.Fatal(err)
	}
	logs = new([]string)
	if opt.PageURL == "" {
		opt.PageURL = testURL
	}
	opt.Log = func(s string) { *logs = append(*logs, s) }
	sess = Begin(root, opt)
	t.Cleanup(sess.Close)
	sess.RunInitial()
	return sess, root, logs
}

// spend ends the session's own budget, as time would.
func spend(sess *Session) { sess.b.setBudget(time.Now().Add(-time.Second), false) }

// within fails the test if fn has not returned after 20 s.
func within(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("%s did not return", what)
	}
}

// TestLateEventReload: a reload asked for by an event that arrives after the
// page's budget is replayed, and the page still answers events afterwards.
func TestLateEventReload(t *testing.T) {
	sess, root, logs := budgetSession(t, page(`
		console.log('T:pass');
		document.body.addEventListener('click', function() { console.log('T:click'); });`),
		Options{Timeout: time.Minute})
	spend(sess)

	// With no event to lend a budget, the request waits and nothing is lost.
	sess.b.coiReloadRequested = true
	sess.RunPending()
	wantSWLogs(t, *logs, "pass")

	body := dom.Find(root, "body")
	sess.Dispatch(body, "click", EventInit{Bubbles: true})
	if !sess.RunPending() {
		t.Fatal("RunPending did not report the replayed script")
	}
	wantSWLogs(t, *logs, "pass", "click", "pass")
	sess.Dispatch(body, "click", EventInit{Bubbles: true})
	wantSWLogs(t, *logs, "pass", "click", "pass", "click")
	if !sess.Expired() {
		t.Fatal("the event's budget outlasted the call it was lent to")
	}
}

// TestLateEventTimers: what an event leaves pending runs under its budget and
// no longer, and not at all once the context has been cancelled since.
func TestLateEventTimers(t *testing.T) {
	const html = `<html><body><script>
		document.body.addEventListener('click', function() {
			setTimeout(function() { console.log('T:timer'); }, 0);
		});</script></body></html>`
	t.Run("run", func(t *testing.T) {
		sess, root, logs := budgetSession(t, html, Options{Timeout: time.Minute})
		spend(sess)
		sess.Dispatch(dom.Find(root, "body"), "click", EventInit{Bubbles: true})
		sess.RunPending()
		wantSWLogs(t, *logs, "timer")
	})
	t.Run("budget over", func(t *testing.T) {
		sess, root, logs := budgetSession(t, html, Options{Timeout: time.Minute})
		spend(sess)
		sess.Dispatch(dom.Find(root, "body"), "click", EventInit{Bubbles: true})
		sess.b.eventDeadman = time.Now().Add(-time.Second)
		sess.RunPending()
		wantSWLogs(t, *logs)
	})
	t.Run("opened context cancelled before", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		sess, root, logs := budgetSession(t, html, Options{Timeout: time.Minute, Ctx: ctx})
		cancel()
		sess.Dispatch(dom.Find(root, "body"), "click", EventInit{Bubbles: true})
		sess.RunPending()
		wantSWLogs(t, *logs, "timer")
	})
	t.Run("opened context cancelled since", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		sess, root, logs := budgetSession(t, html, Options{Timeout: time.Minute, Ctx: ctx})
		sess.Dispatch(dom.Find(root, "body"), "click", EventInit{Bubbles: true})
		cancel()
		sess.RunPending()
		wantSWLogs(t, *logs)
	})
}

// TestLateServiceWorkerListeners: once the budget is spent no listener is
// called at all. An interrupt would not do: it stops script, not a native
// function, which these listeners are.
func TestLateServiceWorkerListeners(t *testing.T) {
	srv := runawaySWServer(t, `
		self.addEventListener('activate', console.log.bind(console, 'T:activate'));
		self.addEventListener('fetch', console.log.bind(console, 'T:fetch'));`)
	sess, _, logs := budgetSession(t, page(`
		navigator.serviceWorker.addEventListener('controllerchange', console.log.bind(console, 'T:controllerchange'));
		navigator.serviceWorker.register('/runaway-sw.js');`),
		Options{Timeout: time.Minute, PageURL: srv.URL + "/page.html", Client: http.DefaultClient})
	reg := sess.b.currentServiceWorker()
	if reg == nil {
		t.Fatalf("no ServiceWorker registered; logs=%v", *logs)
	}
	dispatch := func() {
		sess.b.fireControllerChange()
		sess.b.dispatchReloadFetchEvent()
		if err := sess.b.inServiceWorker(reg.swb, func() error {
			reg.dispatchLifecycle("activate")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	const arg = " [object Object]"
	want := []string{"activate" + arg, "controllerchange" + arg, "fetch" + arg, "activate" + arg}
	dispatch()
	wantSWLogs(t, *logs, want...)
	spend(sess)
	dispatch()
	wantSWLogs(t, *logs, want...)
}

// TestEventNearDeadline: an event that arrives just before the page's budget
// ends is not cut short by it.
func TestEventNearDeadline(t *testing.T) {
	sess, root, logs := budgetSession(t, `<html><body><script>
		document.body.addEventListener('click', function() {
			var end = Date.now() + 300;
			while (Date.now() < end) {}
			console.log('T:finished');
		});</script></body></html>`, Options{Timeout: time.Minute})
	sess.b.setBudget(time.Now().Add(100*time.Millisecond), false)
	sess.Dispatch(dom.Find(root, "body"), "click", EventInit{Bubbles: true})
	wantSWLogs(t, *logs, "finished")
}

// TestDispatchHostileEvent: a page that tampers with its event can neither
// hang nor panic the host.
func TestDispatchHostileEvent(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"deleted", `document.body.addEventListener('click', function(e) { delete e.defaultPrevented; });`},
		{"looping getter", `document.body.addEventListener('click', function(e) {
			Object.defineProperty(e, 'defaultPrevented', { configurable: true, get: function() { while (true) {} } }); });`},
		{"throwing getter", `document.body.addEventListener('click', function(e) {
			Object.defineProperty(e, 'defaultPrevented', { configurable: true, get: function() { throw new Error('no'); } }); });`},
	} {
		for _, late := range []bool{false, true} {
			t.Run(tc.name, func(t *testing.T) {
				sess, root, _ := budgetSession(t, `<html><body><script>`+tc.script+`</script></body></html>`,
					Options{Timeout: 300 * time.Millisecond})
				if late {
					spend(sess)
				}
				within(t, "Dispatch", func() {
					if sess.Dispatch(dom.Find(root, "body"), "click", EventInit{Bubbles: true, Cancelable: true}) {
						t.Error("Dispatch reported a prevented default")
					}
				})
			})
		}
	}
}

// TestEvalBudget: Eval's code, and the getters its value runs, are stopped at
// the budget even when a late event has rearmed the runtime before.
func TestEvalBudget(t *testing.T) {
	sess, root, _ := budgetSession(t, `<html><body></body></html>`, Options{Timeout: 300 * time.Millisecond})
	spend(sess)
	sess.Dispatch(dom.Find(root, "body"), "click", EventInit{})
	for _, code := range []string{
		`while (true) {}`,
		`({ get a() { while (true) {} } })`,
	} {
		within(t, "Eval of "+code, func() {
			if v, err := sess.Eval(code); err == nil {
				t.Errorf("Eval(%s) = %v, want an error", code, v)
			}
		})
	}
	if v, err := sess.Eval(`1 + 1`); err != nil || v != int64(2) {
		t.Fatalf("Eval after a stopped one = %v, %v; want 2", v, err)
	}
}

// TestDoneBudget: the same for the value the page finished with, and polling
// it does not lend the page more time.
func TestDoneBudget(t *testing.T) {
	sess, _, _ := budgetSession(t, `<html><body><script>
		__webengineDone({ get a() { while (true) {} } });</script></body></html>`,
		Options{Timeout: 300 * time.Millisecond, EnableDoneSignal: true})
	within(t, "Done", func() {
		if v, ok := sess.Done(); !ok || v != nil {
			t.Errorf("Done() = %v, %v; want nil, true", v, ok)
		}
	})
	if !sess.b.eventDeadman.IsZero() {
		t.Error("Done renewed the budget of what is pending")
	}
}

// TestDoneConvertsOnce: a host polls Done, so the page's getters run at the
// first call only, whether they return, throw or are stopped.
func TestDoneConvertsOnce(t *testing.T) {
	for _, c := range []struct {
		name, getter string
		want         interface{}
	}{
		{"returns", `return 7;`, map[string]interface{}{"a": int64(7)}},
		{"throws", `throw new Error('no');`, nil},
		{"stopped", `while (true) {}`, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			sess, _, _ := budgetSession(t, `<html><body><script>
				var calls = 0;
				__webengineDone({ get a() { calls++; `+c.getter+` } });</script></body></html>`,
				Options{Timeout: 300 * time.Millisecond, EnableDoneSignal: true})
			for i := 0; i < 3; i++ {
				within(t, "Done", func() {
					if v, ok := sess.Done(); !ok || !reflect.DeepEqual(v, c.want) {
						t.Errorf("call %d: Done() = %v, %v; want %v, true", i, v, ok, c.want)
					}
				})
			}
			if n, err := sess.Eval(`calls`); err != nil || n != int64(1) {
				t.Errorf("the getter ran %v times (%v), want 1", n, err)
			}
		})
	}
}

// workerPage starts /w.js from a click.
const workerPage = `<html><body><script>
	document.body.addEventListener('click', function() { window.w = new Worker('/w.js'); });
</script></body></html>`

// loopingWorker queues more endless timers than one interrupt can stop.
const loopingWorker = `for (var i = 0; i < 3; i++) setTimeout(function() { while (true) {} }, 0);`

// lateWorker clicks on workerPage after its budget and returns the Worker.
func lateWorker(t *testing.T, script string, timeout time.Duration) (*Session, *jsWorker) {
	t.Helper()
	return lateWorkerFrom(t, swServerWithPaths(t, map[string]string{"/w.js": script}), timeout)
}

// lateWorkerFrom is lateWorker with /w.js served by srv.
func lateWorkerFrom(t *testing.T, srv *httptest.Server, timeout time.Duration) (*Session, *jsWorker) {
	t.Helper()
	sess, root, logs := budgetSession(t, workerPage,
		Options{PageURL: srv.URL + "/", Client: http.DefaultClient, Timeout: timeout})
	spend(sess)
	sess.Dispatch(dom.Find(root, "body"), "click", EventInit{Bubbles: true})
	if n := len(sess.b.workers); n != 1 {
		t.Fatalf("%d Workers, want 1; logs=%v", n, *logs)
	}
	return sess, sess.b.workers[0]
}

// stopped fails the test if w has not returned after 5 s.
func stopped(t *testing.T, w *jsWorker) {
	t.Helper()
	select {
	case <-w.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the Worker still runs")
	}
}

// TestLateWorkerStops: a Worker started by a late event has a budget to run in
// and, whichever way it is stopped, does not come back for its next timer.
func TestLateWorkerStops(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(*Session)
	}{
		{"Close", func(s *Session) { s.Close() }},
		{"terminate", func(s *Session) { s.Eval(`w.terminate()`) }},
		{"reload", func(s *Session) {
			s.b.coiReloadRequested = true
			s.RunPending()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess, w := lateWorker(t, loopingWorker, time.Minute)
			time.Sleep(5 * workerTickInterval) // into the first endless timer
			select {
			case <-w.done:
				t.Fatal("the Worker ended by itself")
			default:
			}
			tc.stop(sess)
			stopped(t, w)
		})
	}
}

// TestWorkerStopsAtBudget: nobody has to stop a Worker for its budget to end.
func TestWorkerStopsAtBudget(t *testing.T) {
	_, w := lateWorker(t, loopingWorker, time.Second)
	stopped(t, w)
}

// TestLateNestedWorkerClose: closing the session does not wait for the budget
// of a Worker that a late event's Worker started.
func TestLateNestedWorkerClose(t *testing.T) {
	sess, w := lateWorker(t, `if (self.location.search) { `+loopingWorker+` } else { new Worker('/w.js?nested'); }`, time.Minute)
	if n := len(w.wb.workers); n != 1 {
		t.Fatalf("%d nested Workers, want 1", n)
	}
	nested := w.wb.workers[0]
	time.Sleep(5 * workerTickInterval) // into the first endless timer
	select {
	case <-nested.done:
		t.Fatal("the nested Worker ended by itself")
	default:
	}
	within(t, "Close", sess.Close)
	stopped(t, nested)
}

// TestStopWhileNestedWorkerStarts: a Worker waiting for its own Worker to
// download or to start stops at once, and so does the nested one. After Close,
// both have returned before what they own is freed.
func TestStopWhileNestedWorkerStarts(t *testing.T) {
	for _, download := range []bool{true, false} {
		for _, how := range []string{"Close", "terminate"} {
			name := how + "/script"
			if download {
				name = how + "/download"
			}
			t.Run(name, func(t *testing.T) {
				asked := make(chan struct{})
				srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
					if r.URL.RawQuery == "" {
						rw.Write([]byte(`setTimeout(function() { new Worker('/w.js?nested'); }, 0);`))
						return
					}
					close(asked)
					if download {
						select {
						case <-r.Context().Done():
						case <-time.After(10 * time.Second):
						}
						return
					}
					rw.Write([]byte(`while (true) {}`))
				}))
				t.Cleanup(srv.Close)
				sess, w := lateWorkerFrom(t, srv, time.Minute)
				select {
				case <-asked:
				case <-time.After(5 * time.Second):
					t.Fatal("the nested Worker's script was never asked for")
				}
				time.Sleep(5 * workerTickInterval) // into it, if it is served
				if how == "Close" {
					within(t, "Close", sess.Close)
					select {
					case <-w.done:
					default:
						t.Fatal("Close went on while the Worker still ran")
					}
				} else if _, err := sess.Eval(`w.terminate()`); err != nil {
					t.Fatal(err)
				}
				stopped(t, w)
				for _, nested := range w.wb.workers {
					stopped(t, nested)
				}
			})
		}
	}
}

// TestTerminateStopsNestedWorkers: terminating a Worker stops those it started.
func TestTerminateStopsNestedWorkers(t *testing.T) {
	sess, w := lateWorker(t, `if (self.location.search) { `+loopingWorker+` } else { new Worker('/w.js?nested'); }`, time.Minute)
	if n := len(w.wb.workers); n != 1 {
		t.Fatalf("%d nested Workers, want 1", n)
	}
	nested := w.wb.workers[0]
	if _, err := sess.Eval(`w.terminate()`); err != nil {
		t.Fatal(err)
	}
	stopped(t, w)
	stopped(t, nested)
}

// roundTripFunc answers requests from memory, whatever their context says.
type roundTripFunc func(*http.Request) *http.Response

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

// TestTerminateAfterCancel: an event that arrives once the session's context is
// cancelled can still start Workers, if the client does not need the network,
// and terminating one still stops it and those it started.
func TestTerminateAfterCancel(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) *http.Response {
		script := loopingWorker
		if r.URL.RawQuery == "" {
			script = `new Worker('/w.js?nested');` + loopingWorker
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: r,
			Body: io.NopCloser(strings.NewReader(script))}
	})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sess, root, logs := budgetSession(t, workerPage, Options{Client: client, Timeout: time.Minute, Ctx: ctx})
	cancel()
	sess.Dispatch(dom.Find(root, "body"), "click", EventInit{Bubbles: true})
	if n := len(sess.b.workers); n != 1 {
		t.Fatalf("%d Workers, want 1; logs=%v", n, *logs)
	}
	w := sess.b.workers[0]
	if n := len(w.wb.workers); n != 1 {
		t.Fatalf("%d nested Workers, want 1; logs=%v", n, *logs)
	}
	nested := w.wb.workers[0]
	time.Sleep(5 * workerTickInterval) // into the first endless timers
	for _, running := range []*jsWorker{w, nested} {
		select {
		case <-running.done:
			t.Fatal("a Worker ended by itself")
		default:
		}
	}
	if _, err := sess.Eval(`w.terminate()`); err != nil {
		t.Fatal(err)
	}
	stopped(t, w)
	stopped(t, nested)
}

// TestWorkerStopsOnCancel: a cancelled context stops a Worker's script, and the
// page's that waits for it to start, without waiting for the budget.
func TestWorkerStopsOnCancel(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		blocks       bool // the page, until the script ends
	}{
		{"starting", `while (true) {}`, true},
		{"timers", loopingWorker, false},
		{"Atomics.wait", `Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0);`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := swServerWithPaths(t, map[string]string{"/w.js": tc.script})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			time.AfterFunc(300*time.Millisecond, cancel)
			var sess *Session
			within(t, "the page's script", func() {
				sess, _, _ = budgetSession(t, `<html><body><script>new Worker('/w.js');</script></body></html>`,
					Options{PageURL: srv.URL + "/", Client: http.DefaultClient, Timeout: time.Minute, Ctx: ctx, CrossOriginIsolated: true})
			})
			if tc.blocks && ctx.Err() == nil {
				t.Fatal("the Worker's script ended by itself")
			}
			if n := len(sess.b.workers); n != 1 {
				t.Fatalf("%d Workers, want 1", n)
			}
			stopped(t, sess.b.workers[0])
		})
	}
}

// TestWorkerSelfClose: close() lets the running script finish, and drops the
// timers it had queued.
func TestWorkerSelfClose(t *testing.T) {
	_, w := lateWorker(t, `setTimeout(function() { self.late = true; }, 0); close(); self.finished = true;`, time.Minute)
	stopped(t, w)
	if v := w.wb.vm.Get("finished"); v == nil || !v.ToBoolean() {
		t.Error("the script did not finish after close()")
	}
	if v := w.wb.vm.Get("late"); v != nil {
		t.Error("a timer ran after close()")
	}
}

// TestSelfCloseStopsNestedWorkers: a Worker that closes itself stops those it
// started, whether it closes in its first script or later.
func TestSelfCloseStopsNestedWorkers(t *testing.T) {
	for _, tc := range []struct{ name, stop string }{
		{"script", `close();`},
		{"timer", `setTimeout(close, 0);`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, w := lateWorker(t, `if (self.location.search) { `+loopingWorker+` } else { new Worker('/w.js?nested'); `+tc.stop+` }`, time.Minute)
			stopped(t, w)
			if n := len(w.wb.workers); n != 1 {
				t.Fatalf("%d nested Workers, want 1", n)
			}
			stopped(t, w.wb.workers[0])
		})
	}
}

// TestCacheRequestURL: an entry's key ignores the fragment, and a string that
// is no URL makes no entry.
func TestCacheRequestURL(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var cache;
		caches.open('v1').then(function(c) {
			cache = c;
			return cache.put('/a#one', new Response('x'));
		}).then(function() { return cache.match('/a#two'); })
		.then(function(r) { console.log('fragment=' + (r !== undefined)); })
		.then(function() { return cache.put('http://[bad', new Response('x')); })
		.then(function() { console.log('bad=stored'); }, function() { console.log('bad=refused'); })
		.then(function() { return cache.match('http://[bad'); })
		.then(function(r) { console.log('badMatch=' + (r !== undefined)); });`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "fragment=true", "bad=refused", "badMatch=false")
}
