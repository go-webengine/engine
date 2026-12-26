// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package paint

import (
	"bytes"
	"image"
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
	"github.com/go-webengine/engine/layout"
)

// TestAnonymousBoxPaintsNothingOfItsParent compares a block that mixes text
// with a paragraph, whose text gets an anonymous box, with the same block where
// the author wrapped that text in a plain <div>. CSS 2.1 §9.2.1.1 gives both
// wrappers the same style, so the two pages are the same picture. Anything the
// parent does as a box would be done twice to "Loose" if the anonymous box
// carried the parent's own style.
func TestAnonymousBoxPaintsNothingOfItsParent(t *testing.T) {
	const w, h = 160, 120
	page := func(style, loose string) *layout.Box {
		root, err := dom.Parse(`<html><body style="margin:0;font-size:20px"><div style="margin:10px 20px;width:100px;` +
			style + `">` + loose + `<p style="margin:0">Para</p></div></body></html>`)
		if err != nil {
			t.Fatal(err)
		}
		box, _ := layout.LayoutDocument(root, css.Cascade(root), w, NewFonts(), nil)
		return box
	}
	for _, style := range []string{
		"color:#060",
		"background:rgba(200,0,0,.4)",
		"background-image:linear-gradient(#f00,#00f)",
		"box-shadow:0 0 0 4px rgba(0,0,200,.5)",
		"box-shadow:inset 0 0 0 4px rgba(0,0,200,.5)",
		"opacity:.5",
		"filter:invert(1);background:#fc0",
		"backdrop-filter:invert(1)",
		"clip-path:polygon(0 0,100% 0,0 100%)",
		"transform:translate(8px,6px)",
		"transform:translate(10%,10%)",
		"transform:rotate(10deg)",
		"transform:scale(.8)",
	} {
		t.Run(style, func(t *testing.T) {
			mixed, wrapped := page(style, "Loose"), page(style, "<div>Loose</div>")

			got, want := white(w, h), white(w, h)
			PaintFull(got, mixed, NewFonts(), nil, nil)
			PaintFull(want, wrapped, NewFonts(), nil, nil)
			if bytes.Equal(want.Pix, white(w, h).Pix) {
				t.Fatal("the reference page is blank")
			}
			if !bytes.Equal(got.Pix, want.Pix) {
				t.Error("raster: the anonymous box changed the picture")
			}

			vgot, vwant := newRefCanvas(w, h), newRefCanvas(w, h)
			PaintVector(vgot, mixed, NewFonts(), nil, nil, image.Rect(0, 0, w, h))
			PaintVector(vwant, wrapped, NewFonts(), nil, nil, image.Rect(0, 0, w, h))
			if !bytes.Equal(vgot.img.Pix, vwant.img.Pix) {
				t.Error("vector: the anonymous box changed the picture")
			}
		})
	}
}
