// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import "testing"

// --- CacheStorage.match: !ok guard for a missing/unreadable request URL
// (cachestorage.go:140) ---
//
// cache.put(”, response) is a real, legal call: cacheRequestURL returns
// ("", true) for an explicit JS string argument, even the empty string, so
// it plants a genuine entry keyed on url="". caches.match() called with NO
// argument instead gets goja.Undefined() for call.Argument(0), which
// cacheRequestURL reports as !ok — the guard must resolve to undefined
// without ever consulting reqURL (which would otherwise still be the
// zero-value "" and wrongly match the planted entry).
func TestCacheStorageMatchWithNoArgumentIgnoresEmptyURLEntry(t *testing.T) {
	_, logs, res := runJS(t, page(`
		caches.open('v1').then(function(c) {
			return c.put('', new Response('hello', { status: 200 }));
		}).then(function() {
			return caches.match();
		}).then(function(r) {
			console.log('matchResult=' + (r === undefined ? 'undefined' : 'defined'));
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "matchResult=undefined")
}

// --- Cache.match: !ok guard for a missing/unreadable request URL
// (cachestorage.go:265), same trick on a named Cache instance ---
func TestCacheMatchWithNoArgumentIgnoresEmptyURLEntry(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var cache;
		caches.open('v1').then(function(c) {
			cache = c;
			return cache.put('', new Response('hello', { status: 200 }));
		}).then(function() {
			return cache.match();
		}).then(function(r) {
			console.log('matchResult=' + (r === undefined ? 'undefined' : 'defined'));
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "matchResult=undefined")
}

// --- Cache.delete: !ok guard for a missing/unreadable request URL
// (cachestorage.go:280) ---
//
// delete() with no argument must leave the planted url="" entry intact and
// report false, never wrongly delete it (verified afterward via an explicit
// non-empty-ok string argument, ”, which should still find the entry).
func TestCacheDeleteWithNoArgumentLeavesEmptyURLEntryIntact(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var cache;
		caches.open('v1').then(function(c) {
			cache = c;
			return cache.put('', new Response('hello', { status: 200 }));
		}).then(function() {
			return cache.delete();
		}).then(function(deleted) {
			console.log('deleted=' + deleted);
			return cache.match('');
		}).then(function(r) {
			console.log('stillPresent=' + (r !== undefined));
		});
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "deleted=false", "stillPresent=true")
}
