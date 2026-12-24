// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-webengine/engine"
)

func applyLimits(t *testing.T, args ...string) (*engine.Engine, error) {
	t.Helper()
	var l limits
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	l.register(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	e := engine.New()
	return e, l.apply(e)
}

func TestLimitsReachTheEngine(t *testing.T) {
	e, err := applyLimits(t, "-js-timeout", "25s", "-live", "-max-response-mib", "64",
		"-max-heap-mib", "4096", "-max-wasm-module-mib", "48", "-max-wasm-memory-mib", "512")
	if err != nil {
		t.Fatal(err)
	}
	if e.JSTimeout != 25*time.Second || !e.EnableWorkerStreaming {
		t.Errorf("JSTimeout = %v, EnableWorkerStreaming = %v", e.JSTimeout, e.EnableWorkerStreaming)
	}
	for _, c := range []struct {
		name      string
		got, want int64
	}{
		{"MaxResponseBytes", e.MaxResponseBytes, 64 << 20},
		{"MaxJSHeapBytes", e.MaxJSHeapBytes, 4096 << 20},
		{"MaxWasmModuleBytes", e.MaxWasmModuleBytes, 48 << 20},
		{"MaxWasmMemoryBytes", e.MaxWasmMemoryBytes, 512 << 20},
	} {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestLimitsLeftOutKeepTheDefaults(t *testing.T) {
	e, err := applyLimits(t)
	if err != nil {
		t.Fatal(err)
	}
	d := engine.New()
	if e.JSTimeout != d.JSTimeout || e.EnableWorkerStreaming != d.EnableWorkerStreaming ||
		e.MaxResponseBytes != d.MaxResponseBytes || e.MaxJSHeapBytes != d.MaxJSHeapBytes ||
		e.MaxWasmModuleBytes != d.MaxWasmModuleBytes || e.MaxWasmMemoryBytes != d.MaxWasmMemoryBytes {
		t.Error("a limit changed although no flag was given")
	}
}

func TestLimitsBounds(t *testing.T) {
	if _, err := applyLimits(t, "-js-timeout", "-1s"); err == nil {
		t.Error("a negative -js-timeout was accepted")
	}
	for _, name := range []string{"-max-response-mib", "-max-heap-mib", "-max-wasm-module-mib", "-max-wasm-memory-mib"} {
		for _, v := range []string{"-1", "1048577", "9223372036854775807"} {
			if _, err := applyLimits(t, name, v); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s %s: err = %v, want a refusal naming the flag", name, v, err)
			}
		}
		if _, err := applyLimits(t, name, "1048576"); err != nil {
			t.Errorf("%s 1048576: %v", name, err)
		}
	}
}

func TestRunRefusesABadLimit(t *testing.T) {
	out := filepath.Join(t.TempDir(), "o.png")
	if code := run([]string{"-file", offlineFixture(t), "-out", out, "-max-heap-mib", "-1"}, os.Stderr); code != 2 {
		t.Errorf("code = %d, want 2", code)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("an image was written: %v", err)
	}
}

// TestRunRaisesTheResponseLimit renders a page that asks for 9 MiB, over the
// default limit of 8, and reports back how many bytes it received.
func TestRunRaisesTheResponseLimit(t *testing.T) {
	const size = 9 << 20
	got := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<body><p>x</p><script>
			fetch('/big').then(function(r) { return r.arrayBuffer(); })
				.then(function(b) { return fetch('/got?' + b.byteLength); },
				      function() { return fetch('/got?refused'); });
		</script></body>`))
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, size)) })
	mux.HandleFunc("/got", func(w http.ResponseWriter, r *http.Request) { got <- r.URL.RawQuery })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "refused"},
		{[]string{"-max-response-mib", "10"}, "9437184"},
	} {
		args := append([]string{"-url", srv.URL, "-out", filepath.Join(t.TempDir(), "o.png"), "-js-timeout", "30s"}, c.args...)
		if code := run(args, os.Stderr); code != 0 {
			t.Fatalf("%v: code = %d, want 0", c.args, code)
		}
		select {
		case v := <-got:
			if v != c.want {
				t.Errorf("%v: the page reported %q, want %q", c.args, v, c.want)
			}
		default:
			t.Errorf("%v: the page reported nothing", c.args)
		}
	}
}
