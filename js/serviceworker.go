// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"fmt"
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
	// scope is the registration's scope URL. It is reported to scripts and
	// identifies the registration, but it is not enforced: this engine only
	// ever has one page for a ServiceWorker to control.
	scope string
	swb   *binder
	// page is the binder running the registering page's own script — distinct
	// from swb (the SW's own dedicated global-scope binder) exactly the way
	// swRegister's own doc comment distinguishes them. Needed so
	// self.clients.claim(), a closure that only ever sees swb, can still
	// reach back into the PAGE's navigator.serviceWorker (claimController).
	page *binder
	// listeners holds every self.addEventListener(type, fn) registration the
	// SW's own top-level script made, keyed by event type — deliberately a
	// small, hand-rolled map rather than the generic DOM listener/dispatch
	// machinery (b.listeners/b.dispatch): a ServiceWorkerGlobalScope has no
	// DOM nodes to key listeners by, and this feature only ever dispatches
	// three event types ("install", "activate", "fetch"), so the generic
	// machinery's extra features (capture/bubble, "once", onX attributes)
	// would be pure unused surface.
	listeners map[string][]goja.Callable
	// activated is true from the moment "activate" is dispatched — see
	// swRegister. Until then the worker controls nothing: no "fetch" is
	// dispatched to it, and its clients.claim() is refused.
	activated bool
	// skipWaitingCalled/clientsClaimed record that the SW's own script called
	// self.skipWaiting()/clients.claim() — tracked for completeness (and so a
	// future caller can inspect them) even though, with only ONE registration
	// and ONE controlled page ever possible here, activation already behaves
	// as if both had been called.
	skipWaitingCalled bool
	clientsClaimed    bool
	// selfRegistration is self.registration (ServiceWorkerGlobalScope's own
	// view of its registration), built on swb's runtime — never b.vm's
	// pageRegistration, since the two runtimes can't share objects.
	// Needed because real SW scripts (go-wasmcontainers' sw.js included)
	// read self.registration.scope to resolve shell asset URLs and
	// self.registration.active to decide whether to skipWaiting() on a
	// first-ever install.
	selfRegistration *goja.Object
	// pageRegistration is the object register() resolved with, on the page's
	// runtime: registering the same script and scope again resolves with it.
	pageRegistration *goja.Object
}

// newServiceWorkerContainer builds navigator.serviceWorker (Service Workers
// §6): register(), controller, addEventListener() — which only ever delivers
// "controllerchange" — and ready, a best-effort stand-in so a script that
// merely reads it does not see "undefined is not an object".
func (b *binder) newServiceWorkerContainer() goja.Value {
	o := b.vm.NewObject()
	o.Set("register", func(call goja.FunctionCall) goja.Value {
		return b.swRegister(call.Argument(0).String(), call.Argument(1))
	})
	o.Set("ready", b.resolved(goja.Undefined()))
	b.accessor(o, "controller", func() goja.Value {
		if b.swController == nil {
			return goja.Null()
		}
		return b.vm.ToValue(b.swController.scriptURL)
	}, nil)
	o.Set("addEventListener", func(call goja.FunctionCall) goja.Value {
		typ := call.Argument(0).String()
		if fn, ok := goja.AssertFunction(call.Argument(1)); ok {
			if b.swContainerListeners == nil {
				b.swContainerListeners = map[string][]goja.Callable{}
			}
			b.swContainerListeners[typ] = append(b.swContainerListeners[typ], fn)
		}
		return goja.Undefined()
	})
	return o
}

// claimController implements self.clients.claim()'s page-visible half:
// navigator.serviceWorker.controller becomes this registration's script URL
// (a bare string, not a full ServiceWorker object), and "controllerchange" is
// queued for the page. Queued rather than fired here, because the caller is
// the SW's own script: page code run from inside it could register another
// ServiceWorker, which could claim in turn, without ever returning. Claiming
// a page this registration already controls does nothing.
func (b *binder) claimController(reg *swRegistration) {
	if b.swController == reg {
		return
	}
	b.swController = reg
	b.jobs = append(b.jobs, timerJob{fn: b.wrapJob(b.fireControllerChange), self: goja.Undefined()})
}

