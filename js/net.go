// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"
	"golang.org/x/net/html/charset"
)

// Network limits per render. The overall JS wall-clock budget (b.deadman) bounds
// total time; these bound request count and per-response size so a page cannot
// exhaust memory or issue unbounded requests within the budget.
const (
	// defaultMaxRequests is Options.MaxRequests' zero-value default —
	// confirmed too small for a real workload, not hypothetical: a
	// go-wasmcontainers page fetching ~123 ONNX models plus their own
	// inputs/outputs issues several hundred requests from one page, which
	// the old hardcoded 100 made unconditionally impossible past the
	// first batch. Same "zero selects a sane default, configurable for a
	// larger real workload" convention as MaxResponseBytes right below.
	defaultMaxRequests = 100
	// defaultMaxResponseBytes is Options.MaxResponseBytes' zero-value
	// default, matching MaxWasmModuleBytes/MaxWasmMemoryBytes's own "zero
	// selects a sane default, configurable for a larger real workload"
	// convention — see engine.Engine's own field of the same name for why
	// this needed to become configurable at all (a real ~10 MiB
	// go-wasmcontainers module was silently truncated under the old,
	// hardcoded 8 MiB value).
	defaultMaxResponseBytes = 8 << 20 // 8 MB per response
	perRequestTimeout       = 6 * time.Second
)

// maxResponseBytes resolves Options.MaxResponseBytes: zero (or negative)
// selects defaultMaxResponseBytes, matching MaxWasmModuleBytes's own
// resolver (maxWasmModuleBytes in wasm.go).
func (b *binder) maxResponseBytes() int64 {
	if b.opt.MaxResponseBytes <= 0 {
		return defaultMaxResponseBytes
	}
	return b.opt.MaxResponseBytes
}

// maxRequests resolves Options.MaxRequests: zero (or negative) selects
// defaultMaxRequests, the SAME resolver shape as maxResponseBytes above.
func (b *binder) maxRequests() int {
	if b.opt.MaxRequests <= 0 {
		return defaultMaxRequests
	}
	return b.opt.MaxRequests
}

// doRequest performs a single JS-initiated HTTP request through the engine's
// shared client (b.opt.Client) — the SAME client the engine uses, so any
// transport-level guard (e.g. the browserproxy's SSRF filter) applies to JS
// fetches too. It resolves rawURL against the page base, is bounded by the
// remaining JS budget, and REJECTS (rather than silently truncating) a
// response body larger than maxResponseBytes — see that method's own doc
// comment for the real, confirmed defect this fixed: a response over the
// old hardcoded 8 MiB cap used to come back as an apparently-successful
// fetch() carrying truncated, corrupt bytes, with nothing in the response
// itself (or any error) indicating data was lost.
func (b *binder) doRequest(method, rawURL string, headers map[string]string, body string) (*httpResult, error) {
	if b.opt.Client == nil {
		return nil, errString("no HTTP client available")
	}
	if b.reqCount >= b.maxRequests() {
		return nil, errString("request limit exceeded")
	}
	abs, ok := resolveURL(b.opt.PageURL, rawURL)
	if !ok || !strings.HasPrefix(abs, "http") {
		return nil, errString("unsupported URL: " + rawURL)
	}
	// Bound the request by whatever remains of the JS budget.
	remaining := time.Until(b.deadman)
	if remaining <= 0 {
		return nil, errString("JS budget exhausted")
	}
	if remaining > perRequestTimeout {
		remaining = perRequestTimeout
	}
	b.reqCount++

	ctx, cancel := context.WithTimeout(b.opt.Ctx, remaining)
	defer cancel()
	if method == "" {
		method = http.MethodGet
	}
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, strings.ToUpper(method), abs, rdr)
	if err != nil {
		return nil, err
	}
	if b.opt.UserAgent != "" {
		req.Header.Set("User-Agent", b.opt.UserAgent)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := b.opt.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	limit := b.maxResponseBytes()
	// Read ONE byte past the limit: if that extra byte is actually there,
	// the real body exceeds the limit and this request must REJECT, never
	// silently hand back a truncated prefix as if it were the whole body
	// (the real defect this fixed — io.ReadAll(io.LimitReader(resp.Body,
	// limit)) alone returns a nil error at exactly `limit` bytes whether
	// or not more data existed beyond it, so a caller could never tell a
	// complete small response apart from a truncated large one).
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errString("response body exceeds the configured size limit (" + strconv.FormatInt(limit, 10) + " bytes)")
	}
	final := abs
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL.String()
	}
	return &httpResult{
		status:     resp.StatusCode,
		statusText: strings.TrimSpace(strings.TrimPrefix(resp.Status, strconv.Itoa(resp.StatusCode))),
		headers:    resp.Header,
		raw:        raw,
		finalURL:   final,
		redirected: final != abs,
	}, nil
}

