// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"strconv"
	"testing"
)

// TestCachesOpenHasKeysDelete proves the CacheStorage interface itself
// (caches.open/has/keys/delete) — the real confirmed trigger was
// `ReferenceError: caches is not defined` on a page whose ServiceWorker
// calls these during install, before any Cache.put ever runs.
func TestCachesOpenHasKeysDelete(t *testing.T) {
	_, logs, res := runJS(t, page(`
		caches.open('v1').then(function(c) {
			console.log('opened=' + (typeof c));
			return caches.has('v1');
		}).then(function(has) {
			console.log('has=' + has);
			return caches.keys();
		}).then(function(keys) {
			console.log('keys=' + JSON.stringify(keys));
			return caches.delete('v1');
		}).then(function(deleted) {
			console.log('deleted=' + deleted);
			return caches.has('v1');
		}).then(function(has) {
			console.log('hasAfterDelete=' + has);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs,
		"opened=object",
		"has=true",
		`keys=["v1"]`,
		"deleted=true",
		"hasAfterDelete=false",
	)
}

// TestCachePutMatchDelete proves the Cache interface's own put/match/delete
// round trip — a ServiceWorker's install handler calling
// `cache.put(url, response)` followed by a later fetch handler's
// `cache.match(request)`, the actual real-world shape (serviceworker.go's
// own dispatchReloadFetchEvent reads a fetch handler's respondWith value
// the same way).
func TestCachePutMatchDelete(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var cache;
		caches.open('v1').then(function(c) {
			cache = c;
			return cache.put('/a.txt', new Response('hello', { status: 200 }));
		}).then(function() {
			return cache.match('/a.txt');
		}).then(function(r) {
			console.log('matchFound=' + (r !== undefined));
			console.log('status=' + r.status);
			return r.text();
		}).then(function(body) {
			console.log('body=' + body);
			return cache.delete('/a.txt');
		}).then(function(deleted) {
			console.log('deleted=' + deleted);
			return cache.match('/a.txt');
		}).then(function(r) {
			console.log('matchAfterDelete=' + (r === undefined));
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs,
		"matchFound=true",
		"status=200",
		"body=hello",
		"deleted=true",
		"matchAfterDelete=true",
	)
}

// TestCacheStorageMatchSearchesAllCaches proves CacheStorage.match (as
// opposed to one Cache's own match) searches across every named cache, the
// Cache Standard's own "first match wins" rule this engine's matchEntries
// implements (cachestorage.go).
func TestCacheStorageMatchSearchesAllCaches(t *testing.T) {
	_, logs, res := runJS(t, page(`
		caches.open('other').then(function(c) {
			return c.put('/b.txt', new Response('from-other-cache'));
		}).then(function() {
			return caches.match('/b.txt');
		}).then(function(r) {
			return r.text();
		}).then(function(body) {
			console.log('body=' + body);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "body=from-other-cache")
}

// TestCacheMatchIgnoreSearch proves the {ignoreSearch: true} option
// (Service Workers §7.4): a cached URL with no query string still matches a
// lookup URL that has one, once ignoreSearch is set.
func TestCacheMatchIgnoreSearch(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var cache;
		caches.open('v1').then(function(c) {
			cache = c;
			return cache.put('/a.txt', new Response('x'));
		}).then(function() {
			return cache.match('/a.txt?x=1');
		}).then(function(r) {
			console.log('withoutIgnoreSearch=' + (r === undefined));
			return cache.match('/a.txt?x=1', { ignoreSearch: true });
		}).then(function(r) {
			console.log('withIgnoreSearch=' + (r !== undefined));
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "withoutIgnoreSearch=true", "withIgnoreSearch=true")
}

// TestCacheMuAndStoreDelegateToRootBinder proves cacheMu/cacheStore's own
// delegation (cachestorage.go:56,65): a non-root binder (a worker or
// ServiceWorker, modeled directly here as a binder whose rootBinder points
// at another binder, the same shape newWorkerBinder/newServiceWorkerBinder
// build) must reach the SAME mutex and the SAME *jsCacheData as its root,
// not one of its own — Cache Storage is per-origin, shared between a page
// and every ServiceWorker it registers.
func TestCacheMuAndStoreDelegateToRootBinder(t *testing.T) {
	root := &binder{}
	child := &binder{rootBinder: root}

	if got, want := child.cacheMu(), root.cacheMu(); got != want {
		t.Fatalf("child.cacheMu() = %p, want root's own %p", got, want)
	}
	if got, want := child.cacheStore(), root.cacheStore(); got != want {
		t.Fatalf("child.cacheStore() = %p, want root's own %p", got, want)
	}
}

// TestCachesMatchUndefinedRequest proves the top-level caches.match's own
// !ok branch (cachestorage.go:140): an unresolvable request (undefined)
// resolves to undefined rather than throwing or matching anything.
func TestCachesMatchUndefinedRequest(t *testing.T) {
	_, logs, res := runJS(t, page(`
		caches.match(undefined).then(function(r) {
			console.log('result=' + (r === undefined ? 'undefined' : r));
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "result=undefined")
}

// TestCachesMatchNoneFound proves caches.match's own found == nil branch
// (cachestorage.go:155): a resolvable request that matches no entry in any
// open cache resolves to undefined, distinct from TestCacheStorageMatchSearchesAllCaches
// which only exercises the found case.
func TestCachesMatchNoneFound(t *testing.T) {
	_, logs, res := runJS(t, page(`
		caches.open('v1').then(function() {
			return caches.match('/nonexistent.txt');
		}).then(function(r) {
			console.log('result=' + (r === undefined ? 'undefined' : r));
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "result=undefined")
}

// TestCacheRequestURLFromRequestObject proves cacheRequestURL's object
// branch (cachestorage.go:213-214): a Request-shaped plain object (one
// with its own "url" property, the same shape net.go's Request constructor
// and sw.js's own FetchEvent.request expose) is accepted, keying on that
// property rather than stringifying the object itself.
func TestCacheRequestURLFromRequestObject(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var cache;
		caches.open('v1').then(function(c) {
			cache = c;
			return cache.put('/a.txt', new Response('hello'));
		}).then(function() {
			return cache.match({ url: '/a.txt' });
		}).then(function(r) {
			console.log('found=' + (r !== undefined));
			return cache.match({});
		}).then(function(r) {
			console.log('noURLProperty=' + (r === undefined));
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "found=true", "noURLProperty=true")
}

// TestCachePutInvalidRequestAndResponse proves Cache.put's own two input
// guards (cachestorage.go:228,232): an unresolvable request, and a response
// argument that isn't even an object, each reject with their own named
// TypeError rather than panicking or silently storing garbage.
func TestCachePutInvalidRequestAndResponse(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var cache;
		caches.open('v1').then(function(c) {
			cache = c;
			return cache.put(undefined, new Response('x'));
		}).catch(function(e) {
			console.log('invalidRequest=' + e.name + ':' + e.message);
			return cache.put('/a.txt', 'not-a-response');
		}).catch(function(e) {
			console.log('invalidResponse=' + e.name + ':' + e.message);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs,
		"invalidRequest=TypeError:Cache.put: invalid request",
		"invalidResponse=TypeError:Cache.put: invalid response",
	)
}

// TestCachePutUnreadableResponse proves Cache.put's "could not read
// response" rejection (cachestorage.go:236) and, with it, the two helpers
// that produce it (responseObjectToCacheEntry's own !ok at
// cachestorage.go:311, and responseObjectBytes' own !ok from
// goja.AssertFunction at cachestorage.go:338): a plain object with no
// arrayBuffer method at all is "an object" (passes Cache.put's own !ok
// response-type guard) but has nothing put() can read a body from.
func TestCachePutUnreadableResponse(t *testing.T) {
	_, logs, res := runJS(t, page(`
		caches.open('v1').then(function(c) {
			return c.put('/a.txt', {});
		}).catch(function(e) {
			console.log('rejected=' + e.name + ':' + e.message);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "rejected=TypeError:Cache.put: could not read response")
}

// TestCachePutArrayBufferThrows proves responseObjectBytes' own err != nil
// branch (cachestorage.go:342): a response whose arrayBuffer() method
// itself throws is read as an unreadable response, the same rejection as a
// missing method, not a propagated/uncaught exception.
func TestCachePutArrayBufferThrows(t *testing.T) {
	_, logs, res := runJS(t, page(`
		caches.open('v1').then(function(c) {
			return c.put('/a.txt', { arrayBuffer: function() { throw new Error('boom'); } });
		}).catch(function(e) {
			console.log('rejected=' + e.name + ':' + e.message);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "rejected=TypeError:Cache.put: could not read response")
}

// TestCachePutArrayBufferNotAPromise proves responseObjectBytes' own
// !ok || State() != Fulfilled branch (cachestorage.go:346): an
// arrayBuffer() that returns a plain, non-Promise value is read as an
// unreadable response rather than being coerced or panicking on the failed
// type assertion.
func TestCachePutArrayBufferNotAPromise(t *testing.T) {
	_, logs, res := runJS(t, page(`
		caches.open('v1').then(function(c) {
			return c.put('/a.txt', { arrayBuffer: function() { return 42; } });
		}).catch(function(e) {
			console.log('rejected=' + e.name + ':' + e.message);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "rejected=TypeError:Cache.put: could not read response")
}

// TestCachePutArrayBufferWrongFulfilledType proves responseObjectBytes' own
// final !ok branch (cachestorage.go:350): an arrayBuffer() promise that
// fulfills with something other than an ArrayBuffer (here, a string) is
// also read as an unreadable response.
func TestCachePutArrayBufferWrongFulfilledType(t *testing.T) {
	_, logs, res := runJS(t, page(`
		caches.open('v1').then(function(c) {
			return c.put('/a.txt', { arrayBuffer: function() { return Promise.resolve('nope'); } });
		}).catch(function(e) {
			console.log('rejected=' + e.name + ':' + e.message);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "rejected=TypeError:Cache.put: could not read response")
}

// TestCachePutQuotaExceeded proves Cache.put's own store.count >=
// maxCacheEntries guard (cachestorage.go:242): once the shared Cache
// Storage quota is reached, the next put() rejects with a named
// QuotaExceededError rather than growing the store unbounded.
func TestCachePutQuotaExceeded(t *testing.T) {
	script := "var cache;\n" +
		"caches.open('v1').then(function(c) {\n" +
		"  cache = c;\n" +
		"  var p = Promise.resolve();\n" +
		"  for (var i = 0; i < " + strconv.Itoa(maxCacheEntries) + "; i++) {\n" +
		"    (function(i) {\n" +
		"      p = p.then(function() { return cache.put('/f' + i + '.txt', new Response('x')); });\n" +
		"    })(i);\n" +
		"  }\n" +
		"  return p;\n" +
		"}).then(function() {\n" +
		"  return cache.put('/overflow.txt', new Response('x'));\n" +
		"}).catch(function(e) {\n" +
		"  console.log('rejected=' + e.name + ':' + e.message);\n" +
		"});\n"
	_, logs, res := runJS(t, page(script))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "rejected=QuotaExceededError:cache storage limit exceeded")
}

// TestCacheMatchAndDeleteUndefinedRequest proves Cache.match's own per-cache
// !ok branch (cachestorage.go:265) and Cache.delete's own !ok branch
// (cachestorage.go:280): both resolve (undefined / false) rather than throw
// when given an unresolvable request.
func TestCacheMatchAndDeleteUndefinedRequest(t *testing.T) {
	_, logs, res := runJS(t, page(`
		caches.open('v1').then(function(c) {
			return c.match(undefined).then(function(r) {
				console.log('matchResult=' + (r === undefined ? 'undefined' : r));
				return c.delete(undefined);
			});
		}).then(function(deleted) {
			console.log('deleteResult=' + deleted);
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "matchResult=undefined", "deleteResult=false")
}