// fireControllerChange calls every "controllerchange" listener the page
// registered on navigator.serviceWorker.
func (b *binder) fireControllerChange() {
	for _, fn := range b.swContainerListeners["controllerchange"] {
		if b.expired() {
			return
		}
		b.callSafely(fn, goja.Undefined(), b.vm.NewObject())
	}
}

// inServiceWorker calls fn, which runs script on swb, a ServiceWorker of b.
// Meanwhile b.interrupt reaches swb too, whether or not the worker is still
// b's registration: a worker can unregister itself, or be replaced, and keep
// running. A panic out of the worker's script is returned as an error.
// Calls never nest: a ServiceWorker cannot register another one, and page
// code does not run while a ServiceWorker does.
//
// The worker runs under b's budget of the moment, not the one it was
// registered under: a host event may have brought another since.
func (b *binder) inServiceWorker(swb *binder, fn func() error) (err error) {
	swb.deadman, swb.outlivesCtx = b.deadman, b.outlivesCtx
	b.setRunningServiceWorker(swb)
	defer b.setRunningServiceWorker(nil)
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("service worker panic: %v", r)
		}
	}()
	return fn()
}

// swRegister implements navigator.serviceWorker.register(url, options):
// fetches and runs the SW's own top-level script on its own dedicated binder
// (reusing newWorkerBinder exactly as newWorker does, worker.go), then
// synchronously runs it through install -> activate. No goroutine/channel:
// a registered listener function calling fetch(...).then(...) has every one
// of its reactions fully run by the time callSafely returns — goja's own
// Runtime.leave() drains the job/microtask queue at every Go<->JS call
// boundary (confirmed directly in dop251/goja's runtime.go; this engine
// already relies on the same mechanism for fetch() itself — see its own doc
// comment, net.go) — so install/activate/fetch can each be dispatched with a
// single, ordinary nested Go call.
//
// Reading options and resolving the promise can both run page code (a getter,
// a patched Object.prototype.then); a register() made from there is rejected
// rather than nested inside this one.
func (b *binder) swRegister(scriptArg string, opts goja.Value) goja.Value {
	if b.swRegistering {
		return b.rejected(b.domException("InvalidStateError", "a ServiceWorker registration is already in progress"))
	}
	b.swRegistering = true
	defer func() { b.swRegistering = false }()

	promise, resolve, reject := b.vm.NewPromise()

	abs, ok := resolveURL(b.opt.PageURL, scriptArg)
	if !ok {
		abs = scriptArg
	}
	scope := b.swScope(abs, opts)
	prev := b.currentServiceWorker()
	if prev != nil && prev.scriptURL == abs && prev.scope == scope {
		_ = resolve(prev.pageRegistration)
		return b.vm.ToValue(promise)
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
	// applies for a dedicated Worker (worker.go).
	swOpt := b.opt
	swOpt.PageURL = abs

	reg := &swRegistration{
		scriptURL: abs,
		scope:     scope,
		page:      b,
		listeners: map[string][]goja.Callable{},
	}
	reg.swb = newWorkerBinder(swOpt, b.deadman, root)
	reg.installServiceWorkerGlobals()
	reg.pageRegistration = b.newPageRegistration(reg)

	// Before the script runs, so that a script unregistering itself does.
	b.setServiceWorker(reg)
	err := b.inServiceWorker(reg.swb, func() error {
		if err := reg.swb.runRethrow(src, abs); err != nil {
			return err
		}
		reg.dispatchLifecycle("install")
		// The spec makes the worker active, then dispatches "activate".
		reg.activated = true
		reg.selfRegistration.Set("active", reg.scriptURL)
		reg.dispatchLifecycle("activate")
		return nil
	})
	if err != nil {
		// A failed registration leaves the previous one in place. Rejected on
		// b's own vm/promise, never reg.swb's — mixing goja.Value objects
		// across two *goja.Runtime instances panics ("illegal runtime
		// transition of an Object").
		b.setServiceWorker(prev)
		_ = reject(b.vm.NewGoError(err))
		return b.vm.ToValue(promise)
	}
	_ = resolve(reg.pageRegistration)
	return b.vm.ToValue(promise)
}

// swScope returns the scope of a registration of scriptURL: options.scope
// resolved against the page, or by default the script's own directory.
func (b *binder) swScope(scriptURL string, opts goja.Value) string {
	if o, ok := opts.(*goja.Object); ok {
		if v := o.Get("scope"); v != nil && !goja.IsUndefined(v) {
			if scope, ok := resolveURL(b.opt.PageURL, v.String()); ok {
				return scope
			}
		}
	}
	scope, _ := resolveURL(scriptURL, "./")
	return scope
}

// newPageRegistration builds the page's ServiceWorkerRegistration for reg.
// active is the bare script URL, as for navigator.serviceWorker.controller.
func (b *binder) newPageRegistration(reg *swRegistration) *goja.Object {
	o := b.vm.NewObject()
	o.Set("scope", reg.scope)
	o.Set("installing", goja.Null())
	o.Set("waiting", goja.Null())
	o.Set("active", reg.scriptURL)
	o.Set("update", func(goja.FunctionCall) goja.Value { return b.resolved(goja.Undefined()) })
	o.Set("unregister", func(goja.FunctionCall) goja.Value {
		return b.resolved(b.vm.ToValue(reg.unregister()))
	})
	return o
}

// unregister removes reg from its page and reports whether it was still the
// page's registration: a stale object must not remove its replacement.
func (reg *swRegistration) unregister() bool {
	if reg.page.currentServiceWorker() != reg {
		return false
	}
	reg.page.setServiceWorker(nil)
	return true
}

// installServiceWorkerGlobals wires the SW's own ServiceWorkerGlobalScope: a
// cut-down, purpose-built subset of installWorkerGlobals (worker.go) —
// console and real fetch/Headers/Request/Response/XMLHttpRequest (installNet;
// confirmed, net.go, to have no document dependency), self/globalThis
// aliases, addEventListener for exactly the three lifecycle/fetch event
// types this feature dispatches, and self.skipWaiting()/self.clients.claim()
// each returning an already-settled Promise. Not installWorkerGlobals itself:
// that method hangs off *jsWorker and wires postMessage/onmessage/close()
// machinery tied to jsWorker's own goroutine/channel fields, none of which a
// ServiceWorker's synchronous dispatch (see swRegister's own doc comment)
// uses.
func (reg *swRegistration) installServiceWorkerGlobals() {
	swb := reg.swb
	g := swb.vm.GlobalObject()
	for _, name := range []string{"self", "globalThis"} {
		g.Set(name, g)
	}
	g.Set("console", swb.newConsole())
	swb.installDOMExceptionOnly(g)
	swb.installNet(g)
	swb.installCaches(g)
	swb.installURL(g)
	// location (WorkerLocation): reuses the same newLocation() worker.go's
	// installWorkerGlobals does — it only reads swb.opt.PageURL, which
	// swRegister already set to the SW's own resolved script URL, so
	// self.location.origin is the SW's own origin, matching the spec.
	g.Set("location", swb.newLocation())
	// self.registration (ServiceWorkerRegistration): the same stand-in as
	// newPageRegistration, but built on swb's OWN runtime, since a
	// goja.Object can't cross *goja.Runtime instances. active starts null —
	// real-spec-accurate for an install with no previously-active worker —
	// and swRegister sets it once install completes.
	regObj := swb.vm.NewObject()
	regObj.Set("scope", reg.scope)
	regObj.Set("installing", goja.Null())
	regObj.Set("waiting", goja.Null())
	regObj.Set("active", goja.Null())
	regObj.Set("update", func(goja.FunctionCall) goja.Value { return swb.resolved(goja.Undefined()) })
	regObj.Set("unregister", func(goja.FunctionCall) goja.Value {
		return swb.resolved(swb.vm.ToValue(reg.unregister()))
	})
	reg.selfRegistration = regObj
	g.Set("registration", regObj)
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
		if !reg.activated {
			return swb.rejected(swb.domException("InvalidStateError", "only an active ServiceWorker can claim clients"))
		}
		reg.clientsClaimed = true
		reg.page.claimController(reg)
		return swb.resolved(goja.Undefined())
	})
	g.Set("clients", clients)
}

