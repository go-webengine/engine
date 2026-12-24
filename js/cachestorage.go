// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/dop251/goja"
)

// These bound what a single render may accumulate in Cache Storage: named
// caches, entries across all of them, and the bytes those entries hold — the
// same "generous for any real page, bounded worst case" convention as
// maxCloneNodes (dom.go).
const (
	maxCacheNames   = 1000
	maxCacheEntries = 1000
	maxCacheBytes   = 256 << 20
)

// cacheEntry is a Cache Storage entry held as plain, VM-agnostic Go data,
// never a *goja.Object: a ServiceWorker's own fetch/install/activate
// handlers run on a different *goja.Runtime (reg.swb.vm, see
// serviceworker.go) than the page that registered it, and goja's own
// documented contract forbids passing object values between runtimes. put()
// extracts these fields out of a Response object using only that
// Response's own methods/properties, inside the single VM that called
// put(); match() rebuilds a fresh *goja.Object via newResponse (net.go) on
// whichever binder's VM is calling match(), reusing that already-tested
// Response-construction primitive rather than inventing a second one.
//
// An entry is immutable once stored: match uses it after releasing cacheMu,
// so put replaces the pointer to an entry and never writes through it.
type cacheEntry struct {
	url        string
	status     int
	statusText string
	headers    http.Header
	body       []byte
}

// size is what e counts for against maxCacheBytes.
func (e *cacheEntry) size() int {
	n := len(e.url) + len(e.statusText) + len(e.body)
	for k, vs := range e.headers {
		for _, v := range vs {
			n += len(k) + len(v)
		}
	}
	return n
}

// jsCacheData is the real Cache Storage state — named caches, each an
// ordered list of entries (first match wins, matching the Cache Standard's
// own "first match" rule), plus running totals across every named cache,
// held under maxCacheEntries and maxCacheBytes. Only ever populated on the
// ROOT binder, lazily, the first time any binder (page or
// worker/ServiceWorker) touches caches — see cacheMu/cacheStore below, the
// same root-delegation shape as wasmRT/wasmInstantiateMu (wasm.go) and logMu
// (js.go).
type jsCacheData struct {
	named map[string][]*cacheEntry
	order []string // the keys of named, oldest cache first
	count int      // entries in all caches
	bytes int      // their total size
}

// create adds an empty cache called name unless there is one already. It
// reports false if that would exceed maxCacheNames.
func (d *jsCacheData) create(name string) bool {
	if _, ok := d.named[name]; ok {
		return true
	}
	if len(d.named) >= maxCacheNames {
		return false
	}
	d.named[name] = nil
	d.order = append(d.order, name)
	return true
}

// put stores e in the cache called name, in place of the entry with the same
// URL if there is one. It reports false, changing nothing, if that would
// exceed one of the limits.
func (d *jsCacheData) put(name string, e *cacheEntry) bool {
	entries := d.named[name]
	i := slices.IndexFunc(entries, func(old *cacheEntry) bool { return old.url == e.url })
	bytes := d.bytes + e.size()
	if i >= 0 {
		bytes -= entries[i].size()
	} else if d.count >= maxCacheEntries {
		return false
	}
	// create: a script may still hold a cache it has deleted.
	if bytes > maxCacheBytes || !d.create(name) {
		return false
	}
	d.bytes = bytes
	if i >= 0 {
		entries[i] = e
		return true
	}
	d.named[name] = append(entries, e)
	d.count++
	return true
}

// cacheMu returns the mutex guarding the root binder's cache state. Cache
// Storage is per-origin, shared between a page and every ServiceWorker it
// registers (sw.js's own activate/fetch handlers run on swRegister's own
// swb, a different binder than the page that registered it), and
// worker/SW goroutines run concurrently with the page's own.
func (b *binder) cacheMu() *sync.Mutex {
	if b.rootBinder != nil {
		return b.rootBinder.cacheMu()
	}
	return &b.cacheLock
}

// cacheStore returns the root binder's *jsCacheData, creating it on first
// use.
func (b *binder) cacheStore() *jsCacheData {
	if b.rootBinder != nil {
		return b.rootBinder.cacheStore()
	}
	if b.cacheData == nil {
		b.cacheData = &jsCacheData{named: map[string][]*cacheEntry{}}
	}
	return b.cacheData
}

// stripSearch trims a URL at its first "?", matching Cache.match's own
// {ignoreSearch: true} option (Service Workers §7.4) — compare paths
// without regard to query string.
func stripSearch(u string) string {
	if i := strings.IndexByte(u, '?'); i >= 0 {
		return u[:i]
	}
	return u
}