// httpResult is a completed JS-initiated request.
type httpResult struct {
	status     int
	statusText string
	headers    http.Header
	raw        []byte
	finalURL   string
	redirected bool
}

// text decodes the body to UTF-8, honouring the Content-Type charset.
func (r *httpResult) text() string {
	rd, err := charset.NewReader(bytes.NewReader(r.raw), r.headers.Get("Content-Type"))
	if err != nil {
		return string(r.raw)
	}
	out, err := io.ReadAll(rd)
	if err != nil {
		return string(r.raw)
	}
	return string(out)
}

// installNet wires the real fetch/XMLHttpRequest/Headers/MessageChannel surface.
func (b *binder) installNet(g *goja.Object) {
	g.Set("fetch", func(call goja.FunctionCall) goja.Value { return b.fetch(call) })
	g.Set("XMLHttpRequest", func(call goja.ConstructorCall) *goja.Object { return b.newXHR() })
	g.Set("Headers", func(call goja.ConstructorCall) *goja.Object {
		return b.newHeaders(headerMapFromArg(b.vm, call.Argument(0)))
	})
	g.Set("Request", func(call goja.ConstructorCall) *goja.Object {
		o := b.vm.NewObject()
		o.Set("url", call.Argument(0).String())
		o.Set("method", "GET")
		return o
	})
	g.Set("MessageChannel", func(call goja.ConstructorCall) *goja.Object { return b.newMessageChannel() })
	g.Set("Response", func(call goja.ConstructorCall) *goja.Object {
		return b.newResponseFromInit(call)
	})
	g.Set("AbortController", func(call goja.ConstructorCall) *goja.Object { return b.newAbortController() })
}

// newResponseFromInit implements `new Response(body, init)` (Fetch
// Standard §6.3): a Response not backed by a real network fetch — the one
// confirmed-useful case this binding needs it for is a runtime shim's own
// `typeof Response === "function"` capability probe (a common
// feature-detection idiom, confirmed missing live by go-wasmcontainers'
// own worker-side probe) seeing a real constructor instead of a
// ReferenceError, rather than any real code here constructing a mock
// Response itself.
func (b *binder) newResponseFromInit(call goja.ConstructorCall) *goja.Object {
	var raw []byte
	if bodyArg := call.Argument(0); bodyArg != nil && !goja.IsUndefined(bodyArg) && !goja.IsNull(bodyArg) {
		if bs, ok := b.bufferSourceBytes(bodyArg); ok {
			raw = bs
		} else {
			raw = []byte(bodyArg.String())
		}
	}
	status := 200
	statusText := ""
	hdr := http.Header{}
	if initObj, ok := call.Argument(1).(*goja.Object); ok {
		if s := initObj.Get("status"); s != nil && !goja.IsUndefined(s) {
			status = int(s.ToInteger())
		}
		if st := initObj.Get("statusText"); st != nil && !goja.IsUndefined(st) {
			statusText = st.String()
		}
		for k, v := range headerMapFromArg(b.vm, initObj.Get("headers")) {
			hdr.Set(k, v)
		}
	}
	return b.newResponse(&httpResult{status: status, statusText: statusText, headers: hdr, raw: raw})
}