// dispatchLifecycle calls every listener registered for typ (install or
// activate) with a minimal ExtendableEvent exposing only a no-op waitUntil —
// deliberately not waited on: skipWaiting/clients.claim already resolve
// synchronously and nothing in this feature's own scope needs genuine async
// install work to complete before activation. Call it from inServiceWorker.
func (reg *swRegistration) dispatchLifecycle(typ string) {
	fns := reg.listeners[typ]
	if len(fns) == 0 {
		return
	}
	ev := reg.swb.vm.NewObject()
	ev.Set("waitUntil", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	for _, fn := range fns {
		// Once the budget is spent, stop dispatching — the same check
		// runScripts and drainTimers make before each of their own calls.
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
// navigation). Nothing happens unless the answer makes the page
// cross-origin isolated and it is not already.
func (b *binder) dispatchReloadFetchEvent() {
	reg := b.currentServiceWorker()
	if reg == nil || !reg.activated || len(reg.listeners["fetch"]) == 0 {
		return
	}
	var isolated bool
	if err := b.inServiceWorker(reg.swb, func() error {
		isolated = reg.reloadIsIsolated(b.opt.PageURL)
		return nil
	}); err != nil {
		b.logf("reload: %v", err)
		return
	}
	if !isolated || b.opt.CrossOriginIsolated {
		return
	}
	b.opt.CrossOriginIsolated = true
	g := b.vm.GlobalObject()
	g.Set("crossOriginIsolated", true)
	b.installSharedArrayBuffer(g)
	b.installAtomics(g)
	// The worker served this navigation, so it controls the reloaded page.
	b.swController = reg
	// See coiReloadRequested's own doc comment (js.go): this engine performs
	// no real second navigation, so runScripts replays the page's <script>
	// elements once in its place, now observing crossOriginIsolated true.
	b.coiReloadRequested = true
}

// reloadIsIsolated dispatches "fetch" for a navigation to pageURL and reports
// whether the response the worker answers with, if any, carries the headers
// that make a page cross-origin isolated. Call it from inServiceWorker: the
// response is the worker's own object, so reading it can run its script.
func (reg *swRegistration) reloadIsIsolated(pageURL string) bool {
	swb := reg.swb
	reqObj := swb.vm.NewObject()
	reqObj.Set("url", pageURL)
	reqObj.Set("method", "GET")
	reqObj.Set("mode", "navigate")
	reqObj.Set("cache", "default")

	var responded goja.Value
	evObj := swb.vm.NewObject()
	evObj.Set("request", reqObj)
	evObj.Set("waitUntil", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	evObj.Set("respondWith", func(call goja.FunctionCall) goja.Value {
		responded = call.Argument(0)
		return goja.Undefined()
	})

	for _, fn := range reg.listeners["fetch"] {
		// See dispatchLifecycle's own comment on this same check.
		if swb.expired() {
			return false
		}
		swb.callSafely(fn, goja.Undefined(), evObj)
	}
	if responded == nil {
		return false
	}

	// responded is already fully settled by now — see swRegister's own doc
	// comment on why no explicit await is needed here.
	prom, ok := responded.Export().(*goja.Promise)
	if !ok || prom.State() != goja.PromiseStateFulfilled {
		return false
	}
	respObj, ok := prom.Result().(*goja.Object)
	if !ok {
		return false
	}
	coop := headerFromResponseObject(swb, respObj, "Cross-Origin-Opener-Policy")
	coep := headerFromResponseObject(swb, respObj, "Cross-Origin-Embedder-Policy")
	return crossOriginIsolatedFromHeaderValues(coop, coep)
}

// headerFromResponseObject reads one header off a Response-shaped
// *goja.Object (as returned by newResponse/newResponseFromInit, net.go) by
// invoking its own "headers.get" JS method — the Go-side header map inside
// that Headers object (net.go) is not exported, only reachable through its
// own closures, so this goes through goja.AssertFunction rather than a
// direct Go-side lookup.
//
// It reads nothing once the budget is over: the interrupt may have been spent
// on a listener or on the previous header, and then nothing would stop a
// getter that never returns.
func headerFromResponseObject(swb *binder, respObj *goja.Object, name string) string {
	if swb.interruptReason() != "" {
		return ""
	}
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
