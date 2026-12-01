// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package layout

import "testing"

// TestNegativeMarginLeftShiftsBlockBox is the horizontal counterpart to
// TestNegativeMarginContentHeightClamped (cover4_test.go), which already
// covers a negative margin-TOP pulling content upward. CSS Box 3 §4
// explicitly allows negative margins (unlike padding — see
// css.TestPaddingNegativeValueRejected in the css package); this proves a
// negative margin-left on a block box is carried all the way through to its
// own X, not dropped or clamped to 0 along the way (checked live:
// go-webengine/engine#454-triage — a downstream report, pinned to the much
// older v0.17.0, claimed negative margins were "ignored outright"; this
// confirms the mechanism already works correctly at HEAD and guards it
// against a regression).
func TestNegativeMarginLeftShiftsBlockBox(t *testing.T) {
	src := `<html><body style="margin:0;padding:0">` +
		`<div style="margin:0;padding:0" id="p">` +
		`<div style="width:50px;height:10px" id="a">a</div>` +
		`<div style="width:24px;height:10px;margin-left:-20px" id="b">b</div>` +
		`</div></body></html>`
	root := layoutHTML(t, src, 300)
	b := findBoxByID(root, "b")
	if b == nil {
		t.Fatal("b not found")
	}
	// b's containing block (p) starts at X=0; margin-left:-20px must carry
	// straight through to b's own X, not be clamped to 0.
	assertF(t, "b.X", b.X, -20)
	assertF(t, "b.W", b.W, 24)
}

// TestNegativeMarginLeftPullsPseudoBeforeIntoGap mirrors the real-world
// repro this round was triaged from (audition-meso-ipparis/theme/audition.css
// lines 78-84): a flex row of pills with a `gap`, where each pill after the
// first carries a `::before` arrow — `display:block; width:24px; height:0;
// margin-left:-52px` — meant to be pulled left out of its own pill and into
// the gap before it. The maintainer's own comment there says this negative
// margin was ignored outright on their pinned engine v0.17.0, forcing a
// `position:relative; left:-52px` workaround instead. At HEAD, the pseudo's
// own resolved margin-left (-52) is applied by resolveWidths' `boxLeft := cx
// + ml` (layout.go) exactly as a positive margin would be — this fixture
// confirms the pseudo-element path specifically, not just a plain block.
func TestNegativeMarginLeftPullsPseudoBeforeIntoGap(t *testing.T) {
	src := `<html><head><style>` +
		`ol { display:flex; gap:44px; list-style:none; padding:0; margin:0; }` +
		`li { position:relative; margin:0; padding:5px 16px; }` +
		`li + li::before { content:"X"; display:block; width:24px; height:0; margin-left:-52px; }` +
		`</style></head><body style="margin:0;padding:0">` +
		`<ol><li id="l1">a</li><li id="l2">b</li></ol>` +
		`</body></html>`
	root := layoutHTML(t, src, 300)
	l2 := findBoxByID(root, "l2")
	if l2 == nil || len(l2.Children) == 0 {
		t.Fatalf("l2 = %v, want a box with at least one child (the ::before)", l2)
	}
	before := l2.Children[0]
	// l2's own content starts at l2.X + its left padding (16px); margin-left
	// of -52px must pull the pseudo-element's box that far left of it,
	// landing it in the gap before l2 rather than staying at l2's own edge.
	wantX := l2.X + 16 - 52
	assertF(t, "before.X", before.X, wantX)
	if before.X >= l2.X {
		t.Errorf("before.X = %v, want < l2.X (%v): the negative margin must pull it left of its own box, not leave it in place", before.X, l2.X)
	}
}
