// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dop251/goja"
)

// swServerWithPaths serves exactly the given path->body script map; any other
// path (in particular /page.html, which runSWPage never actually fetches —
// the page itself comes from dom.Parse, not HTTP) 404s. Used by every test
// below that needs a specific, narrow ServiceWorker script body rather than
// the full coi-serviceworker-shaped one in coiSWServer (serviceworker_test.go).
func swServerWithPaths(t *testing.T, scripts map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := scripts[r.URL.Path]; ok {
			w.Write([]byte(body))
			return
		}
		w.WriteHeader(404)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// --- swRegister: fetchScript/runRethrow failure paths (serviceworker.go:81,103) ---

func TestServiceWorkerRegisterRejectsWhenScriptFetch404s(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/missing.js').then(function(reg) {
			console.log('registered');
		}, function(err) {
			console.log('register-failed');
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "register-failed")
	if has(logs, "registered") {
		t.Fatalf("should not have registered on a 404 script: %v", logs)
	}
}

func TestServiceWorkerRegisterRejectsWhenScriptThrows(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{
		"/sw-throw.js": `throw new Error('boom');`,
	})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw-throw.js').then(function(reg) {
			console.log('registered');
		}, function(err) {
			console.log('register-failed');
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "register-failed")
	if has(logs, "registered") {
		t.Fatalf("should not have registered a script that throws: %v", logs)
	}
}

// --- dispatchLifecycle with real listeners present (serviceworker.go:172) ---

func TestServiceWorkerInstallAndActivateListenersRun(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{
		"/sw-lifecycle.js": `
			self.addEventListener('install', function(e) {
				console.log('sw-installed');
				self.skipWaiting();
			});
			self.addEventListener('activate', function(e) {
				console.log('sw-activated');
				self.clients.claim();
			});
		`,
	})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw-lifecycle.js').then(function(reg) {
			console.log('registered');
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "sw-installed", "sw-activated", "registered")
}

// --- dispatchReloadFetchEvent nil/not-yet-activated guard (serviceworker.go:196) ---

// dispatchReloadFetchEventRecovering calls dispatchReloadFetchEvent and turns
// any panic into a normal t.Fatalf failure: a nil reg (no ServiceWorker ever
// registered) must stay the unchanged no-op reload always was, never crash
// navigation — "fail closed", same contract headerFromResponseObjectRecovering
// (below) asserts for its own guards.
func dispatchReloadFetchEventRecovering(t *testing.T, b *binder) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("dispatchReloadFetchEvent panicked (%v): reg==nil must stay a no-op, never crash", r)
		}
	}()
	b.dispatchReloadFetchEvent()
}

func TestDispatchReloadFetchEventNilRegistrationIsNoop(t *testing.T) {
	b := newTestWorkerBinder()
	b.serviceWorker = nil
	dispatchReloadFetchEventRecovering(t, b)
	if b.opt.CrossOriginIsolated {
		t.Fatalf("CrossOriginIsolated became true with no ServiceWorker registered at all")
	}
}

// TestDispatchReloadFetchEventNotYetActivatedIsNoop constructs a
// swRegistration directly with activated:false and a real "fetch" listener
// that, if ever run, flips crossOriginIsolated via genuine COOP/COEP headers
// — the same path TestServiceWorkerFetchInterceptionMakesCrossOriginIsolatedTrue
// (serviceworker_test.go) exercises end-to-end once activated. Removing the
// !reg.activated half of serviceworker.go:196's guard lets that listener run
// here too, which this test's own assertion catches directly.
func TestDispatchReloadFetchEventNotYetActivatedIsNoop(t *testing.T) {
	b := newTestWorkerBinder()
	swb := newTestWorkerBinder()
	v, err := swb.vm.RunString(`(function (e) {
		e.respondWith(Promise.resolve({
			headers: {
				get: function (name) {
					if (name === 'Cross-Origin-Opener-Policy') { return 'same-origin'; }
					if (name === 'Cross-Origin-Embedder-Policy') { return 'require-corp'; }
					return null;
				}
			}
		}));
	})`)
	if err != nil {
		t.Fatalf("compiling fetch listener: %v", err)
	}
	fn, ok := goja.AssertFunction(v)
	if !ok {
		t.Fatalf("fetch listener is not callable")
	}
	b.serviceWorker = &swRegistration{
		swb:       swb,
		activated: false,
		listeners: map[string][]goja.Callable{"fetch": {fn}},
	}

	dispatchReloadFetchEventRecovering(t, b)

	if b.opt.CrossOriginIsolated {
		t.Fatalf("CrossOriginIsolated became true via a registration not yet activated")
	}
}

