// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// coiSWServer serves a page with no COOP/COEP headers of its own, plus a
// ServiceWorker script implementing exactly the coi-serviceworker polyfill's
// own pattern: install -> skipWaiting, activate -> clients.claim, fetch ->
// respondWith(fetch(request).then(response injecting COOP/COEP)). Mirrors
// https://github.com/gzuidhof/coi-serviceworker's own documented shape,
// trimmed to what this test needs.
func coiSWServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page.html":
			w.Write([]byte("<html><body>hi</body></html>"))
		case "/sw.js":
			w.Write([]byte(`
				self.addEventListener('install', function(e) {
					self.skipWaiting();
				});
				self.addEventListener('activate', function(e) {
					self.clients.claim();
				});
				self.addEventListener('fetch', function(e) {
					if (e.request.cache === 'only-if-cached' && e.request.mode !== 'same-origin') {
						return;
					}
					e.respondWith(
						fetch(e.request).then(function(response) {
							if (response.headers.get('Cross-Origin-Embedder-Policy')) {
								return response;
							}
							var newHeaders = new Headers(response.headers);
							newHeaders.set('Cross-Origin-Embedder-Policy', 'require-corp');
							newHeaders.set('Cross-Origin-Opener-Policy', 'same-origin');
							return new Response('', {
								status: response.status,
								statusText: response.statusText,
								headers: newHeaders,
							});
						})
					);
				});
			`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// runSWPage runs script against a page served by srv at /page.html (no
// CrossOriginIsolated forced, unlike runJSCOI — the whole point is proving
// the real registration+fetch-interception path flips it, never
// Options.CrossOriginIsolated or Engine.ForceCrossOriginIsolated).
func runSWPage(t *testing.T, srv *httptest.Server, script string) (*dom.Node, []string, Result) {
	t.Helper()
	root, err := dom.Parse(page(script))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var logs []string
	res := Run(root, Options{
		PageURL:   srv.URL + "/page.html",
		UserAgent: "TestUA/1.0",
		Client:    http.DefaultClient,
		Timeout:   3 * time.Second,
		Log:       func(s string) { logs = append(logs, s) },
	})
	return root, logs, res
}

// TestServiceWorkerFetchInterceptionMakesCrossOriginIsolatedTrue is the
// required real end-to-end case: register() -> install/activate ->
// location.reload() -> the SW's own "fetch" listener intercepts the reload,
// injects COOP/COEP via a genuinely fetched-and-rebuilt Response, and that
// flips window.crossOriginIsolated to true through dispatchReloadFetchEvent
// (serviceworker.go) — never through Options.CrossOriginIsolated (left
// unset here) or Engine.ForceCrossOriginIsolated (not used by this package
// at all).
func TestServiceWorkerFetchInterceptionMakesCrossOriginIsolatedTrue(t *testing.T) {
	srv := coiSWServer(t)
	_, logs, res := runSWPage(t, srv, `
		console.log('before=' + window.crossOriginIsolated);
		navigator.serviceWorker.register('/sw.js').then(function(reg) {
			console.log('registered');
			location.reload();
			console.log('after=' + window.crossOriginIsolated);
		}, function(err) {
			console.log('register-failed: ' + err);
		});
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "before=false", "registered", "after=true")
}

// TestServiceWorkerNotRegisteredLeavesCrossOriginIsolatedFalse is the
// required unchanged-behaviour case: with no ServiceWorker registered at
// all, location.reload() stays exactly the no-op it always was, and
// crossOriginIsolated stays false — no crash, no change.
func TestServiceWorkerNotRegisteredLeavesCrossOriginIsolatedFalse(t *testing.T) {
	srv := coiSWServer(t)
	_, logs, res := runSWPage(t, srv, `
		console.log('before=' + window.crossOriginIsolated);
		location.reload();
		console.log('after=' + window.crossOriginIsolated);
		console.log('hasSAB=' + (typeof SharedArrayBuffer));
	`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "before=false", "after=false", "hasSAB=undefined")
}
