// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package layout

import "testing"

// The cases of CSS 2.1 §10.8: "The baseline of an 'inline-block' is the
// baseline of its last line box in the normal flow, unless it has either no
// in-flow line boxes or if its 'overflow' property has a computed value other
// than 'visible', in which case the baseline is the bottom margin edge."
//
// The engine used the bottom edge in every case, which raised an
// inline-block's text above its line's by its descent and half its leading
// (§10.8.1). Found by go-slides' line numbers: drawn as inline-blocks in a
// code block at line-height 1.45, they sat 4.7 px above the code at 1280x720.
func TestInlineBlockBaseline(t *testing.T) {
	// The inline-block's text, laid out in its own box, sits on the line's
	// baseline: its distance from the box's top is the item's Ascent.
	textBaseline := func(t *testing.T, src string) (ascent, inner, h float64) {
		t.Helper()
		items := firstLineItems(layoutHTML(t, src, 400))
		var ib *InlineItem
		for _, it := range items {
			if it.NestedBox != nil {
				ib = it
			}
		}
		if ib == nil {
			t.Fatalf("no inline-block among %v", texts(items))
		}
		y, ok := lastLineBaseline(ib.NestedBox)
		if !ok {
			return ib.Ascent, -1, ib.NestedBox.H
		}
		return ib.Ascent, y - ib.NestedBox.Y, ib.NestedBox.H
	}

	t.Run("last line box", func(t *testing.T) {
		// line-height 2: a leading as large as the font, so the bottom edge
		// is far below the baseline.
		a, inner, h := textBaseline(t, `<html><body style="margin:0;font-size:10px;line-height:2">x <span style="display:inline-block">y</span> z</body></html>`)
		assertF(t, "Ascent", a, inner)
		if a >= h {
			t.Errorf("Ascent %v is the bottom edge %v: the baseline is the text's", a, h)
		}
	})
	t.Run("last of several lines", func(t *testing.T) {
		a, inner, h := textBaseline(t, `<html><body style="margin:0;font-size:10px;line-height:2">x <span style="display:inline-block;width:30px">aa bb cc</span> z</body></html>`)
		assertF(t, "Ascent", a, inner)
		if inner < h/2 {
			t.Errorf("baseline %v of %v: not the LAST line's", inner, h)
		}
	})
	t.Run("in a block child", func(t *testing.T) {
		a, inner, _ := textBaseline(t, `<html><body style="margin:0;font-size:10px;line-height:2">x <span style="display:inline-block"><div>one</div><div>two</div></span></body></html>`)
		assertF(t, "Ascent", a, inner)
	})
	t.Run("a float after it is not in the flow", func(t *testing.T) {
		a, inner, h := textBaseline(t, `<html><body style="margin:0;font-size:10px;line-height:2">x <span style="display:inline-block"><div>one</div><div style="float:left;width:20px;height:50px">f</div></span></body></html>`)
		assertF(t, "Ascent", a, inner)
		if inner > 20 {
			t.Errorf("baseline %v of %v: the float's line, not the first div's", inner, h)
		}
	})
	t.Run("no line box", func(t *testing.T) {
		a, _, h := textBaseline(t, `<html><body style="margin:0;font-size:10px;line-height:2">x <span style="display:inline-block;width:20px;height:20px"></span></body></html>`)
		assertF(t, "Ascent (bottom edge)", a, h)
	})
	t.Run("overflow hidden", func(t *testing.T) {
		a, _, h := textBaseline(t, `<html><body style="margin:0;font-size:10px;line-height:2">x <span style="display:inline-block;overflow:hidden">y</span></body></html>`)
		assertF(t, "Ascent (bottom edge)", a, h)
	})
}