// --- dispatchReloadFetchEvent guards (serviceworker.go:197,219,226,230,235,238) ---

func TestServiceWorkerActivatedWithoutFetchListenerLeavesCrossOriginIsolatedFalse(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{
		"/sw-no-fetch.js": `
			self.addEventListener('install', function(e) { self.skipWaiting(); });
			self.addEventListener('activate', function(e) { self.clients.claim(); });
		`,
	})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw-no-fetch.js').then(function(reg) {
			console.log('registered');
			location.reload();
			console.log('after=' + window.crossOriginIsolated);
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "registered", "after=false")
}

func TestServiceWorkerFetchListenerThatNeverRespondsLeavesCrossOriginIsolatedFalse(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{
		"/sw-no-respond.js": `
			self.addEventListener('fetch', function(e) {
				// deliberately never calls e.respondWith
			});
		`,
	})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw-no-respond.js').then(function(reg) {
			location.reload();
			console.log('after=' + window.crossOriginIsolated);
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "after=false")
}

func TestServiceWorkerRespondWithRejectedPromiseLeavesCrossOriginIsolatedFalse(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{
		"/sw-reject.js": `
			self.addEventListener('fetch', function(e) {
				e.respondWith(Promise.reject(new Error('nope')));
			});
		`,
	})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw-reject.js').then(function(reg) {
			location.reload();
			console.log('after=' + window.crossOriginIsolated);
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "after=false")
}

func TestServiceWorkerRespondWithNonObjectLeavesCrossOriginIsolatedFalse(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{
		"/sw-string.js": `
			self.addEventListener('fetch', function(e) {
				e.respondWith(Promise.resolve('not-a-response-object'));
			});
		`,
	})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw-string.js').then(function(reg) {
			location.reload();
			console.log('after=' + window.crossOriginIsolated);
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "after=false")
}

func TestServiceWorkerResponseMissingCOEPLeavesCrossOriginIsolatedFalse(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{
		"/sw-partial-headers.js": `
			self.addEventListener('fetch', function(e) {
				e.respondWith(Promise.resolve(new Response('', {
					headers: { 'Cross-Origin-Opener-Policy': 'same-origin' }
				})));
			});
		`,
	})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw-partial-headers.js').then(function(reg) {
			location.reload();
			console.log('after=' + window.crossOriginIsolated);
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "after=false")
}

func TestServiceWorkerSecondReloadWhenAlreadyIsolatedStaysTrue(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{
		"/sw-coi.js": `
			self.addEventListener('fetch', function(e) {
				e.respondWith(Promise.resolve(new Response('', {
					headers: {
						'Cross-Origin-Opener-Policy': 'same-origin',
						'Cross-Origin-Embedder-Policy': 'require-corp'
					}
				})));
			});
		`,
	})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw-coi.js').then(function(reg) {
			location.reload();
			console.log('after1=' + window.crossOriginIsolated);
			location.reload();
			console.log('after2=' + window.crossOriginIsolated);
			console.log('hasSAB=' + (typeof SharedArrayBuffer));
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "after1=true", "after2=true", "hasSAB=function")
}

// --- headerFromResponseObject edge cases (serviceworker.go:258,262,266) ---

func newTestWorkerBinder() *binder {
	return newWorkerBinder(Options{Ctx: context.Background()}, time.Now().Add(time.Minute), nil)
}

// headerFromResponseObjectRecovering calls headerFromResponseObject and turns
// any panic into a normal t.Fatalf failure. serviceworker.go:261 and :265 both
// guard against a nil *goja.Object / nil goja.Callable that the very next
// line would otherwise dereference or call — so deleting either guard
// crashes the whole test binary rather than failing one assertion
// (mutsweep flagged both as "caught by PANIC": a true kill, but "luck, not a
// test", since a crash reads as nothing having run rather than as this
// specific guard's own contract). Recovering here converts that crash into
// an ordinary, named test failure, so the guard's contract — "fail closed,
// return empty, never crash" — is the thing actually asserted.
func headerFromResponseObjectRecovering(t *testing.T, b *binder, respObj *goja.Object, name string) (result string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("headerFromResponseObject panicked (%v): the guard must fail closed and return \"\", never crash", r)
		}
	}()
	return headerFromResponseObject(b, respObj, name)
}

