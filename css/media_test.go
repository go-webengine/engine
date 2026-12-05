// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import (
	"testing"

	"github.com/go-webengine/engine/dom"
)

// TestMediaMatchesOnTypes pins the media-type half of a query: print vs
// screen, "all", "only", "not", a comma list, and a type this engine never
// renders for — each against both media, at a width that keeps every width
// feature true so only the type decides.
func TestMediaMatchesOnTypes(t *testing.T) {
	screen := Media{Width: 1024}
	print := Media{Type: Print, Width: 1024}
	cases := []struct {
		cond           string
		screen, print_ bool
	}{
		{"", true, true},
		{"all", true, true},
		{"screen", true, false},
		{"print", false, true},
		{"PRINT", false, true},
		{"only screen", true, false},
		{"only print", false, true},
		{"not screen", false, true},
		{"not print", true, false},
		{"not all", false, false},
		{"screen, print", true, true},
		{"speech", false, false},
		{"tv, print", false, true},
		{"screen and (min-width: 600px)", true, false},
		{"print and (min-width: 600px)", false, true},
		{"(min-width: 600px)", true, true},
		{"not all and (min-width: 600px)", false, false},
		{"not all and (min-width: 2000px)", true, true},
		{"screen and (min-width: 2000px), print", false, true},
		// a comma inside a feature value is not a list separator
		{"(min-width: min(600px, 700px))", true, true},
	}
	for _, c := range cases {
		if got := mediaMatchesOn(c.cond, screen); got != c.screen {
			t.Errorf("mediaMatchesOn(%q, screen) = %v, want %v", c.cond, got, c.screen)
		}
		if got := mediaMatchesOn(c.cond, print); got != c.print_ {
			t.Errorf("mediaMatchesOn(%q, print) = %v, want %v", c.cond, got, c.print_)
		}
	}
	// Width features still bind under print.
	if mediaMatchesOn("print and (min-width: 2000px)", print) {
		t.Error("a min-width the print viewport does not reach must not match")
	}
	// Case-insensitive type field, with stray space.
	if !(Media{Type: " Print ", Width: 1}).isPrint() || (Media{Type: "screen"}).isPrint() || (Media{}).isPrint() {
		t.Error("isPrint: case/space-insensitive print, and everything else screen")
	}
}

// TestMediaAppliesToLinkMedia is the <link media> / @import face of the same
// evaluation.
func TestMediaAppliesToLinkMedia(t *testing.T) {
	print := Media{Type: Print, Width: 800}
	if !MediaAppliesTo("print", print) || MediaAppliesTo("print", Media{Width: 800}) {
		t.Error(`<link media="print"> applies under print only`)
	}
	if MediaAppliesTo("screen", print) || !MediaAppliesTo("screen", Media{Width: 800}) {
		t.Error(`<link media="screen"> applies under screen only`)
	}
	if !MediaAppliesTo("", print) || !MediaAppliesTo("all", print) {
		t.Error("an absent or all media applies everywhere")
	}
	// The pre-Media entry point is screen.
	if MediaApplies("print", 800) || !MediaApplies("screen", 800) {
		t.Error("MediaApplies evaluates for screen")
	}
}