// installCaches wires the global `caches` (CacheStorage). Called from
// window.go (the page), serviceworker.go (a ServiceWorker's own global),
// and worker.go (a dedicated Worker) — every context the Fetch/Cache
// Standards expose caches on.
func (b *binder) installCaches(g *goja.Object) {
	cs := b.vm.NewObject()
	cs.Set("open", func(call goja.FunctionCall) goja.Value {
		name := call.Argument(0).String()
		mu := b.cacheMu()
		mu.Lock()
		ok := b.cacheStore().create(name)
		mu.Unlock()
		if !ok {
			return b.rejected(b.domException("QuotaExceededError", "cache storage limit exceeded"))
		}
		return b.resolved(b.vm.ToValue(b.newCache(name)))
	})
	cs.Set("has", func(call goja.FunctionCall) goja.Value {
		name := call.Argument(0).String()
		mu := b.cacheMu()
		mu.Lock()
		_, ok := b.cacheStore().named[name]
		mu.Unlock()
		return b.resolved(b.vm.ToValue(ok))
	})
	cs.Set("keys", func(call goja.FunctionCall) goja.Value {
		mu := b.cacheMu()
		mu.Lock()
		order := b.cacheStore().order
		vals := make([]interface{}, len(order))
		for i, n := range order {
			vals[i] = n
		}
		mu.Unlock()
		return b.resolved(b.vm.ToValue(vals))
	})
	cs.Set("delete", func(call goja.FunctionCall) goja.Value {
		name := call.Argument(0).String()
		mu := b.cacheMu()
		mu.Lock()
		store := b.cacheStore()
		entries, ok := store.named[name]
		if ok {
			store.count -= len(entries)
			for _, e := range entries {
				store.bytes -= e.size()
			}
			delete(store.named, name)
			store.order = slices.DeleteFunc(store.order, func(n string) bool { return n == name })
		}
		mu.Unlock()
		return b.resolved(b.vm.ToValue(ok))
	})
	cs.Set("match", func(call goja.FunctionCall) goja.Value {
		reqURL, ok := b.cacheRequestURL(call.Argument(0))
		if !ok {
			return b.resolved(goja.Undefined())
		}
		ignoreSearch := optionsFlag(call.Argument(1), "ignoreSearch")
		mu := b.cacheMu()
		mu.Lock()
		store := b.cacheStore()
		var found *cacheEntry
		for _, name := range store.order {
			if e := matchEntries(store.named[name], reqURL, ignoreSearch); e != nil {
				found = e
				break
			}
		}
		mu.Unlock()
		if found == nil {
			return b.resolved(goja.Undefined())
		}
		return b.resolved(b.vm.ToValue(b.newResponse(cacheEntryResult(found))))
	})
	g.Set("caches", cs)
}

// matchEntries returns the first entry (in document order within entries)
// matching reqURL, honouring ignoreSearch — the Cache Standard's own
// "first match" semantics.
func matchEntries(entries []*cacheEntry, reqURL string, ignoreSearch bool) *cacheEntry {
	for _, e := range entries {
		if ignoreSearch {
			if stripSearch(e.url) == stripSearch(reqURL) {
				return e
			}
		} else if e.url == reqURL {
			return e
		}
	}
	return nil
}

// cacheEntryResult converts a cacheEntry back into an httpResult, the
// shape newResponse (net.go) already knows how to turn into a fresh
// Response object.
func cacheEntryResult(e *cacheEntry) *httpResult {
	return &httpResult{
		status:     e.status,
		statusText: e.statusText,
		headers:    e.headers,
		raw:        e.body,
		finalURL:   e.url,
	}
}

// optionsFlag reads a boolean flag off an options-shaped argument (e.g.
// Cache.match's {ignoreSearch: true}); missing/non-object/non-boolean all
// read as false.
func optionsFlag(v goja.Value, name string) bool {
	obj, ok := v.(*goja.Object)
	if !ok {
		return false
	}
	flag := obj.Get(name)
	return flag != nil && !goja.IsUndefined(flag) && flag.ToBoolean()
}

// cacheRequestURL extracts the request URL Cache.put/match key on, from
// either a plain string or a Request-shaped object's own "url" property
// (the net.go Request constructor, and sw.js's own FetchEvent.request,
// both expose "url" this way). A relative URL is resolved against b's own
// page or worker script, so that "/a" and its absolute form are one entry, and
// its fragment is dropped, as the Cache Standard does when it compares URLs. A
// string that is no URL is not a request.
func (b *binder) cacheRequestURL(v goja.Value) (string, bool) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return "", false
	}
	if obj, ok := v.(*goja.Object); ok {
		if v = obj.Get("url"); v == nil || goja.IsUndefined(v) {
			return "", false
		}
	}
	u, err := url.Parse(strings.TrimSpace(v.String()))
	if err != nil {
		return "", false
	}
	if base, err := url.Parse(b.opt.PageURL); err == nil {
		u = base.ResolveReference(u)
	}
	u.Fragment, u.RawFragment = "", ""
	return u.String(), true
}