func TestHeaderFromResponseObjectNonObjectHeaders(t *testing.T) {
	b := newTestWorkerBinder()
	respObj := b.vm.NewObject()
	respObj.Set("headers", "not-an-object")
	if got := headerFromResponseObjectRecovering(t, b, respObj, "X-Test"); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestHeaderFromResponseObjectGetNotCallable(t *testing.T) {
	b := newTestWorkerBinder()
	respObj := b.vm.NewObject()
	hdrs := b.vm.NewObject()
	hdrs.Set("get", "not-a-function")
	respObj.Set("headers", hdrs)
	if got := headerFromResponseObjectRecovering(t, b, respObj, "X-Test"); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestHeaderFromResponseObjectGetReturnsNull(t *testing.T) {
	b := newTestWorkerBinder()
	respObj := b.vm.NewObject()
	hdrs := b.vm.NewObject()
	hdrs.Set("get", func(goja.FunctionCall) goja.Value { return goja.Null() })
	respObj.Set("headers", hdrs)
	if got := headerFromResponseObject(b, respObj, "X-Test"); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestHeaderFromResponseObjectGetReturnsValue(t *testing.T) {
	b := newTestWorkerBinder()
	respObj := b.vm.NewObject()
	hdrs := b.vm.NewObject()
	hdrs.Set("get", func(goja.FunctionCall) goja.Value { return b.vm.ToValue("same-origin") })
	respObj.Set("headers", hdrs)
	if got := headerFromResponseObject(b, respObj, "X-Test"); got != "same-origin" {
		t.Fatalf("got %q, want same-origin", got)
	}
}

// --- crossOriginIsolatedFromHeaderValues (serviceworker.go:281) ---

func TestCrossOriginIsolatedFromHeaderValues(t *testing.T) {
	cases := []struct {
		coop, coep string
		want       bool
	}{
		{"same-origin", "require-corp", true},
		{"same-origin", "credentialless", true},
		{"same-origin", "unsafe-none", false},
		{"same-origin-allow-popups", "require-corp", false},
		{"", "require-corp", false},
		{"same-origin", "", false},
		{" Same-Origin ", " Require-Corp ", true},
	}
	for _, c := range cases {
		if got := crossOriginIsolatedFromHeaderValues(c.coop, c.coep); got != c.want {
			t.Errorf("coop=%q coep=%q: got %v want %v", c.coop, c.coep, got, c.want)
		}
	}
}

// --- empty-listener guards (serviceworker.go:175, :200) ---
//
// Both guards only ever fire when the listener slice IS empty, and in that
// exact scenario deleting the guard (mutsweep's default -mutate delete)
// leaves the subsequent `for range fns` looping zero times regardless — the
// ONLY observable difference is one extra, immediately-discarded
// vm.NewObject() allocation for the event object. There is no
// COOP/COEP/crossOriginIsolated/fetch outcome to assert on here (confirmed:
// TestServiceWorkerInstallAndActivateListenersRun and
// TestServiceWorkerActivatedWithoutFetchListenerLeavesCrossOriginIsolatedFalse
// both leave this exact empty-slice path's guard-vs-no-guard behavior
// identical), so testing.AllocsPerRun on the guard's own cost is the
// causal evidence mutsweep's own triage note asks for.

func TestDispatchLifecycleWithNoListenersAllocatesNothing(t *testing.T) {
	swb := newTestWorkerBinder()
	reg := &swRegistration{swb: swb, listeners: map[string][]goja.Callable{}}
	allocs := testing.AllocsPerRun(100, func() {
		reg.dispatchLifecycle("install")
	})
	if allocs != 0 {
		t.Fatalf("dispatchLifecycle with no \"install\" listeners allocated %v (want 0): "+
			"the len(fns)==0 guard at serviceworker.go:175 should return before "+
			"building the ExtendableEvent object", allocs)
	}
}

func TestDispatchReloadFetchEventWithNoFetchListenerAllocatesNothing(t *testing.T) {
	b := newTestWorkerBinder()
	reg := &swRegistration{swb: b, listeners: map[string][]goja.Callable{}, activated: true}
	b.setServiceWorker(reg)
	allocs := testing.AllocsPerRun(100, func() {
		b.dispatchReloadFetchEvent()
	})
	if allocs != 0 {
		t.Fatalf("dispatchReloadFetchEvent with no \"fetch\" listener allocated %v (want 0): "+
			"the len(fns)==0 guard at serviceworker.go:200 should return before "+
			"building the FetchEvent/Request objects", allocs)
	}
}

// --- responded-not-a-fulfilled-promise guard (serviceworker.go:229) ---

// TestServiceWorkerRespondWithPlainValueLeavesCrossOriginIsolatedFalse exercises
// the "!ok" half of the guard directly: respondWith is called with a plain
// value that was never wrapped in a Promise at all, so
// responded.Export().(*goja.Promise) fails. Without the guard, the next line
// calls (*goja.Promise)(nil).Result(), which panics — the guard's job is to
// fail this gracefully instead.
func TestServiceWorkerRespondWithPlainValueLeavesCrossOriginIsolatedFalse(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{
		"/sw-plain-respond.js": `
			self.addEventListener('fetch', function(e) {
				e.respondWith('not-a-promise-at-all');
			});
		`,
	})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw-plain-respond.js').then(function(reg) {
			location.reload();
			console.log('after=' + window.crossOriginIsolated);
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "after=false")
}

// TestServiceWorkerRespondWithRejectedPromiseCarryingCOIHeadersStaysFalse
// exercises the "prom.State() != PromiseStateFulfilled" half of the guard
// with a payload chosen so the guard is the ONLY thing stopping a false
// positive: the rejected promise's own rejection reason is a Response-shaped
// object carrying the exact headers that would flip crossOriginIsolated true
// if read. With the guard, a rejected respondWith() must never apply
// headers at all, fulfilled or not; without it, prom.Result() returns this
// Response object just as readily as a fulfilled one would, and
// crossOriginIsolatedFromHeaderValues reads its headers as true — a real
// behavioral flip, not an allocation-only difference.
func TestServiceWorkerRespondWithRejectedPromiseCarryingCOIHeadersStaysFalse(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{
		"/sw-reject-with-coi-headers.js": `
			self.addEventListener('fetch', function(e) {
				e.respondWith(Promise.reject(new Response('', {
					headers: {
						'Cross-Origin-Opener-Policy': 'same-origin',
						'Cross-Origin-Embedder-Policy': 'require-corp'
					}
				})));
			});
		`,
	})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw-reject-with-coi-headers.js').then(function(reg) {
			location.reload();
			console.log('after=' + window.crossOriginIsolated);
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "after=false")
}