// TestCascadeMediaPrint: CascadeMedia is the Media-typed cascade entry —
// "@media print" rules apply under Print and "@media screen" ones do not.
func TestCascadeMediaPrint(t *testing.T) {
	root, err := dom.Parse(`<html><head><style>` +
		`@media print { p { color: red } } @media screen { p { color: blue } }` +
		`</style></head><body><p>x</p></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	p := dom.Find(root, "p")
	if got := CascadeMedia(root, Media{Type: Print, Width: 1024}, nil)[p].Color; got != (Color{255, 0, 0, 255}) {
		t.Errorf("print colour = %+v, want red", got)
	}
	if got := CascadeMedia(root, Media{Width: 1024}, nil)[p].Color; got != (Color{0, 0, 255, 255}) {
		t.Errorf("screen colour = %+v, want blue", got)
	}
}

// TestMediaDesktopViewportContext pins the media-query answers a real desktop
// viewport gets — the environment the DSH frontend is rendered in.
//
// Every query below used to be TRUE, because mediaMatchesOn answered
// "anything I did not parse matches optimistically". The result was an engine
// that claimed to be landscape AND portrait at once, a foldable reporting two
// viewport segments, an installed standalone app and a browser tab, a
// hover-capable mouse and a touchscreen — all mutually exclusive
// environments, all simultaneously true. The DSH frontend's
// useFoldedLandscape() reads exactly
//
//	matchMedia('(orientation: landscape) and (horizontal-viewport-segments: 2)')
//
// to decide between a 280px sidebar and a half-viewport (590px at 1180px)
// one, so the optimistic default sized the whole layout wrong.
//
// Media Queries 4 §3: a query that uses a media feature the environment
// cannot answer is false, not true — that is what these cases assert, along
// with the fixed desktop answers this engine reports (hover/pointer/display
// mode/scripting/update/overflow/prefers-*) and the features that were
// already right (viewport dimensions, colour scheme, reduced motion,
// aspect ratio, media types).
func TestMediaDesktopViewportContext(t *testing.T) {
	desktop := Media{Width: 1180, Height: 840, Scale: 2}
	portrait := Media{Width: 840, Height: 1180, Scale: 2}
	cases := []struct {
		cond         string
		desktop, por bool
	}{
		// The thirteen queries a real DSH render probes.
		{"(orientation: landscape) and (horizontal-viewport-segments: 2)", false, false},
		{"(horizontal-viewport-segments: 2)", false, false},
		{"(spanning: single-fold-vertical)", false, false},
		{"(orientation: landscape)", true, false},
		{"(orientation: portrait)", false, true},
		{"(display-mode: standalone)", false, false},
		{"(pointer: fine)", true, true},
		{"(hover: hover)", true, true},
		{"(prefers-color-scheme: dark)", true, true},
		{"(min-width: 5000px)", false, false},
		{"(min-width: 100px)", true, true},
		{"(max-width: 10px)", false, false},
		{"print", false, false},
		// The rest of the desktop rendering context's fixed answers.
		{"screen", true, true},
		{"only screen", true, true},
		{"not print", true, true},
		{"(display-mode: browser)", true, true},
		{"(any-hover: hover)", true, true},
		{"(any-pointer: fine)", true, true},
		{"(hover: none)", false, false},
		{"(pointer: coarse)", false, false},
		{"(any-pointer: coarse)", false, false},
		{"(scripting: enabled)", true, true},
		{"(scripting: none)", false, false},
		{"(monochrome: 0)", true, true},
		{"(monochrome)", false, false},
		{"(color)", true, true},
		{"(min-color: 8)", true, true},
		{"(color-gamut: srgb)", true, true},
		{"(color-gamut: p3)", false, false},
		{"(update: fast)", true, true},
		{"(update: none)", false, false},
		{"(overflow-block: scroll)", true, true},
		{"(overflow-inline: scroll)", true, true},
		{"(prefers-reduced-data: no-preference)", true, true},
		{"(prefers-contrast: no-preference)", true, true},
		{"(prefers-contrast: more)", false, false},
		{"(prefers-color-scheme: light)", false, false},
		{"(prefers-reduced-motion: no-preference)", true, true},
		{"(prefers-reduced-motion: reduce)", false, false},
		{"(grid: 0)", true, true},
		{"(forced-colors: none)", true, true},
		{"(inverted-colors: none)", true, true},
		// Height and aspect ratio, which had no answer at all before: at
		// 1180x840 desktop and 840x1180 portrait, a 1000px height threshold
		// separates the two viewports.
		{"(min-height: 1000px)", false, true},
		{"(max-height: 1000px)", true, false},
		{"(min-height: 800px)", true, true},
		{"(height: 840px)", true, false},
		// 50vh resolves against the viewport height in both axes, so "at most
		// half the viewport" can never hold — and an unparsed vh would fall
		// back to "unconstrained" (true), which this rules out.
		{"(max-height: 50vh)", false, false},
		{"(aspect-ratio: 1180/840)", true, false},
		{"(min-aspect-ratio: 1/1)", true, false},
		{"(max-aspect-ratio: 1/1)", false, true},
		// Range (Media Queries 4) syntax in both orders.
		{"(width >= 1100px)", true, false},
		{"(1100px <= width)", true, false},
		{"(height < 900px)", true, false},
		// An unknown feature is false, and negation cannot rescue it: the
		// query is invalid, not merely unmatched.
		{"(frobnicate: yes)", false, false},
		{"(frobnicate)", false, false},
		{"not (frobnicate: yes)", false, false},
		{"(orientation: landscape) and (frobnicate: yes)", false, false},
		{"(frobnicate: yes) or (min-width: 100px)", false, false},
		// Boolean and comparison forms of a known feature.
		{"(width)", true, true},
		{"(orientation)", true, true},
		{"(width: 1180px)", true, false},
	}
	for _, c := range cases {
		if got := MediaAppliesTo(c.cond, desktop); got != c.desktop {
			t.Errorf("MediaAppliesTo(%q, 1180x840) = %v, want %v", c.cond, got, c.desktop)
		}
		if got := MediaAppliesTo(c.cond, portrait); got != c.por {
			t.Errorf("MediaAppliesTo(%q, 840x1180) = %v, want %v", c.cond, got, c.por)
		}
	}
}

// TestMediaUnknownHeightNotAnswerable: a Media with no viewport height (the
// width-only compatibility entry points) cannot answer height/orientation
// features, so they match nothing rather than being invented.
func TestMediaUnknownHeightNotAnswerable(t *testing.T) {
	widthOnly := Media{Width: 1180}
	for _, cond := range []string{
		"(orientation: landscape)",
		"(orientation: portrait)",
		"(min-height: 1px)",
		"(max-height: 5000px)",
		"(aspect-ratio: 16/9)",
	} {
		if MediaAppliesTo(cond, widthOnly) {
			t.Errorf("MediaAppliesTo(%q, width-only Media) = true, want false: an unknown viewport height is not answerable", cond)
		}
	}
	// Width still works, and a dimension-only feature that needs no height.
	if !MediaAppliesTo("(min-width: 100px)", widthOnly) {
		t.Error("width features must still work without a height")
	}
	if !MediaAppliesTo("(horizontal-viewport-segments: 1)", widthOnly) {
		t.Error("segment count needs no height: one unfolded viewport is one segment")
	}
}
