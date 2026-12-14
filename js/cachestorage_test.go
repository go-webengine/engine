// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import "testing"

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
