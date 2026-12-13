// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"strings"

	"github.com/dop251/goja"
)

// swRegistration is this page's single navigator.serviceWorker registration
// (see binder.serviceWorker's own doc comment, js.go, for why at most one).
// scriptURL is the SW's own resolved script URL (its "own origin" for any
// fetch it makes); swb is its own dedicated global-scope binder, built by
// newWorkerBinder exactly like a Worker's — same dop251/goja Runtime
// isolation, same sentinel windowNode/docNode, same timer/listener maps —
// just with a different, SW-shaped global install (installServiceWorkerGlobals
// below) in place of installWorkerGlobals.
type swRegistration struct {
	scriptURL string
	swb       *binder
	// listeners holds every self.addEventListener(type, fn) registration the
	// SW's own top-level script made, keyed by event type — deliberately a
	// small, hand-rolled map rather than the generic DOM listener/dispatch
	// machinery (b.listeners/b.dispatch): a ServiceWorkerGlobalScope has no
	// DOM nodes to key listeners by, and this feature only ever dispatches
	// three event types ("install", "activate", "fetch"), so the generic
	// machinery's extra features (capture/bubble, "once", onX attributes)
	// would be pure unused surface.
	listeners map[string][]goja.Callable
	// activated is true once install+activate have both run — see swRegister.
	// Gates dispatchReloadFetchEvent: a page must not dispatch "fetch" to a
	// registration still mid-install.
	activated bool
	// skipWaitingCalled/clientsClaimed record that the SW's own script called
	// self.skipWaiting()/clients.claim() — tracked for completeness (and so a
	// future caller can inspect them) even though, with only ONE registration
	// and ONE controlled page ever possible here, activation already behaves
	// as if both had been called.
	skipWaitingCalled bool
	clientsClaimed    bool
}

