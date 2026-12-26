// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package engine

import (
	"context"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestRenderPageThatReloadsThroughServiceWorker: a page that only starts from
// its load listener, once a ServiceWorker's reload has isolated it, is
// rendered started and not on its loading screen.
func TestRenderPageThatReloadsThroughServiceWorker(t *testing.T) {
	const sw = `
		self.addEventListener('activate', function() { self.clients.claim(); });
		self.addEventListener('fetch', function(e) {
			e.respondWith(Promise.resolve(new Response('', {headers: {
				'Cross-Origin-Opener-Policy': 'same-origin',
				'Cross-Origin-Embedder-Policy': 'require-corp',
			}})));
		});`
	const html = `<!DOCTYPE html><html><body style="margin:0;background:#ff0000"><script>
		window.addEventListener('load', function() {
			if (crossOriginIsolated) {
				document.body.style.background = '#00ff00';
				return;
			}
			navigator.serviceWorker.addEventListener('controllerchange', function() { location.reload(); });
			navigator.serviceWorker.register('/sw.js');
		});
	</script></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sw.js" {
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte(sw))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(html))
	}))
	defer srv.Close()

	img, _, err := New().Render(context.Background(), srv.URL+"/", image.Rect(0, 0, 20, 20))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := color.RGBAModel.Convert(img.At(10, 10)), (color.RGBA{0, 255, 0, 255}); got != want {
		t.Fatalf("the page is %v, want %v: it was not started", got, want)
	}
}
