// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// TestResizeObserverDeliversChangedSizes pins the behaviour the official DSH
// frontend depends on (task-211): a `new ResizeObserver(cb)` must actually
// invoke cb when an observed element's laid-out size changes.
//
// Before this, ResizeObserver was an inert stub whose observe() was a no-op, so
// a page that re-publishes a layout-derived CSS custom property from a resize
// callback (ConversationWidthControls.publishWidths) kept the value computed on
// the FIRST layout pass forever. Measured live: collapsing the sidebar grew the
// conversation column 900 -> 1180, but the published
// `--dsh-conversation-column-width` stayed 900, collapsing the composer-hero
// width chain onto its clamps() floor (card 712px vs official 787.19px), and
// only the sidebar-collapsed state showed it — the states that stayed at 900
// were right by coincidence.
func TestResizeObserverDeliversChangedSizes(t *testing.T) {
	root, err := dom.Parse(`<html><body><div id="d"></div><script>
		var d = document.getElementById('d');
		var widths = [];
		var ro = new ResizeObserver(function (entries) {
			for (var i = 0; i < entries.length; i++) {
				widths.push(Math.round(entries[i].contentRect.width));
			}
		});
		ro.observe(d);
		globalThis.__widths = widths;
	</script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	d := dom.Find(root, "div")
	if d == nil {
		t.Fatal("no #d node")
	}
	m := &fakeMetrics{rect: map[*dom.Node][4]float64{d: {0, 0, 900, 40}}}

	var logs []string
	sess := Begin(root, Options{PageURL: "https://demo.test/", Timeout: 3 * time.Second,
		Log: func(l string) { logs = append(logs, l) }})
	// First layout pass: the initial observation is delivered, so a page can
	// publish its first measurement through the observer.
	sess.SetMetrics(m)
	sess.RunInitial()
	sess.RunPending()
	if got, _ := sess.Eval(`JSON.stringify(globalThis.__widths)`); got == nil || got.(string) != "[900]" {
		t.Fatalf("after first layout widths = %v; want [900]", got)
	}

	// The element resizes (sidebar collapsed): the callback must fire again.
	m.rect[d] = [4]float64{0, 0, 1180, 40}
	sess.SetMetrics(m)
	sess.RunPending()
	if got, _ := sess.Eval(`JSON.stringify(globalThis.__widths)`); got == nil || got.(string) != "[900,1180]" {
		t.Fatalf("after resize widths = %v; want [900,1180]", got)
	}

	// No size change: no further delivery (spec's own gather filter).
	sess.SetMetrics(m)
	sess.RunPending()
	if got, _ := sess.Eval(`JSON.stringify(globalThis.__widths)`); got == nil || got.(string) != "[900,1180]" {
		t.Fatalf("after a no-op layout widths = %v; want unchanged [900,1180]", got)
	}
	sess.Close()
}

// TestResizeObserverDisconnectStopsDelivery proves disconnect() unregisters the
// observer, so a detached component stops receiving callbacks.
func TestResizeObserverDisconnectStopsDelivery(t *testing.T) {
	root, err := dom.Parse(`<html><body><div id="d"></div><script>
		var d = document.getElementById('d');
		var n = 0;
		var ro = new ResizeObserver(function () { n++; });
		ro.observe(d);
		globalThis.__n = function () { return n; };
		globalThis.__stop = function () { ro.disconnect(); };
	</script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	d := dom.Find(root, "div")
	m := &fakeMetrics{rect: map[*dom.Node][4]float64{d: {0, 0, 100, 40}}}
	var logs []string
	sess := Begin(root, Options{PageURL: "https://demo.test/", Timeout: 3 * time.Second,
		Log: func(l string) { logs = append(logs, l) }})
	sess.SetMetrics(m)
	sess.RunInitial()
	sess.RunPending()
	before, _ := sess.Eval(`globalThis.__n()`)
	if before == nil || before.(int64) != 1 {
		t.Fatalf("callbacks before disconnect = %v; want 1", before)
	}
	_, _ = sess.Eval(`globalThis.__stop()`)
	m.rect[d] = [4]float64{0, 0, 500, 40}
	sess.SetMetrics(m)
	sess.RunPending()
	after, _ := sess.Eval(`globalThis.__n()`)
	if after == nil || after.(int64) != 1 {
		t.Fatalf("callbacks after disconnect = %v; want still 1", after)
	}
	sess.Close()
}
