package js

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
	"github.com/go-webengine/engine/dom"
)

// A compile failure logs the specific "compile %s: %v" message distinct from
// a runtime panic's own "panic in %s: %v" — asserting only ScriptsFailed's
// count (as TestScriptErrorContained already does) cannot tell the two log
// paths apart.
func TestCompileFailureIsLogged(t *testing.T) {
	_, logs, res := runJS(t, page(`this is not valid js @@@`))
	if res.ScriptsFailed != 1 {
		t.Fatalf("expected the invalid script to fail, got %+v", res)
	}
	mustHave(t, logs, "compile ")
}

// mustNotPanic runs fn and converts any panic into an ordinary t.Fatal.
// Go's testing package does not recover a panic raised directly inside a
// test function — it crashes the whole test binary instead of reporting a
// normal --- FAIL, which is indistinguishable from a hang or a build break
// to anything (mutsweep included) watching only the process's exit status.
// Wrapping the exercised call lets a real defect (or a mutsweep mutant that
// deletes the guard under test) surface as a clean, isolated failure.
func mustNotPanic(t *testing.T, label string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s panicked: %v", label, r)
		}
	}()
	fn()
}

// A lone setInterval repeat whose next firing is not yet due must leave
// drainTimers without running it or dropping it from the queue. Removing the
// "every remaining job is a not-yet-due interval repeat" guard falls through
// to b.jobs[best] with best == -1, an index-out-of-range panic.
func TestDrainTimersReturnsWhenOnlyNotYetDueRepeatsRemain(t *testing.T) {
	b := &binder{deadman: time.Now().Add(time.Hour), opt: Options{Ctx: context.Background()}}
	b.jobs = []timerJob{{
		id:      1,
		repeat:  true,
		readyAt: time.Now().Add(time.Hour),
	}}
	res := &Result{}
	mustNotPanic(t, "drainTimers", func() { b.drainTimers(res) })
	if res.TimersRun != 0 {
		t.Fatalf("TimersRun = %d, want 0: a not-yet-due repeat should not run", res.TimersRun)
	}
	if len(b.jobs) != 1 {
		t.Fatalf("len(b.jobs) = %d, want 1: the not-yet-due job should remain queued", len(b.jobs))
	}
}

// addEventListener accepts any non-nil handler value (events.go), including
// a plain object with no callable handleEvent — b.handlerFunc then returns
// nil for it at dispatch time (events.go dispatch loop calls callSafely with
// no nil-check of its own). callSafely must treat that as a silent no-op,
// not a logged panic.
func TestCallSafelyNilCallableIsANoOp(t *testing.T) {
	var logs []string
	b := &binder{vm: goja.New(), opt: Options{Log: func(s string) { logs = append(logs, s) }}}
	b.callSafely(nil, goja.Undefined())
	if len(logs) != 0 {
		t.Fatalf("callSafely(nil, ...) logged %v, want no log at all", logs)
	}
}

// logMu must delegate to the root binder exactly like cacheMu/cacheStore
// already do (see TestCacheMuAndStoreDelegateToRootBinder in
// cachestorage_test.go) — a separate guard, not exercised by that test.
func TestLogMuDelegatesToRootBinder(t *testing.T) {
	root := &binder{}
	child := &binder{rootBinder: root}
	if got, want := child.logMu(), root.logMu(); got != want {
		t.Fatalf("child.logMu() = %p, want root's own %p", got, want)
	}
}

// MarkJSEnabled is the exported seam that reaches setClientJS with no
// recover above it (unlike the Session-init closure's own call site). A root
// with no <html> element at all (a bare fragment) must be a no-op, not a nil
// dereference inside classAdd/classRemove.
func TestSetClientJSWithNoHTMLElementIsANoOp(t *testing.T) {
	root := &dom.Node{Type: dom.Element, Tag: "div"}
	mustNotPanic(t, "MarkJSEnabled", func() { MarkJSEnabled(root) })
}

// emitLog's own "b.opt.Log == nil" guard (js.go) had no coverage at all:
// removing it calls a nil func value directly — a panic, not a bad log
// message — the first time anything in the package logs with no Log option
// configured (the common case for a binder built without one).
func TestEmitLogWithNoLogOptionIsANoOp(t *testing.T) {
	b := &binder{}
	mustNotPanic(t, "emitLog", func() { b.emitLog("x") })
}