// newCache builds one Cache object (named name) with put/match/delete,
// backed by the root binder's shared jsCacheData.
func (b *binder) newCache(name string) *goja.Object {
	o := b.vm.NewObject()
	o.Set("put", func(call goja.FunctionCall) goja.Value {
		reqURL, ok := b.cacheRequestURL(call.Argument(0))
		if !ok {
			return b.rejected(b.vm.NewTypeError("Cache.put: invalid request"))
		}
		respObj, ok := call.Argument(1).(*goja.Object)
		if !ok {
			return b.rejected(b.vm.NewTypeError("Cache.put: invalid response"))
		}
		entry, ok := b.responseObjectToCacheEntry(reqURL, respObj)
		if !ok {
			return b.rejected(b.vm.NewTypeError("Cache.put: could not read response"))
		}
		mu := b.cacheMu()
		mu.Lock()
		ok = b.cacheStore().put(name, &entry)
		mu.Unlock()
		if !ok {
			return b.rejected(b.domException("QuotaExceededError", "cache storage limit exceeded"))
		}
		return b.resolved(goja.Undefined())
	})
	o.Set("match", func(call goja.FunctionCall) goja.Value {
		reqURL, ok := b.cacheRequestURL(call.Argument(0))
		if !ok {
			return b.resolved(goja.Undefined())
		}
		ignoreSearch := optionsFlag(call.Argument(1), "ignoreSearch")
		mu := b.cacheMu()
		mu.Lock()
		found := matchEntries(b.cacheStore().named[name], reqURL, ignoreSearch)
		mu.Unlock()
		if found == nil {
			return b.resolved(goja.Undefined())
		}
		return b.resolved(b.vm.ToValue(b.newResponse(cacheEntryResult(found))))
	})
	o.Set("delete", func(call goja.FunctionCall) goja.Value {
		reqURL, ok := b.cacheRequestURL(call.Argument(0))
		if !ok {
			return b.resolved(b.vm.ToValue(false))
		}
		mu := b.cacheMu()
		mu.Lock()
		store := b.cacheStore()
		entries := store.named[name]
		out := entries[:0]
		removed := false
		for _, e := range entries {
			if e.url == reqURL {
				removed = true
				store.count--
				store.bytes -= e.size()
				continue
			}
			out = append(out, e)
		}
		if removed { // else name may be a deleted cache, not to be re-created
			store.named[name] = out
		}
		mu.Unlock()
		return b.resolved(b.vm.ToValue(removed))
	})
	return o
}

// responseObjectToCacheEntry extracts a cacheEntry's worth of plain data
// out of a Response-shaped *goja.Object, using only that object's own
// properties/methods — all within the single VM that owns respObj, so no
// cross-runtime object read occurs (see this file's own top-of-file
// doc comment).
func (b *binder) responseObjectToCacheEntry(reqURL string, respObj *goja.Object) (cacheEntry, bool) {
	body, ok := b.responseObjectBytes(respObj)
	if !ok {
		return cacheEntry{}, false
	}
	status := 200
	if s := respObj.Get("status"); s != nil && !goja.IsUndefined(s) {
		status = int(s.ToInteger())
	}
	statusText := ""
	if st := respObj.Get("statusText"); st != nil && !goja.IsUndefined(st) {
		statusText = st.String()
	}
	hdr := http.Header{}
	for k, v := range headerMapFromArg(b.vm, respObj.Get("headers")) {
		hdr.Set(k, v)
	}
	return cacheEntry{url: reqURL, status: status, statusText: statusText, headers: hdr, body: body}, true
}

// responseObjectBytes reads a Response-shaped object's body via its own
// arrayBuffer() method. Every Response this engine builds (newResponse,
// net.go) has already fully read its body, so arrayBuffer() returns an
// ALREADY-FULFILLED promise — the same assumption dispatchReloadFetchEvent
// (serviceworker.go) makes reading a fetch handler's own respondWith
// value, and the same goja.ArrayBuffer-export idiom opfs.go/crypto.go use
// to get a real backing slice.
func (b *binder) responseObjectBytes(respObj *goja.Object) ([]byte, bool) {
	fn, ok := goja.AssertFunction(respObj.Get("arrayBuffer"))
	if !ok {
		return nil, false
	}
	result, err := fn(respObj)
	if err != nil {
		return nil, false
	}
	prom, ok := result.Export().(*goja.Promise)
	if !ok || prom.State() != goja.PromiseStateFulfilled {
		return nil, false
	}
	ab, ok := prom.Result().Export().(goja.ArrayBuffer)
	if !ok {
		return nil, false
	}
	return append([]byte(nil), ab.Bytes()...), true
}