// newServiceWorkerContainer builds navigator.serviceWorker (Service Workers
// §6). register() is the only method the coi-serviceworker polyfill pattern
// this feature targets actually calls; ready/controller are present as
// reasonable, best-effort stand-ins so a script that merely reads them
// (rather than depending on real multi-page controller semantics) does not
// see "undefined is not an object".
func (b *binder) newServiceWorkerContainer() goja.Value {
	o := b.vm.NewObject()
	o.Set("register", func(call goja.FunctionCall) goja.Value {
		return b.swRegister(call.Argument(0).String())
	})
	o.Set("ready", b.resolved(goja.Undefined()))
	o.Set("controller", goja.Null())
	o.Set("addEventListener", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	return o
}

// swRegister implements navigator.serviceWorker.register(url): fetches and
// runs the SW's own top-level script on its own dedicated binder (reusing
// newWorkerBinder exactly as newWorker does, worker.go:437), then
// synchronously runs it through install -> activate. No goroutine/channel:
// a registered listener function calling fetch(...).then(...) has every one
// of its reactions fully run by the time callSafely returns — goja's own
// Runtime.leave() drains the job/microtask queue at every Go<->JS call
// boundary (confirmed directly in dop251/goja's runtime.go; this engine
// already relies on the same mechanism for fetch() itself — see its own doc
// comment, net.go) — so install/activate/fetch can each be dispatched with a
// single, ordinary nested Go call.
func (b *binder) swRegister(scriptArg string) goja.Value {
	promise, resolve, reject := b.vm.NewPromise()

	abs, ok := resolveURL(b.opt.PageURL, scriptArg)
	if !ok {
		abs = scriptArg
	}
	src, ok := b.fetchScript(scriptArg)
	if !ok {
		_ = reject(b.vm.NewTypeError("ServiceWorker registration failed: could not fetch " + scriptArg))
		return b.vm.ToValue(promise)
	}

	root := b.rootBinder
	if root == nil {
		root = b
	}
	// The SW's own settings object resolves relative URLs against ITS OWN
	// script URL, never the registering page's — same fix newWorker already
	// applies for a dedicated Worker (worker.go:490-493).
	swOpt := b.opt
	swOpt.PageURL = abs

	reg := &swRegistration{
		scriptURL: abs,
		listeners: map[string][]goja.Callable{},
	}
	reg.swb = newWorkerBinder(swOpt, b.deadman, root)
	reg.installServiceWorkerGlobals()

	// Published before runRethrow, not after: the session watchdog
	// (session.go) looks up b.currentServiceWorker() to interrupt a
	// runaway SW script, and that must also cover the SW's own top-level
	// script run below, not just its later lifecycle/fetch dispatches.
	b.setServiceWorker(reg)

	if err := reg.swb.runRethrow(src, abs); err != nil {
		// reject on b's own vm/promise, never reg.swb's — mixing goja.Value
		// objects across two *goja.Runtime instances panics ("illegal
		// runtime transition of an Object").
		b.setServiceWorker(nil)
		_ = reject(b.vm.NewGoError(err))
		return b.vm.ToValue(promise)
	}

	reg.dispatchLifecycle("install")
	reg.dispatchLifecycle("activate")
	reg.activated = true

	regObj := b.vm.NewObject()
	regObj.Set("scope", b.opt.PageURL)
	regObj.Set("installing", goja.Null())
	regObj.Set("waiting", goja.Null())
	regObj.Set("active", reg.scriptURL)
	regObj.Set("update", func(goja.FunctionCall) goja.Value { return b.resolved(goja.Undefined()) })
	regObj.Set("unregister", func(goja.FunctionCall) goja.Value {
		b.setServiceWorker(nil)
		return b.resolved(b.vm.ToValue(true))
	})
	_ = resolve(regObj)
	return b.vm.ToValue(promise)
}

// installServiceWorkerGlobals wires the SW's own ServiceWorkerGlobalScope: a
// cut-down, purpose-built subset of installWorkerGlobals (worker.go:95) —
// console and real fetch/Headers/Request/Response/XMLHttpRequest (installNet;
// confirmed, net.go:170-187, to have no document dependency), self/globalThis
// aliases, addEventListener for exactly the three lifecycle/fetch event
// types this feature dispatches, and self.skipWaiting()/self.clients.claim()
// each returning the spec-mandated already-resolved Promise (b.resolved,
// net.go:458). Not installWorkerGlobals itself: that method hangs off
// *jsWorker and wires postMessage/onmessage/close() machinery tied to
// jsWorker's own goroutine/channel fields, none of which a ServiceWorker's
// synchronous dispatch (see swRegister's own doc comment) uses.
func (reg *swRegistration) installServiceWorkerGlobals() {
	swb := reg.swb
	g := swb.vm.GlobalObject()
	for _, name := range []string{"self", "globalThis"} {
		g.Set(name, g)
	}
	g.Set("console", swb.newConsole())
	swb.installNet(g)
	g.Set("addEventListener", func(call goja.FunctionCall) goja.Value {
		typ := call.Argument(0).String()
		if fn, ok := goja.AssertFunction(call.Argument(1)); ok {
			reg.listeners[typ] = append(reg.listeners[typ], fn)
		}
		return goja.Undefined()
	})
	g.Set("skipWaiting", func(goja.FunctionCall) goja.Value {
		reg.skipWaitingCalled = true
		return swb.resolved(goja.Undefined())
	})
	clients := swb.vm.NewObject()
	clients.Set("claim", func(goja.FunctionCall) goja.Value {
		reg.clientsClaimed = true
		return swb.resolved(goja.Undefined())
	})
	g.Set("clients", clients)
}

// dispatchLifecycle calls every listener registered for typ (install or
// activate) with a minimal ExtendableEvent exposing only a no-op waitUntil —
// deliberately not waited on: skipWaiting/clients.claim already resolve
// synchronously and nothing in this feature's own scope needs genuine async
// install work to complete before activation.
func (reg *swRegistration) dispatchLifecycle(typ string) {
	fns := reg.listeners[typ]
	if len(fns) == 0 {
		return
	}
	ev := reg.swb.vm.NewObject()
	ev.Set("waitUntil", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	for _, fn := range fns {
		// Matches runScripts'/drainTimers' own pre-call b.expired() check
		// (js.go:529,672): once the budget is spent, stop dispatching rather
		// than entering callSafely, whose ClearInterrupt would otherwise wipe
		// the watchdog's one-shot interrupt an earlier listener already used
		// and let a second runaway listener run unbounded.
		if reg.swb.expired() {
			return
		}
		reg.swb.callSafely(fn, goja.Undefined(), ev)
	}
}

// dispatchReloadFetchEvent implements location.reload()'s one real effect
// (window.go's reload closure): an activated ServiceWorker's own "fetch"
// listener intercepting this page's reload navigation — exactly the
// coi-serviceworker polyfill's own mechanism (register, then reload once
// active, so its fetch handler can inject COOP/COEP on the reloaded
// navigation). No SW registered, not yet activated, no "fetch" listener, or
// the listener itself never calls respondWith (its own guard, matching
// coi-serviceworker.js's own early return for e.g. a cache-only cross-origin
// request): unchanged no-op, same as before this feature existed.
func (b *binder) dispatchReloadFetchEvent() {
	reg := b.currentServiceWorker()
	if reg == nil || !reg.activated {
		return
	}
	fns := reg.listeners["fetch"]
	if len(fns) == 0 {
		return
	}

	reqObj := reg.swb.vm.NewObject()
	reqObj.Set("url", b.opt.PageURL)
	reqObj.Set("method", "GET")
	reqObj.Set("mode", "navigate")
	reqObj.Set("cache", "default")

	var responded goja.Value
	evObj := reg.swb.vm.NewObject()
	evObj.Set("request", reqObj)
	evObj.Set("waitUntil", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	evObj.Set("respondWith", func(call goja.FunctionCall) goja.Value {
		responded = call.Argument(0)
		return goja.Undefined()
	})

	for _, fn := range fns {
		// See dispatchLifecycle's own comment on this same check.
		if reg.swb.expired() {
			return
		}
		reg.swb.callSafely(fn, goja.Undefined(), evObj)
	}
	if responded == nil {
		return
	}

	// responded is already fully settled by now — see swRegister's own doc
	// comment on why no explicit await is needed here.
	prom, ok := responded.Export().(*goja.Promise)
	if !ok || prom.State() != goja.PromiseStateFulfilled {
		return
	}
	respObj, ok := prom.Result().(*goja.Object)
	if !ok {
		return
	}
	coop := headerFromResponseObject(reg.swb, respObj, "Cross-Origin-Opener-Policy")
	coep := headerFromResponseObject(reg.swb, respObj, "Cross-Origin-Embedder-Policy")
	if !crossOriginIsolatedFromHeaderValues(coop, coep) {
		return
	}
	if b.opt.CrossOriginIsolated {
		// Already true (and SharedArrayBuffer/Atomics already installed by
		// install() at session start) — nothing to flip.
		return
	}
	b.opt.CrossOriginIsolated = true
	g := b.vm.GlobalObject()
	g.Set("crossOriginIsolated", true)
	b.installSharedArrayBuffer(g)
	b.installAtomics(g)
}

// headerFromResponseObject reads one header off a Response-shaped
// *goja.Object (as returned by newResponse/newResponseFromInit, net.go) by
// invoking its own "headers.get" JS method — the Go-side header map inside
// that Headers object (net.go:282-375) is not exported, only reachable
// through its own closures, so this goes through goja.AssertFunction rather
// than a direct Go-side lookup.
func headerFromResponseObject(swb *binder, respObj *goja.Object, name string) string {
	hdrsObj, ok := respObj.Get("headers").(*goja.Object)
	if !ok {
		return ""
	}
	getFn, ok := goja.AssertFunction(hdrsObj.Get("get"))
	if !ok {
		return ""
	}
	v, err := getFn(goja.Undefined(), swb.vm.ToValue(name))
	if err != nil || v == nil || goja.IsNull(v) || goja.IsUndefined(v) {
		return ""
	}
	return v.String()
}

// crossOriginIsolatedFromHeaderValues mirrors net_http.go's package-level
// crossOriginIsolatedFromHeaders(hdr http.Header) bool exactly — lowercased,
// trimmed Cross-Origin-Opener-Policy must equal "same-origin", and
// Cross-Origin-Embedder-Policy must be "require-corp" or "credentialless" —
// against two already-extracted header VALUES rather than an http.Header.
// Duplicated rather than shared: package engine (net_http.go) already
// imports package js (settle_scripts.go), so importing engine from js here
// would be circular. Keep both in sync.
func crossOriginIsolatedFromHeaderValues(coop, coep string) bool {
	if strings.ToLower(strings.TrimSpace(coop)) != "same-origin" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(coep)) {
	case "require-corp", "credentialless":
		return true
	}
	return false
}