// fetch performs a bounded request through e.Client and returns a real Promise
// that settles synchronously (the IO happens inline); .then/.catch reactions run
// via goja's job queue as the call stack unwinds.
func (b *binder) fetch(call goja.FunctionCall) goja.Value {
	url := fetchURL(call.Argument(0))
	method, headers, body := requestInit(b.vm, call.Argument(1))

	promise, resolve, reject := b.vm.NewPromise()
	// A signal that is ALREADY aborted before fetch() is even called must
	// reject immediately (DOM §3.1/Fetch §4.1's own "signal is aborted"
	// check) — the one case that is real and meaningful for THIS engine's
	// always-synchronous fetch (see this function's own doc comment for
	// why genuine mid-flight cancellation does not apply).
	if initObj, ok := call.Argument(1).(*goja.Object); ok {
		if sig, ok := initObj.Get("signal").(*goja.Object); ok && sig.Get("aborted").ToBoolean() {
			_ = reject(sig.Get("reason"))
			return b.vm.ToValue(promise)
		}
	}
	res, err := b.doRequest(method, url, headers, body)
	if err != nil {
		_ = reject(b.vm.NewTypeError("fetch failed: " + err.Error()))
	} else {
		_ = resolve(b.newResponse(res))
	}
	return b.vm.ToValue(promise)
}

// newResponse builds a Response object over an httpResult. text()/json() return
// already-resolved promises because the body is fully read.
func (b *binder) newResponse(r *httpResult) *goja.Object {
	o := b.vm.NewObject()
	o.Set("ok", r.status >= 200 && r.status < 300)
	o.Set("status", r.status)
	o.Set("statusText", r.statusText)
	o.Set("url", r.finalURL)
	o.Set("redirected", r.redirected)
	o.Set("type", "basic")
	o.Set("bodyUsed", false)
	o.Set("headers", b.newHeaders(httpHeaderMap(r.headers)))
	text := r.text()
	o.Set("text", func(goja.FunctionCall) goja.Value { return b.resolved(b.vm.ToValue(text)) })
	o.Set("json", func(goja.FunctionCall) goja.Value {
		v, err := b.jsonParse(text)
		if err != nil {
			return b.rejected(b.vm.NewTypeError("invalid json: " + err.Error()))
		}
		return b.resolved(v)
	})
	o.Set("arrayBuffer", func(goja.FunctionCall) goja.Value {
		return b.resolved(b.vm.ToValue(b.vm.NewArrayBuffer(append([]byte(nil), r.raw...))))
	})
	o.Set("blob", func(goja.FunctionCall) goja.Value { return b.resolved(b.vm.ToValue(text)) })
	o.Set("clone", func(goja.FunctionCall) goja.Value { return b.newResponse(r) })
	return o
}

// newHeaders builds a Headers object with case-insensitive access. Incoming keys
// are normalised to lower case so header names collide case-insensitively.
func (b *binder) newHeaders(src map[string]string) *goja.Object {
	m := make(map[string]string, len(src))
	for k, v := range src {
		m[strings.ToLower(k)] = v
	}
	// sortedKeys returns m's own keys, lower-case and SORTED — the Fetch
	// Standard's own pair-iterable definition for Headers requires
	// iterating "header list, sorted and combined" by name; forEach/
	// entries/keys/values (and Symbol.iterator, which defaults to
	// entries()) all go through this ONE function so they agree with
	// each other, not just internally with Go's own map iteration order
	// (which is deliberately randomised and would otherwise make two
	// forEach calls over the SAME Headers disagree on order).
	sortedKeys := func() []string {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return keys
	}
	o := b.vm.NewObject()
	o.Set("get", func(call goja.FunctionCall) goja.Value {
		if v, ok := m[strings.ToLower(call.Argument(0).String())]; ok {
			return b.vm.ToValue(v)
		}
		return goja.Null()
	})
	o.Set("has", func(call goja.FunctionCall) goja.Value {
		_, ok := m[strings.ToLower(call.Argument(0).String())]
		return b.vm.ToValue(ok)
	})
	o.Set("set", func(call goja.FunctionCall) goja.Value {
		m[strings.ToLower(call.Argument(0).String())] = call.Argument(1).String()
		return goja.Undefined()
	})
	o.Set("append", func(call goja.FunctionCall) goja.Value {
		k := strings.ToLower(call.Argument(0).String())
		v := call.Argument(1).String()
		if old, ok := m[k]; ok {
			m[k] = old + ", " + v
		} else {
			m[k] = v
		}
		return goja.Undefined()
	})
	o.Set("delete", func(call goja.FunctionCall) goja.Value {
		delete(m, strings.ToLower(call.Argument(0).String()))
		return goja.Undefined()
	})
	o.Set("forEach", func(call goja.FunctionCall) goja.Value {
		if fn, ok := goja.AssertFunction(call.Argument(0)); ok {
			for _, k := range sortedKeys() {
				b.callSafely(fn, goja.Undefined(), b.vm.ToValue(m[k]), b.vm.ToValue(k))
			}
		}
		return goja.Undefined()
	})
	// entries()/keys()/values() (Fetch §5.2's own pair-iterable, iterated
	// sorted-and-combined — confirmed directly needed by go-wasmcontainers:
	// Go's own js/wasm net/http transport, net/http/roundtrip_js.go, calls
	// `result.Get("headers").Call("entries")` on every fetch response and
	// panicked outright when the method did not exist at all). Each
	// returns a FRESH iterator over a snapshot of the CURRENT keys/values
	// at call time — matching the spec's own "a new Headers Iterator" per
	// call, not a live view that would see a later append/delete.
	entriesFn := func(goja.FunctionCall) goja.Value {
		keys := sortedKeys()
		pairs := make([]goja.Value, len(keys))
		for i, k := range keys {
			pairs[i] = b.vm.NewArray(k, m[k])
		}
		return b.newArrayIterator(pairs)
	}
	o.Set("entries", entriesFn)
	o.Set("keys", func(goja.FunctionCall) goja.Value {
		keys := sortedKeys()
		vals := make([]goja.Value, len(keys))
		for i, k := range keys {
			vals[i] = b.vm.ToValue(k)
		}
		return b.newArrayIterator(vals)
	})
	o.Set("values", func(goja.FunctionCall) goja.Value {
		keys := sortedKeys()
		vals := make([]goja.Value, len(keys))
		for i, k := range keys {
			vals[i] = b.vm.ToValue(m[k])
		}
		return b.newArrayIterator(vals)
	})
	_ = o.DefineDataPropertySymbol(goja.SymIterator, b.vm.ToValue(entriesFn), goja.FLAG_FALSE, goja.FLAG_TRUE, goja.FLAG_FALSE)
	return o
}

