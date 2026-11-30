// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package layout

import "testing"

// TestTableCellVerticalAlignBaselineRealWorldRepro covers engine#464's own
// real-world shape (relayed from go-slides, a downstream consumer): two
// cells in a row with different font-size/line-height, both
// `vertical-align: baseline`. Before this fix, `baseline` behaved exactly
// like `top` (PR #248's own disclosed gap), so the two cells' first lines
// sat flush with their own box tops and did NOT share a baseline — with
// fakeMeasurer's constant ascent=8/line-height=20 font metrics, an explicit
// CSS line-height still changes the USED ascent via half-leading
// (lineMetricsFor: asc+(lh-fh)/2), so 22px/line-height:1.2 (lh=26.4) and
// 20px/line-height:1.3 (lh=26) give 11.2 and 11 — different enough that an
// unfixed row would place these two cells' baselines 0.2px apart.
func TestTableCellVerticalAlignBaselineRealWorldRepro(t *testing.T) {
	box := layoutHTML(t, `<html><body style="margin:0"><table><tr>`+
		`<td id="a" style="font-size:22px;font-weight:700;line-height:1.2;vertical-align:baseline">tall</td>`+
		`<td id="b" style="font-size:20px;line-height:1.3;vertical-align:baseline">x</td>`+
		`</tr></table></body></html>`, 500)
	a := findBoxByID(box, "a")
	b := findBoxByID(box, "b")
	if a == nil || b == nil {
		t.Fatal("missing td#a or td#b")
	}
	baseA, okA := firstLineBaseline(a)
	baseB, okB := firstLineBaseline(b)
	if !okA || !okB {
		t.Fatalf("firstLineBaseline: okA=%v okB=%v, want both true", okA, okB)
	}
	if baseA != baseB {
		t.Errorf("td#a baseline = %v, td#b baseline = %v, want equal (row-wide baseline alignment, CSS 2.1 §17.5.3)", baseA, baseB)
	}
}

// TestTableCellVerticalAlignBaselineRowMax covers a row of 3+ baseline cells
// with varying metrics: the row's shared baseline must be the MAXIMUM of the
// cells' own (unshifted) baseline offsets, and every cell's content shifts
// to match it — not just the two-cell case.
//
// All three cells share fakeMeasurer's own ascent=8/line-height=20 font
// metrics but differ in CSS line-height, which shifts the USED ascent via
// half-leading (lineMetricsFor): line-height:2 (20px font) keeps lh=40?? —
// worked out precisely below, in absolute offsets from each cell's own box
// top (content ascent + the UA-default 1px td padding, css/ua.go):
//
//	#a: font-size:10px;line-height:2 → lh=20 (==fh, no half-leading) → ascent=8  → offset = 1+8  = 9
//	#b: font-size:10px;line-height:4 → lh=40           → ascent=8+(40-20)/2=18  → offset = 1+18 = 19 (the row's MAX)
//	#c: font-size:10px;line-height:1 → lh=10           → ascent=8+(10-20)/2=3   → offset = 1+3  = 4
//
// So the row's shared baseline is #b's own (unshifted, since it's already
// the tallest) offset of 19 from the row's top; #a needs +10, #c needs +15.
func TestTableCellVerticalAlignBaselineRowMax(t *testing.T) {
	box := layoutHTML(t, `<html><body style="margin:0"><table><tr>`+
		`<td id="a" style="font-size:10px;line-height:2;vertical-align:baseline">a</td>`+
		`<td id="b" style="font-size:10px;line-height:4;vertical-align:baseline">b</td>`+
		`<td id="c" style="font-size:10px;line-height:1;vertical-align:baseline">c</td>`+
		`</tr></table></body></html>`, 500)
	a := findBoxByID(box, "a")
	b := findBoxByID(box, "b")
	c := findBoxByID(box, "c")
	if a == nil || b == nil || c == nil {
		t.Fatal("missing td#a, td#b or td#c")
	}
	baseA, okA := firstLineBaseline(a)
	baseB, okB := firstLineBaseline(b)
	baseC, okC := firstLineBaseline(c)
	if !okA || !okB || !okC {
		t.Fatalf("firstLineBaseline: okA=%v okB=%v okC=%v, want all true", okA, okB, okC)
	}
	if baseA != baseB || baseB != baseC {
		t.Errorf("baselines = %v, %v, %v, want all equal (row-wide baseline)", baseA, baseB, baseC)
	}
	// #b has the tallest own offset (19) so it should be entirely unshifted:
	// its baseline sits exactly at its own box top (border box, see
	// cellBaselineOffset's doc comment) + 19.
	if want := b.Y + 19; baseB != want {
		t.Errorf("td#b (the row's tallest baseline cell, should be unshifted) baseline = %v, want %v", baseB, want)
	}
	// And the other two must have been pulled down to match it exactly.
	if want := b.Y + 19; baseA != want || baseC != want {
		t.Errorf("td#a/td#c baselines = %v, %v, want both %v (pulled down to the row max set by td#b)", baseA, baseC, want)
	}
}

