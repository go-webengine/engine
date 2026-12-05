// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// TestMatchMediaAgreesWithCSS is the CSS/JS consistency gate: every query
// below is asked twice — once through window.matchMedia() in the script
// sandbox, once through the css package entry point the stylesheet cascade
// itself uses — and the two answers must be identical.
//
// They diverged in the worst possible way before: the CSS side answered TRUE
// for any media feature it did not parse ("optimistic"), while the JS side had
// its own hardcoded table for prefers-* only and delegated the rest to the
// CSS cascade. So a page could get @media blocks for a touchscreen and then
// have matchMedia() report a fine pointer, and — the case that mattered —
// dsh-client-ui-layout's `useFoldedLandscape()`
// (`matchMedia('(orientation: landscape) and (horizontal-viewport-segments: 2)')`)
// took the half-viewport sidebar branch: 590px instead of the 280px
// clampWidth(280,264,420) branch, in a 1180px viewport.
//
// Media Queries 4 §3 is what both sides now implement: a query using a media
// feature the environment cannot answer is false, not true.
func TestMatchMediaAgreesWithCSS(t *testing.T) {
	const vw, vh = 1180, 840
	queries := []string{
		// The thirteen a real DSH render probes.
		"(orientation: landscape) and (horizontal-viewport-segments: 2)",
		"(horizontal-viewport-segments: 2)",
		"(spanning: single-fold-vertical)",
		"(orientation: landscape)",
		"(orientation: portrait)",
		"(display-mode: standalone)",
		"(pointer: fine)",
		"(hover: hover)",
		"(prefers-color-scheme: dark)",
		"(min-width: 5000px)",
		"(min-width: 100px)",
		"(max-width: 10px)",
		"print",
		// The other fixed answers and both directions of each keyword pair.
		"screen",
		"(display-mode: browser)",
		"(pointer: coarse)",
		"(any-pointer: fine)",
		"(any-pointer: coarse)",
		"(hover: none)",
		"(any-hover: hover)",
		"(scripting: enabled)",
		"(scripting: none)",
		"(monochrome: 0)",
		"(color)",
		"(color-gamut: srgb)",
		"(color-gamut: p3)",
		"(update: fast)",
		"(update: none)",
		"(overflow-block: scroll)",
		"(overflow-inline: scroll)",
		"(prefers-reduced-data: no-preference)",
		"(prefers-contrast: no-preference)",
		"(prefers-color-scheme: light)",
		"(prefers-reduced-motion: reduce)",
		"(prefers-reduced-motion: no-preference)",
		"(min-height: 800px)",
		"(min-height: 1000px)",
		"(aspect-ratio: 1180/840)",
		"(min-resolution: 1dppx)",
		// Unknown features: false on both sides.
		"(frobnicate: yes)",
		"not (frobnicate: yes)",
	}
	var b strings.Builder
	for i, q := range queries {
		fmt.Fprintf(&b, "console.log('q%d=' + (matchMedia(%q).matches ? 'true' : 'false'));\n", i, q)
	}
	root, err := dom.Parse(page(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	Run(root, Options{
		PageURL:        testURL,
		UserAgent:      "TestUA/1.0",
		Client:         http.DefaultClient,
		Timeout:        3 * time.Second,
		ViewportWidth:  vw,
		ViewportHeight: vh,
		Log:            func(s string) { logs = append(logs, s) },
	})

	m := css.Media{Width: vw, Height: vh}
	for i, q := range queries {
		want := css.MediaAppliesTo(q, m)
		if !has(logs, fmt.Sprintf("q%d=%v", i, want)) {
			t.Errorf("query %q: matchMedia and css disagree (css says %v)", q, want)
		}
	}

	// Spot-check the answers themselves, so this test still means something if
	// both sides ever regress together.
	if !containsAll(logs,
		"q3=true",  // (orientation: landscape)
		"q4=false", // (orientation: portrait)
		"q1=false", // (horizontal-viewport-segments: 2)
		"q0=false", // folded-landscape compound query: the sidebar-sizing bug
		"q5=false", // (display-mode: standalone)
		"q6=true",  // (pointer: fine)
	) {
		t.Errorf("matchMedia at %dx%d answered:\n%s\nwant landscape/portrait/foldable/standalone/pointer per css", vw, vh, strings.Join(logs, "\n"))
	}
}

// containsAll reports whether logs contains every one of subs.
func containsAll(logs []string, subs ...string) bool {
	for _, s := range subs {
		if !has(logs, s) {
			return false
		}
	}
	return true
}