// newArrayIterator builds a JS iterator object (the `next()` ->
// `{done, value}` protocol every `for...of` loop and manual `.next()`
// call alike rely on) over a pre-materialized slice of values — the one
// path Headers' own entries()/keys()/values() all share. Also self-
// iterable (`[Symbol.iterator]` returns itself), matching what a real
// iterator object returned by entries()/keys()/values() does, so
// `for (const x of headers.entries())` works too, not just a bare
// `.next()` call.
func (b *binder) newArrayIterator(values []goja.Value) *goja.Object {
	i := 0
	it := b.vm.NewObject()
	it.Set("next", func(goja.FunctionCall) goja.Value {
		res := b.vm.NewObject()
		if i >= len(values) {
			res.Set("done", true)
			res.Set("value", goja.Undefined())
		} else {
			res.Set("done", false)
			res.Set("value", values[i])
			i++
		}
		return res
	})
	_ = it.DefineDataPropertySymbol(goja.SymIterator, b.vm.ToValue(func(goja.FunctionCall) goja.Value { return it }), goja.FLAG_FALSE, goja.FLAG_TRUE, goja.FLAG_FALSE)
	return it
}

// newAbortController builds a real AbortController/AbortSignal pair (DOM
// Standard §3.1) — confirmed directly needed by go-wasmcontainers: Go's
// own js/wasm net/http transport calls `new AbortController()` before
// EVERY fetch and passes its `.signal` in the fetch init object, so the
// global's mere absence threw "AbortController is not defined" before any
// fetch could even start. This engine's own fetch() always completes
// synchronously (the real I/O already happened inline by the time fetch()
// returns — see fetch's own doc comment), so there is no genuinely
// in-flight request for abort() to interrupt; `signal.aborted`/`.reason`
// are still real and checked by fetch() itself (requestInit/fetch below)
// for the one case that IS meaningful here: a signal already aborted
// BEFORE fetch() is even called must reject immediately, not be silently
// ignored.
func (b *binder) newAbortController() *goja.Object {
	ctrl := b.vm.NewObject()
	signal := b.vm.NewObject()
	signal.Set("aborted", false)
	signal.Set("reason", goja.Undefined())
	signal.Set("onabort", goja.Null())
	signal.Set("addEventListener", func(call goja.FunctionCall) goja.Value {
		if call.Argument(0).String() == "abort" {
			signal.Set("onabort", call.Argument(1))
		}
		return goja.Undefined()
	})
	signal.Set("removeEventListener", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	signal.Set("throwIfAborted", func(goja.FunctionCall) goja.Value {
		if signal.Get("aborted").ToBoolean() {
			panic(signal.Get("reason"))
		}
		return goja.Undefined()
	})
	ctrl.Set("signal", signal)
	ctrl.Set("abort", func(call goja.FunctionCall) goja.Value {
		if signal.Get("aborted").ToBoolean() {
			return goja.Undefined()
		}
		reason := call.Argument(0)
		if reason == nil || goja.IsUndefined(reason) {
			reason = b.domException("AbortError", "signal is aborted without reason")
		}
		signal.Set("aborted", true)
		signal.Set("reason", reason)
		ev := b.newEvent("abort")
		ev.Set("target", signal)
		if fn := b.handlerFunc(signal.Get("onabort")); fn != nil {
			b.callSafely(fn, signal, ev)
		}
		return goja.Undefined()
	})
	return ctrl
}

// resolved / rejected build already-settled promises.
func (b *binder) resolved(v goja.Value) goja.Value {
	p, resolve, _ := b.vm.NewPromise()
	_ = resolve(v)
	return b.vm.ToValue(p)
}

func (b *binder) rejected(v goja.Value) goja.Value {
	p, _, reject := b.vm.NewPromise()
	_ = reject(v)
	return b.vm.ToValue(p)
}

// jsonParse runs the runtime's JSON.parse on s.
func (b *binder) jsonParse(s string) (goja.Value, error) {
	jsonObj, ok := b.vm.GlobalObject().Get("JSON").(*goja.Object)
	if !ok {
		return nil, errString("no JSON global")
	}
	parse, ok := goja.AssertFunction(jsonObj.Get("parse"))
	if !ok {
		return nil, errString("no JSON.parse")
	}
	return parse(goja.Undefined(), b.vm.ToValue(s))
}

// newXHR builds a working XMLHttpRequest backed by e.Client. Synchronous sends
// complete inline; asynchronous sends complete inline too but deliver their
// readystatechange/load callbacks via the bounded timer drain, keeping ordering
// deterministic.
func (b *binder) newXHR() *goja.Object {
	o := b.vm.NewObject()
	st := &xhrState{method: "GET", async: true, reqHeaders: map[string]string{}}

	b.accessor(o, "readyState", func() goja.Value { return b.vm.ToValue(st.readyState) }, nil)
	b.accessor(o, "status", func() goja.Value { return b.vm.ToValue(st.status) }, nil)
	b.accessor(o, "statusText", func() goja.Value { return b.vm.ToValue(st.statusText) }, nil)
	b.accessor(o, "responseText", func() goja.Value { return b.vm.ToValue(st.responseText) }, nil)
	b.accessor(o, "responseURL", func() goja.Value { return b.vm.ToValue(st.responseURL) }, nil)
	b.accessor(o, "response", func() goja.Value {
		if st.responseType == "json" && st.responseText != "" {
			if v, err := b.jsonParse(st.responseText); err == nil {
				return v
			}
		}
		return b.vm.ToValue(st.responseText)
	}, nil)
	b.accessor(o, "responseType",
		func() goja.Value { return b.vm.ToValue(st.responseType) },
		func(v goja.Value) { st.responseType = v.String() })
	b.accessor(o, "onreadystatechange",
		func() goja.Value { return orUndefined(st.onReadyStateChange) },
		func(v goja.Value) { st.onReadyStateChange = v })
	b.accessor(o, "onload", func() goja.Value { return orUndefined(st.onLoad) }, func(v goja.Value) { st.onLoad = v })
	b.accessor(o, "onerror", func() goja.Value { return orUndefined(st.onError) }, func(v goja.Value) { st.onError = v })
	b.accessor(o, "timeout", func() goja.Value { return b.vm.ToValue(0) }, func(goja.Value) {})
	b.accessor(o, "withCredentials", func() goja.Value { return b.vm.ToValue(false) }, func(goja.Value) {})

	o.Set("open", func(call goja.FunctionCall) goja.Value {
		st.method = call.Argument(0).String()
		st.url = call.Argument(1).String()
		if len(call.Arguments) >= 3 {
			st.async = call.Argument(2).ToBoolean()
		}
		b.setXHRReady(o, st, 1) // OPENED
		return goja.Undefined()
	})
	o.Set("setRequestHeader", func(call goja.FunctionCall) goja.Value {
		st.reqHeaders[call.Argument(0).String()] = call.Argument(1).String()
		return goja.Undefined()
	})
	o.Set("send", func(call goja.FunctionCall) goja.Value {
		body := ""
		if a := call.Argument(0); !goja.IsUndefined(a) && !goja.IsNull(a) {
			body = a.String()
		}
		res, err := b.doRequest(st.method, st.url, st.reqHeaders, body)
		complete := func() {
			if err != nil {
				st.readyState = 4
				b.fireXHR(o, st, "error")
				b.fireXHR(o, st, "readystatechange")
				return
			}
			st.status = res.status
			st.statusText = res.statusText
			st.responseText = res.text()
			st.responseURL = res.finalURL
			st.readyState = 4
			b.fireXHR(o, st, "readystatechange")
			b.fireXHR(o, st, "load")
		}
		if st.async {
			// Deliver callbacks on the event loop, not inline.
			b.jobs = append(b.jobs, timerJob{fn: b.wrapJob(complete), self: goja.Undefined()})
		} else {
			complete()
		}
		return goja.Undefined()
	})
	o.Set("abort", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	o.Set("getResponseHeader", func(call goja.FunctionCall) goja.Value { return goja.Null() })
	o.Set("getAllResponseHeaders", func(goja.FunctionCall) goja.Value { return b.vm.ToValue("") })
	o.Set("overrideMimeType", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	o.Set("addEventListener", func(call goja.FunctionCall) goja.Value {
		st.listeners = append(st.listeners, xhrListener{typ: call.Argument(0).String(), fn: call.Argument(1)})
		return goja.Undefined()
	})
	o.Set("removeEventListener", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	o.Set("dispatchEvent", func(goja.FunctionCall) goja.Value { return b.vm.ToValue(true) })
	return o
}

// xhrState holds one XHR's mutable state.
type xhrState struct {
	method, url        string
	async              bool
	reqHeaders         map[string]string
	readyState         int
	status             int
	statusText         string
	responseText       string
	responseURL        string
	responseType       string
	onReadyStateChange goja.Value
	onLoad             goja.Value
	onError            goja.Value
	listeners          []xhrListener
}

type xhrListener struct {
	typ string
	fn  goja.Value
}

// setXHRReady updates readyState and fires the change synchronously.
func (b *binder) setXHRReady(o *goja.Object, st *xhrState, state int) {
	st.readyState = state
	b.fireXHR(o, st, "readystatechange")
}

// fireXHR invokes the on<type> property handler plus any matching listeners.
func (b *binder) fireXHR(o *goja.Object, st *xhrState, typ string) {
	ev := b.newEvent(typ)
	ev.Set("target", o)
	var direct goja.Value
	switch typ {
	case "readystatechange":
		direct = st.onReadyStateChange
	case "load":
		direct = st.onLoad
	case "error":
		direct = st.onError
	}
	if fn := b.handlerFunc(direct); fn != nil {
		b.callSafely(fn, o, ev)
	}
	for _, l := range st.listeners {
		if l.typ == typ {
			if fn := b.handlerFunc(l.fn); fn != nil {
				b.callSafely(fn, o, ev)
			}
		}
	}
}

// wrapJob adapts a Go closure into a goja.Callable for the timer queue.
func (b *binder) wrapJob(fn func()) goja.Callable {
	return func(this goja.Value, args ...goja.Value) (goja.Value, error) {
		fn()
		return goja.Undefined(), nil
	}
}

// newMessageChannel builds a MessageChannel whose ports deliver postMessage
// payloads to the peer port's onmessage via the bounded event loop. React's
// scheduler relies on this; without it React falls back to setTimeout, but the
// channel keeps its scheduling faithful and bounded.
func (b *binder) newMessageChannel() *goja.Object {
	ch := b.vm.NewObject()
	p1 := b.vm.NewObject()
	p2 := b.vm.NewObject()
	b.wirePort(p1, p2)
	b.wirePort(p2, p1)
	ch.Set("port1", p1)
	ch.Set("port2", p2)
	return ch
}

// wirePort makes src.postMessage schedule delivery to dst's message handlers.
func (b *binder) wirePort(src, dst *goja.Object) {
	src.Set("postMessage", func(call goja.FunctionCall) goja.Value {
		data := call.Argument(0)
		b.jobs = append(b.jobs, timerJob{fn: b.wrapJob(func() {
			ev := b.newEvent("message")
			ev.Set("data", data)
			ev.Set("target", dst)
			if fn := b.handlerFunc(dst.Get("onmessage")); fn != nil {
				b.callSafely(fn, dst, ev)
			}
		}), self: goja.Undefined()})
		return goja.Undefined()
	})
	src.Set("onmessage", goja.Null())
	src.Set("start", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	src.Set("close", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	src.Set("addEventListener", func(call goja.FunctionCall) goja.Value {
		if call.Argument(0).String() == "message" {
			src.Set("onmessage", call.Argument(1))
		}
		return goja.Undefined()
	})
	src.Set("removeEventListener", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
}

// --- helpers -----------------------------------------------------------------

// errString is a tiny error type for internal messages.
type errString string

func (e errString) Error() string { return string(e) }

func orUndefined(v goja.Value) goja.Value {
	if v == nil {
		return goja.Undefined()
	}
	return v
}

// fetchURL extracts the URL from a fetch resource argument (string or Request).
func fetchURL(v goja.Value) string {
	if obj, ok := v.(*goja.Object); ok {
		if u := obj.Get("url"); u != nil && !goja.IsUndefined(u) {
			return u.String()
		}
	}
	return v.String()
}

// requestInit extracts method/headers/body from a fetch init object.
func requestInit(vm *goja.Runtime, v goja.Value) (method string, headers map[string]string, body string) {
	method, headers, body = "GET", map[string]string{}, ""
	obj, ok := v.(*goja.Object)
	if !ok {
		return
	}
	if m := obj.Get("method"); m != nil && !goja.IsUndefined(m) {
		method = m.String()
	}
	if bd := obj.Get("body"); bd != nil && !goja.IsUndefined(bd) && !goja.IsNull(bd) {
		body = bd.String()
	}
	for k, v := range headerMapFromArg(vm, obj.Get("headers")) {
		headers[k] = v
	}
	return
}

// headerMapFromArg reads a headers argument (a plain object or a Headers-like
// object) into a name->value map. vm is needed only to wrap the Go callback
// passed to a Headers-like object's own "forEach" below — AssertFunction's
// result is invoked with goja.Value arguments, never Go ones, so the
// callback itself must be a goja.Value too.
func headerMapFromArg(vm *goja.Runtime, v goja.Value) map[string]string {
	out := map[string]string{}
	obj, ok := v.(*goja.Object)
	if !ok {
		return out
	}
	// A real Headers instance (from newHeaders, above) stores its data in a
	// closed-over Go map, never as own JS properties — obj.Keys() on one
	// returns its METHOD names ("get", "set", "forEach", ...), not header
	// names. The Fetch Standard's own HeadersInit allows passing an
	// existing Headers object (`new Headers(response.headers)`, the
	// coi-serviceworker polyfill's own idiom for cloning-then-overriding a
	// response's headers) — detect that shape by its callable "forEach"
	// and drain it through the SAME iteration a script would use, instead
	// of silently losing every header.
	if fn, ok := goja.AssertFunction(obj.Get("forEach")); ok {
		cb := func(call goja.FunctionCall) goja.Value {
			value := call.Argument(0).String()
			name := call.Argument(1).String()
			out[name] = value
			return goja.Undefined()
		}
		_, _ = fn(obj, vm.ToValue(cb))
		return out
	}
	for _, k := range obj.Keys() {
		val := obj.Get(k)
		if val != nil && !goja.IsUndefined(val) {
			out[k] = val.String()
		}
	}
	return out
}

// httpHeaderMap flattens an http.Header into a lowercased single-value map.
func httpHeaderMap(h http.Header) map[string]string {
	out := map[string]string{}
	for k, vs := range h {
		if len(vs) > 0 {
			out[strings.ToLower(k)] = strings.Join(vs, ", ")
		}
	}
	return out
}