// TestTableCellVerticalAlignBaselineEmptyCellFallsBack covers CSS 2.1
// §17.5.3's fallback: "If there is no such line box ..., the baseline is the
// bottom of content edge of the cell box." An empty `<td>` (no in-flow line
// box at all) mixed with a baseline-aligned sibling that DOES have content
// must not crash the row's baseline computation, and the sibling with real
// content — being the row's effective max (an empty cell's own fallback
// offset is just its top padding, 1px, far short of a real line's ~9px) —
// must stay unshifted, exactly as if the empty cell were not there.
func TestTableCellVerticalAlignBaselineEmptyCellFallsBack(t *testing.T) {
	box := layoutHTML(t, `<html><body style="margin:0"><table><tr>`+
		`<td id="empty" style="vertical-align:baseline"></td>`+
		`<td id="text" style="vertical-align:baseline">x</td>`+
		`</tr></table></body></html>`, 500)
	empty := findBoxByID(box, "empty")
	text := findBoxByID(box, "text")
	if empty == nil || text == nil {
		t.Fatal("missing td#empty or td#text")
	}
	if len(text.Lines) == 0 || len(text.Lines[0].Items) == 0 {
		t.Fatal("td#text has no line items")
	}
	// td#text is the row's own max (a real line's ascent beats an empty
	// cell's content-bottom-edge fallback), so it must be unshifted: flush
	// with its own box top plus the UA-default 1px cell padding and
	// fakeMeasurer's ascent of 8 (line-height:normal, no half-leading).
	if want := text.Y + 1 + 8; text.Lines[0].Items[0].Y+text.Lines[0].Items[0].Ascent != want {
		t.Errorf("td#text baseline = %v, want %v (unshifted — the row's own max)",
			text.Lines[0].Items[0].Y+text.Lines[0].Items[0].Ascent, want)
	}
	// The empty cell must not have panicked or poisoned the row's baseline
	// with some bogus huge offset — its own (intrinsic, translation-
	// invariant) fallback offset is the content box's bottom edge, which for
	// a childless cell is just its own top padding.
	if got, want := cellBaselineOffset(empty), 1.0; got != want {
		t.Errorf("empty td's own baseline offset = %v, want %v (content-box bottom edge fallback, CSS 2.1 §17.5.3)", got, want)
	}
}

// TestCellBaselineOffsetFallbackIsContentBoxBottom unit-tests
// cellBaselineOffset's own fallback directly (CSS 2.1 §17.5.3: "the baseline
// is the bottom of content edge of the cell box"), isolated from any real
// HTML/CSS layout: a box with no Lines and no Children at all.
func TestCellBaselineOffsetFallbackIsContentBoxBottom(t *testing.T) {
	cbox := &Box{Y: 10, ContentY: 13, ContentH: 7} // content bottom edge = 13+7 = 20
	if got, want := cellBaselineOffset(cbox), 10.0; got != want {
		t.Errorf("cellBaselineOffset = %v, want %v (ContentY+ContentH-Y = 13+7-10)", got, want)
	}
}

// TestTableCellVerticalAlignTopMiddleBottomUnaffectedByBaseline is a
// regression check (not a baseline cell anywhere in the row): the pre-
// existing top/middle/bottom behaviour this round's own two-pass row-height
// computation must leave completely alone when a row has no baseline-aligned
// cells at all (rowBaseline/cellIsBaseline all stay at their zero values, so
// the new code path in tableRows' positioning loop never triggers).
func TestTableCellVerticalAlignTopMiddleBottomUnaffectedByBaseline(t *testing.T) {
	box := layoutHTML(t, `<html><body style="margin:0"><table><tr>`+
		`<td style="height:100px">tall</td>`+
		`<td id="mid" style="vertical-align:middle">x</td>`+
		`<td id="bot" style="vertical-align:bottom">y</td>`+
		`<td id="top" style="vertical-align:top">z</td>`+
		`</tr></table></body></html>`, 500)
	mid := findBoxByID(box, "mid")
	bot := findBoxByID(box, "bot")
	top := findBoxByID(box, "top")
	if mid == nil || bot == nil || top == nil {
		t.Fatal("missing td#mid, td#bot or td#top")
	}
	if len(mid.Lines) == 0 || len(bot.Lines) == 0 || len(top.Lines) == 0 {
		t.Fatal("a td has no lines")
	}
	slack := mid.H - 22 // see table_valign_test.go's own TestTableCellVerticalAlignMiddle comment
	if want := mid.Y + 1 + slack/2; mid.Lines[0].Y != want {
		t.Errorf("td#mid line Y = %v, want %v (middle, unaffected by the baseline codepath)", mid.Lines[0].Y, want)
	}
	if want := bot.Y + 1 + slack; bot.Lines[0].Y != want {
		t.Errorf("td#bot line Y = %v, want %v (bottom, unaffected by the baseline codepath)", bot.Lines[0].Y, want)
	}
	if want := top.Y + 1; top.Lines[0].Y != want {
		t.Errorf("td#top line Y = %v, want %v (top, unaffected by the baseline codepath)", top.Lines[0].Y, want)
	}
}