// TestFirstLineBaselineSkipsEmptyEarlierChild covers firstLineBaseline's own
// recursive-into-Children branch (the forward mirror of lastLineBaseline,
// added for CSS 2.1 §17.5.3's table-cell baseline, layout/table.go): an
// EARLIER in-flow child with no baseline of its own (no line box, no
// children) must be skipped, not mistaken for "found" — it needs to keep
// looking rather than stop and report a wrong (zero-value) baseline.
func TestFirstLineBaselineSkipsEmptyEarlierChild(t *testing.T) {
	box := layoutHTML(t, `<html><body style="margin:0;font-size:10px;line-height:2">`+
		`<table><tr><td id="c"><div></div><div>text</div></td></tr></table>`+
		`</body></html>`, 400)
	td := findBoxByID(box, "c")
	if td == nil {
		t.Fatal("no td#c")
	}
	if len(td.Children) < 2 {
		t.Fatalf("td#c has %d children, want 2 (two divs)", len(td.Children))
	}
	first, second := td.Children[0], td.Children[1]
	if _, ok := firstLineBaseline(first); ok {
		t.Fatal("empty first <div> unexpectedly has a baseline — test setup is wrong")
	}
	want, ok := firstLineBaseline(second)
	if !ok {
		t.Fatal("second <div> (with text) has no baseline — test setup is wrong")
	}
	got, ok := firstLineBaseline(td)
	if !ok {
		t.Fatal("firstLineBaseline(td) returned ok=false")
	}
	if got != want {
		t.Errorf("firstLineBaseline(td) = %v, want %v (the second, non-empty div's own baseline — the first, empty div must be skipped, not mistaken for \"found\")", got, want)
	}
}

// TestFirstLineBaselineSkipsFloatedAndPositionedEarlierChild covers
// firstLineBaseline's OTHER skip condition in the same recursive-into-
// Children loop as the test above: an earlier in-flow-POSITION child that is
// itself taken out of normal flow for painting purposes (a float) must not be
// treated as the "first in-flow line box" candidate either, even though —
// unlike the empty-div case above — it may have in-flow line boxes of its
// OWN. A later, genuinely in-flow sibling must be found instead.
//
// The same guard also names position:absolute/fixed, but this harness's
// containing-block resolution hoists an abs/fixed child out of td.Children
// entirely regardless of td's own position (static or positioned alike) —
// there is nothing left here to skip past either way — so only the float
// case is exercised live; the condition itself is a single short-circuited
// statement and float alone already covers it.
//
// The floated child gets its own margin-top so its baseline sits at a
// DIFFERENT height than the second div's: without that offset, both boxes
// start at the same y with the same font, so their first-line baselines
// coincide and a test comparing them cannot tell whether the skip guard ran
// at all — it would pass even with the guard deleted (caught by adversarial
// review of this PR, 2026-12-04). The offset makes the two values diverge,
// so the assertion only holds when the float is actually skipped.
func TestFirstLineBaselineSkipsFloatedAndPositionedEarlierChild(t *testing.T) {
	cases := []struct {
		name string
		decl string
	}{
		{"float", "float:left;margin-top:30px"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			box := layoutHTML(t, `<html><body style="margin:0;font-size:10px;line-height:2">`+
				`<table><tr><td id="c">`+
				`<div style="`+c.decl+`">skip</div>`+
				`<div>text</div>`+
				`</td></tr></table>`+
				`</body></html>`, 400)
			td := findBoxByID(box, "c")
			if td == nil {
				t.Fatal("no td#c")
			}
			if len(td.Children) < 2 {
				t.Fatalf("td#c has %d children, want 2 (two divs)", len(td.Children))
			}
			skipped, ok := firstLineBaseline(td.Children[0])
			if !ok {
				t.Fatal("first (skip) <div> has no baseline — test setup is wrong")
			}
			want, ok := firstLineBaseline(td.Children[1])
			if !ok {
				t.Fatal("second <div> (with text) has no baseline — test setup is wrong")
			}
			if skipped == want {
				t.Fatalf("first and second <div> baselines coincide (%v) — test setup cannot discriminate a skipped guard, give the %s child a different offset", want, c.name)
			}
			got, ok := firstLineBaseline(td)
			if !ok {
				t.Fatal("firstLineBaseline(td) returned ok=false")
			}
			if got != want {
				t.Errorf("firstLineBaseline(td) = %v, want %v (the second div's own baseline — the first, %s, child must be skipped)", got, want, c.name)
			}
		})
	}
}
