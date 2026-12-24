// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"strings"
	"sync"
	"testing"

	"github.com/dop251/goja"
)

// A page chooses every number and every object these tests pass in. None of
// them may take the script down with a Go runtime panic, and none may make
// the engine allocate a buffer the page merely named the size of.

// TestCanvasCreateImageDataRefusesOversizedBitmap: the sizes are picked so
// that no case can allocate much even without the limit — 4*w*h is either
// past what makeslice accepts, wraps to 0, or is one row past the limit.
func TestCanvasCreateImageDataRefusesOversizedBitmap(t *testing.T) {
	for _, c := range []struct{ name, args string }{
		{"beyond makeslice", "Math.pow(2, 40), 1024"},
		{"byte count wraps to zero", "Math.pow(2, 32), Math.pow(2, 32)"},
		{"one row past the limit", "8192, 8193"},
		{"one column past the limit", "8193, 8192"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, logs, res := runJS(t, canvasPage(`
				var ctx = document.getElementById('c').getContext('2d');
				try {
					var img = ctx.createImageData(`+c.args+`);
					console.log('created ' + img.data.length);
				} catch (e) {
					console.log('threw=' + (e.name === 'RangeError'));
				}
			`))
			if res.ScriptsFailed != 0 {
				t.Fatalf("script failed: %+v logs=%v", res, logs)
			}
			mustHave(t, logs, "threw=true")
		})
	}
}

// TestCanvasTooLargeBoundary pins the limit itself, without allocating it.
func TestCanvasTooLargeBoundary(t *testing.T) {
	for _, c := range []struct {
		w, h int
		want bool
	}{
		{1, 1, false},
		{8192, 8192, false},
		{maxCanvasPixels, 1, false},
		{1, maxCanvasPixels, false},
		{maxCanvasPixels + 1, 1, true},
		{1, maxCanvasPixels + 1, true},
		{8192, 8193, true},
		{8193, 8192, true},
	} {
		if got := canvasTooLarge(c.w, c.h); got != c.want {
			t.Errorf("canvasTooLarge(%d, %d) = %v, want %v", c.w, c.h, got, c.want)
		}
	}
}

// TestCanvasOversizedElementDrawsNothing: width/height attributes past the
// limit leave the element without a bitmap, exactly like a 0-sized canvas,
// whichever call would have allocated it.
func TestCanvasOversizedElementDrawsNothing(t *testing.T) {
	for _, c := range []struct{ name, draw string }{
		{"fillRect", "ctx.fillRect(0, 0, 1, 1);"},
		{"fill", "ctx.rect(0, 0, 1, 1); ctx.fill();"},
		{"putImageData", "ctx.putImageData(ctx.createImageData(1, 1), 0, 0);"},
	} {
		for _, size := range []string{
			"c.width = Math.pow(2, 40); c.height = 1024;", // 2^40 converts to 0
			"c.width = Math.pow(2, 30); c.height = Math.pow(2, 30);",
			"c.setAttribute('width', '2147483647'); c.setAttribute('height', '2147483647');",
			"c.width = 8192; c.height = 8193;",
		} {
			t.Run(c.name+" "+size, func(t *testing.T) {
				root, logs, res := runJS(t, canvasPage(`
					var c = document.getElementById('c');
					`+size+`
					var ctx = c.getContext('2d');
					`+c.draw+`
					console.log('survived');
				`))
				if res.ScriptsFailed != 0 {
					t.Fatalf("script failed: %+v logs=%v", res, logs)
				}
				mustHave(t, logs, "survived")
				if n := byID(root, "c"); n.CanvasPixels != nil {
					t.Fatalf("allocated %d bytes, want none", len(n.CanvasPixels))
				}
			})
		}
	}
}

// TestCanvasPutImageDataForgedImageDataIsNoOp: putImageData accepts any
// object, so one whose data is shorter than its width and height claim — or
// that lacks one of the three properties — must copy nothing.
func TestCanvasPutImageDataForgedImageDataIsNoOp(t *testing.T) {
	for _, c := range []struct{ name, obj string }{
		{"data far too short", "{width: 1000, height: 1000, data: new Uint8ClampedArray(4)}"},
		{"data one byte short", "{width: 2, height: 2, data: new Uint8ClampedArray(15).fill(9)}"},
		{"claimed byte count wraps to zero", "{width: Math.pow(2, 32), height: Math.pow(2, 32), data: new Uint8ClampedArray(4).fill(9)}"},
		{"empty object", "{}"},
		{"no width", "{height: 2, data: new Uint8ClampedArray(16).fill(9)}"},
		{"no height", "{width: 2, data: new Uint8ClampedArray(16).fill(9)}"},
		{"no data", "{width: 2, height: 2}"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, logs, res := runJS(t, canvasPage(`
				var c = document.getElementById('c');
				c.width = 2; c.height = 2;
				c.getContext('2d').putImageData(`+c.obj+`, 0, 0);
				console.log('survived');
			`))
			if res.ScriptsFailed != 0 {
				t.Fatalf("script failed: %+v logs=%v", res, logs)
			}
			mustHave(t, logs, "survived")
			if n := byID(root, "c"); n.CanvasPixels != nil {
				t.Fatalf("CanvasPixels = %v, want no bitmap", n.CanvasPixels)
			}
		})
	}
}