// --- already-isolated idempotency guard (serviceworker.go:241) ---

// TestServiceWorkerSecondReloadWhenAlreadyIsolatedDoesNotReinstallSharedArrayBuffer
// exercises the guard's actual job: once b.opt.CrossOriginIsolated is true,
// a second reload must NOT rerun installSharedArrayBuffer/installAtomics.
// installSharedArrayBuffer (atomics.go:282) builds a brand-new constructor
// function object every time it runs (only the prototype is cached), so a
// second, guard-skipped install replaces window.SharedArrayBuffer with a
// different function identity — observable by capturing the reference
// across both reloads and comparing it, with no allocation-only escape
// available here.
func TestServiceWorkerSecondReloadWhenAlreadyIsolatedDoesNotReinstallSharedArrayBuffer(t *testing.T) {
	srv := swServerWithPaths(t, map[string]string{
		"/sw-coi-identity.js": `
			self.addEventListener('fetch', function(e) {
				e.respondWith(Promise.resolve(new Response('', {
					headers: {
						'Cross-Origin-Opener-Policy': 'same-origin',
						'Cross-Origin-Embedder-Policy': 'require-corp'
					}
				})));
			});
		`,
	})
	_, logs, res := runSWPage(t, srv, `
		navigator.serviceWorker.register('/sw-coi-identity.js').then(function(reg) {
			location.reload();
			var sab1 = window.SharedArrayBuffer;
			location.reload();
			var sab2 = window.SharedArrayBuffer;
			console.log('same=' + (sab1 === sab2));
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "same=true")
}
