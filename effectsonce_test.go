// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package engine

import (
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
	"github.com/go-webengine/engine/layout"
	"github.com/go-webengine/engine/paint"
)

// TestBlockReplacedEffectsApplyOnce checks that a replaced element or form
// control with a box of its own is filtered, moved and decorated once: by the
// box, and not a second time by the content that fills it.
func TestBlockReplacedEffectsApplyOnce(t *testing.T) {
	const svg = `<svg width="20" height="20" style="display:block;%"><rect width="20" height="20" fill="rgb(200,200,200)"/></svg>`
	style := func(s string) string {
		return svg[:len(`<svg width="20" height="20" style="display:block;`)] + s + svg[len(`<svg width="20" height="20" style="display:block;%`):]
	}
	const half = `rgba(255,0,0,.5)`
	type pixel struct {
		x, y    int
		r, g, b uint8
		what    string
	}
	for _, c := range []struct {
		name, html string
		want       []pixel
	}{
		{"filter on a block image", style("filter:invert(1)"), []pixel{{10, 10, 55, 55, 55, "inverted once"}}},
		{"filter on a flex item image", `<div style="display:flex">` + style("filter:invert(1)") + `</div>`,
			[]pixel{{10, 10, 55, 55, 55, "inverted once"}}},
		{"relative offset of a block image", style("position:relative;left:30px;top:5px"), []pixel{
			{35, 15, 200, 200, 200, "moved once"}, {65, 15, 255, 255, 255, "right of the image"}, {35, 28, 255, 255, 255, "below the image"}}},
		{"background of a block button", `<button style="display:block;width:40px;height:20px;padding:0;border:0;background:` + half + `"></button>`,
			[]pixel{{10, 10, 255, 128, 128, "one layer of red"}}},
		{"border of a block button", `<button style="display:block;width:40px;height:20px;padding:10px;border:4px solid ` + half + `;background:none"></button>`,
			[]pixel{{2, 20, 255, 128, 128, "the border"}, {15, 24, 255, 255, 255, "edge of the content box"}}},
		{"block checkbox without appearance", `<input type="checkbox" style="appearance:none;display:block;margin:0;width:20px;height:20px;border:0;background:` + half + `">`,
			[]pixel{{10, 10, 255, 128, 128, "one layer of red"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			img := renderString(t, `<body style="margin:0;background:#fff">`+c.html+`<p>text long enough for the page not to look empty</p></body>`, 200, 100)
			for _, p := range c.want {
				got := img.RGBAAt(p.x, p.y)
				near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 2 }
				if !near(got.R, p.r) || !near(got.G, p.g) || !near(got.B, p.b) {
					t.Errorf("%s: pixel (%d,%d) = %v, want %d %d %d", p.what, p.x, p.y, got, p.r, p.g, p.b)
				}
			}
		})
	}
}

// TestReskinKeepsBlockContentPlain checks that new styles reach the content of
// a block-level control or image without bringing the box's decoration along.
func TestReskinKeepsBlockContentPlain(t *testing.T) {
	root, err := dom.Parse(`<style>button,svg{display:block;color:rgb(1,2,3)}
		.dark button,.dark svg{color:rgb(200,201,202);background:rgb(9,9,9);filter:invert(1)}</style>
		<body><button>go</button><svg width="20" height="20"></svg></body>`)
	if err != nil {
		t.Fatal(err)
	}
	size := map[*dom.Node][2]float64{dom.Find(root, "svg"): {20, 20}}
	box, _ := layout.LayoutDocument(root, css.CascadeVW(root, 400, nil), 400, paint.NewFonts(), size)

	dom.Find(root, "body").Attr = map[string]string{"class": "dark"}
	reskin(box, css.CascadeVW(root, 400, nil))

	want := css.Color{R: 200, G: 201, B: 202, A: 255}
	items := 0
	var walk func(b *layout.Box)
	walk = func(b *layout.Box) {
		for _, line := range b.Lines {
			for _, it := range line.Items {
				if it.FormControl == nil && it.Image == nil {
					continue
				}
				items++
				if len(b.Style.Filters) != 1 || b.Style.Background.A != 255 {
					t.Errorf("%s box: filters %v, background %v", b.Node.Tag, b.Style.Filters, b.Style.Background)
				}
				if it.Style.Color != want {
					t.Errorf("%s content colour = %v, want %v", b.Node.Tag, it.Style.Color, want)
				}
				if len(it.Style.Filters) != 0 || it.Style.Background.A != 0 {
					t.Errorf("%s content: filters %v, background %v; want none", b.Node.Tag, it.Style.Filters, it.Style.Background)
				}
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(box)
	if items != 2 {
		t.Fatalf("%d replaced items, want 2", items)
	}
}