// resolveURL has no scheme restriction of its own: a non-http(s) reference
// resolves fine (ok=true) but fetchScript's own "&& strings.HasPrefix(abs,
// "http")" check must still reject it, distinct from the ok=false path
// TestFetchScriptBadURL already covers.
func TestFetchScriptNonHTTPSchemeFails(t *testing.T) {
	b := &binder{opt: Options{PageURL: testURL, Client: http.DefaultClient, Ctx: context.Background()}}
	if _, ok := b.fetchScript("ftp://evil.example/x.js"); ok {
		t.Fatal("a resolved non-http(s) URL should fail, not be fetched")
	}
}

// The test above uses http.DefaultClient, whose real Transport already
// refuses an "ftp" scheme itself ("unsupported protocol scheme") — so
// deleting fetchScript's own "&& strings.HasPrefix(abs, \"http\")" guard
// still ends up at the SAME err != nil -> ("", false) a few lines down,
// just reached through the Transport's refusal instead of the guard's.
// That hides the guard behind the Transport. A Client whose Transport does
// NOT itself police schemes — exactly what TestFetchRoutesThroughClient
// (net_test.go) says an SSRF-filtering proxy transport legitimately is —
// exposes the real divergence: with the guard in place this never reaches
// the transport at all; with it deleted, the mock serves content for a
// scheme the guard exists specifically to keep unfetched.
func TestFetchScriptNonHTTPSchemeNeverReachesTheTransport(t *testing.T) {
	var called bool
	client := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		called = true
		return &http.Response{
			StatusCode: 200,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader("should never be reached")),
			Request:    r,
		}, nil
	})}
	b := &binder{opt: Options{PageURL: testURL, Client: client, Ctx: context.Background()}}
	if _, ok := b.fetchScript("ftp://evil.example/x.js"); ok {
		t.Fatal("a resolved non-http(s) URL should fail, not be fetched")
	}
	if called {
		t.Fatal("fetchScript must reject a non-http(s) scheme before ever calling the Client, not rely on the Transport to refuse it")
	}
}

// net/url does not round-trip every URL it accepts: a raw non-ASCII byte in an
// IPv6 zone parses, String() writes it back percent-encoded, and the parser
// then refuses that escape. So resolveURL can return an "http" URL that
// http.NewRequestWithContext rejects, and a page chooses its own <script src>.
// Without fetchScript's check on that error the request is nil and the next
// line dereferences it.
func TestFetchScriptUnrequestableURLFails(t *testing.T) {
	for _, src := range []string{"http://[fe80::1%25é]/x.js", "http://[::%25\xff]"} {
		abs, ok := resolveURL(testURL, src)
		if !ok || !strings.HasPrefix(abs, "http") {
			t.Fatalf("resolveURL(%q) = %q, %v: the input no longer reaches the request", src, abs, ok)
		}
		if _, err := http.NewRequest(http.MethodGet, abs, nil); err == nil {
			t.Fatalf("http.NewRequest accepts %q: the input no longer exercises the check", abs)
		}
		b := &binder{opt: Options{PageURL: testURL, Client: http.DefaultClient, Ctx: context.Background()}}
		mustNotPanic(t, "fetchScript", func() {
			if _, ok := b.fetchScript(src); ok {
				t.Fatalf("fetchScript(%q) succeeded, want a failure", src)
			}
		})
	}
}

// A response whose body read fails mid-stream (after a 200 status already
// succeeded) must fail fetchScript, distinct from TestDoRequestRejectsResponseOverTheLimit's
// own size-limit rejection in net_test.go — io.ReadAll's error path, not its
// over-limit-but-successful-read path.
func TestFetchScriptBodyReadErrorFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("ResponseWriter does not support hijacking")
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		bw := bufio.NewWriter(conn)
		bw.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nshort")
		bw.Flush()
	}))
	defer srv.Close()

	b := &binder{opt: Options{PageURL: srv.URL + "/", Client: srv.Client(), Ctx: context.Background()}}
	if _, ok := b.fetchScript(srv.URL + "/body"); ok {
		t.Fatal("a body that closes early (short of its declared Content-Length) should fail, not return a silently truncated script")
	}
}