// TestCanvasPutImageDataExactAndLongerDataStillCopies is the other side of
// the length check: data of exactly the claimed size, or more, is copied.
func TestCanvasPutImageDataExactAndLongerDataStillCopies(t *testing.T) {
	for _, length := range []string{"16", "17"} {
		root, logs, res := runJS(t, canvasPage(`
			var c = document.getElementById('c');
			c.width = 2; c.height = 2;
			c.getContext('2d').putImageData({width: 2, height: 2, data: new Uint8ClampedArray(`+length+`).fill(9)}, 0, 0);
		`))
		if res.ScriptsFailed != 0 {
			t.Fatalf("script failed: %+v logs=%v", res, logs)
		}
		if got := string(byID(root, "c").CanvasPixels); got != strings.Repeat("\x09", 16) {
			t.Errorf("data of %s bytes: CanvasPixels = %v, want sixteen 9s", length, []byte(got))
		}
	}
}

// TestCacheStorageMatchPrefersOldestCache: CacheStorage.match searches the
// caches in creation order. Repeated, because a Go map's own iteration order
// would pass a single run half the time.
func TestCacheStorageMatchPrefersOldestCache(t *testing.T) {
	_, logs, res := runJS(t, page(`
		(async function() {
			var wrong = 0;
			for (var i = 0; i < 64; i++) {
				var z = await caches.open('z'), a = await caches.open('a');
				await a.put('/x', new Response('from a'));
				await z.put('/x', new Response('from z'));
				if (await (await caches.match('/x')).text() !== 'from z') wrong++;
				if ((await caches.keys()).join() !== 'z,a') wrong++;
				await caches.delete('z');
				await caches.delete('a');
			}
			console.log('wrong=' + wrong);
		})();
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "wrong=0")
}

// TestCacheDeleteOnDeletedCacheDoesNotRecreateIt: a script can keep using a
// Cache object after caches.delete. Deleting an entry through it must not
// bring back an empty cache, which has() would report but keys() and
// caches.match() would never see, not even once reopened.
func TestCacheDeleteOnDeletedCacheDoesNotRecreateIt(t *testing.T) {
	_, logs, res := runJS(t, page(`
		(async function() {
			var c = await caches.open('v1');
			await caches.delete('v1');
			var removed = await c.delete('/x');
			console.log('removed=' + removed + ' has=' + await caches.has('v1'));
			await (await caches.open('v1')).put('/x', new Response('body'));
			var m = await caches.match('/x');
			console.log('keys=' + await caches.keys() + ' match=' + (m && await m.text()));
		})();
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "removed=false has=false")
	mustHave(t, logs, "keys=v1 match=body")
}

// TestCacheConcurrentMatchAndRewrite runs a page and a ServiceWorker, modeled
// as two binders with one root, against the same cache: a match must return
// one whole entry, never one that put or delete is rewriting under it. The
// torn read is what -race reports; the status/body pairing is checked too.
func TestCacheConcurrentMatchAndRewrite(t *testing.T) {
	const rounds = 2000
	root := &binder{vm: goja.New()}
	worker := &binder{vm: goja.New(), rootBinder: root}

	method := func(b *binder, o *goja.Object, name string) func(...goja.Value) goja.Value {
		fn, ok := goja.AssertFunction(o.Get(name))
		if !ok {
			t.Fatalf("%s is not a function", name)
		}
		return func(args ...goja.Value) goja.Value {
			v, err := fn(o, args...)
			if err != nil {
				t.Errorf("%s: %v", name, err)
				return goja.Undefined()
			}
			return v.Export().(*goja.Promise).Result()
		}
	}
	wc, rc := worker.newCache("v1"), root.newCache("v1")
	put, del, match := method(worker, wc, "put"), method(worker, wc, "delete"), method(root, rc, "match")
	responses := []goja.Value{
		worker.newResponse(&httpResult{status: 201, raw: []byte("201")}),
		worker.newResponse(&httpResult{status: 202, raw: []byte("202, longer")}),
	}
	key, other := worker.vm.ToValue("/x"), worker.vm.ToValue("/first")
	rkey := root.vm.ToValue("/x")
	put(key, responses[0])

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			put(other, responses[i%2])
			put(key, responses[i%2])
			del(other)
		}
	}()
	for i := 0; i < rounds; i++ {
		o, ok := match(rkey).(*goja.Object)
		if !ok {
			continue // between a delete and the next put
		}
		text := method(root, o, "text")().String()
		if status := o.Get("status").String(); !strings.HasPrefix(text, status) {
			t.Errorf("match returned status %s with body %q", status, text)
			break
		}
	}
	wg.Wait()
}
