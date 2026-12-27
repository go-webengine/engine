// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package layout

import "testing"

// TestInlineBoxHeightIsItsFontContentArea: the box of an inline element spans
// the content area of its own font, around the baseline of the line. Neither
// line-height nor what the element contains changes it (CSS 2.1 §10.6.1).
//
// sizeMeasurer gives a font of size S an ascent of 0.8 S and a height of S, so
// a 20px span spans 16px above the baseline and 4px below it.
func TestInlineBoxHeightIsItsFontContentArea(t *testing.T) {
	cases := []struct {
		name, div, inline string
	}{
		{"normal line-height", "", `<span style="background:blue">AB</span>`},
		{"loose line-height", "line-height:3", `<span style="background:blue">AB</span>`},
		{"tight line-height", "line-height:0.5", `<span style="background:blue">AB</span>`},
		{"zero line-height", "line-height:0", `<span style="background:blue">AB</span>`},
		{"line-height of the span itself", "", `<span style="background:blue;line-height:60px">AB</span>`},
		{"preformatted", "line-height:3;white-space:pre", `<span style="background:blue">AB</span>`},
		{"larger text inside", "", `<span style="background:blue">A<b style="font-size:40px">B</b></span>`},
		{"only smaller text inside", "", `<span style="background:blue"><b style="font-size:10px">B</b></span>`},
		{"larger text beside", "", `<span style="background:blue">A</span><b style="font-size:40px">B</b>`},
		{"image inside", "", `<span style="background:blue">A<canvas width="50" height="70"></canvas></span>`},
		{"inline-block inside", "", `<span style="background:blue">A<i style="display:inline-block;line-height:70px">B</i></span>`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := `<html><body style="margin:0"><div style="font-size:20px;` + c.div + `">` + c.inline + `</div></body></html>`
			line := firstLine(findBox(layoutHTMLWith(t, sizeMeasurer{}, src, 500), "div"))
			if line == nil || len(line.Inlines) != 1 {
				t.Fatalf("line = %+v, want one inline box", line)
			}
			it := line.Items[0]
			baseline := it.Y + it.Ascent
			fr := line.Inlines[0]
			assertF(t, "top above the baseline", baseline-fr.Y, 16)
			assertF(t, "height", fr.H, 20)
		})
	}
}

// TestInlineBoxEdgesStartAtTheContentArea: vertical padding and border start at
// the content area, not at the line's edges, and each nested element uses its
// own font.
func TestInlineBoxEdgesStartAtTheContentArea(t *testing.T) {
	src := `<html><body style="margin:0"><div style="font-size:20px;line-height:50px">` +
		`<span style="padding:3px 0 5px;border:2px solid red">A` +
		`<b style="font-size:10px;padding:1px 0;background:lime">B</b></span></div></body></html>`
	line := firstLine(findBox(layoutHTMLWith(t, sizeMeasurer{}, src, 500), "div"))
	if line == nil || len(line.Inlines) != 2 {
		t.Fatalf("line = %+v, want two inline boxes", line)
	}
	baseline := line.Items[0].Y + line.Items[0].Ascent
	outer, inner := line.Inlines[0], line.Inlines[1]
	assertF(t, "outer top above the baseline", baseline-outer.Y, 16+3+2)
	assertF(t, "outer height", outer.H, 20+3+5+2*2)
	assertF(t, "inner top above the baseline", baseline-inner.Y, 8+1)
	assertF(t, "inner height", inner.H, 10+2)
	// The line holds both 50px line boxes on one baseline: 15+16 above it for
	// the larger font, 20+2 below it for the smaller one.
	assertF(t, "line height", line.H, 31+22)
}
