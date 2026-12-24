// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package layout

import (
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// findImageItem returns the item that draws the first element with this tag,
// inline or in a block box of its own.
func findImageItem(b *Box, tag string) *InlineItem {
	if b == nil {
		return nil
	}
	for _, line := range b.Lines {
		for _, it := range line.Items {
			if it.Image != nil && it.Image.Tag == tag {
				return it
			}
			if got := findImageItem(it.NestedBox, tag); got != nil {
				return got
			}
		}
	}
	for _, c := range b.Children {
		if got := findImageItem(c, tag); got != nil {
			return got
		}
	}
	return nil
}

// TestCanvasUsedSize is the size a <canvas> is drawn at, from its attributes
// (its natural size, parsed as non-negative integers) and its CSS sizes. Each
// case holds for an inline canvas and for a block-level one.
func TestCanvasUsedSize(t *testing.T) {
	for _, c := range []struct {
		name, attrs, css string
		w, h             float64
	}{
		{"attributes", `width="100" height="50"`, "", 100, 50},
		{"no attribute", ``, "", 300, 150},
		{"width only", `width="100"`, "", 100, 150},
		{"trailing garbage", `width="50%" height="4.9"`, "", 50, 4},
		{"a unit", `width="40px" height="30px"`, "", 40, 30},
		{"invalid", `width="wide" height="-3"`, "", 300, 150},
		{"zero width", `width="0" height="50"`, "", 0, 50},
		{"zero height", `width="50" height="0"`, "", 50, 0},
		{"CSS width keeps the ratio", `width="100" height="50"`, "width:200px", 200, 100},
		{"CSS height keeps the ratio", `width="100" height="50"`, "height:100px", 200, 100},
		{"both CSS sizes", `width="100" height="50"`, "width:30px;height:70px", 30, 70},
		{"max-width keeps the ratio", `width="100" height="50"`, "max-width:50px", 50, 25},
		{"no ratio, both CSS sizes", `width="0" height="50"`, "width:100px;height:80px", 100, 80},
		{"no ratio, CSS width", `width="0" height="50"`, "width:100px", 100, 50},
		{"no ratio, CSS height", `width="0" height="50"`, "height:80px", 0, 80},
		{"percentage width", `width="100" height="50"`, "width:50%", 200, 100},
		{"CSS width of zero", `width="100" height="50"`, "width:0", 0, 0},
		{"CSS height of zero", `width="100" height="50"`, "height:0", 0, 0},
		{"CSS width and a height of zero", `width="100" height="50"`, "width:30px;height:0", 30, 0},
		{"max-width of zero", `width="100" height="50"`, "max-width:0", 0, 0},
	} {
		for _, display := range []string{"inline", "block"} {
			t.Run(c.name+"/"+display, func(t *testing.T) {
				box := layoutHTML(t, `<html><body style="margin:0"><div style="width:400px"><canvas `+c.attrs+
					` style="display:`+display+`;`+c.css+`">fallback</canvas></div></body></html>`, 1024)
				it := findImageItem(box, "canvas")
				if it == nil {
					t.Fatal("the canvas is not laid out as a replaced element")
				}
				assertF(t, "width", it.Width, c.w)
				assertF(t, "height", it.LineHeight, c.h)
			})
		}
	}
}

// TestCanvasFallbackIsNeverLaidOut: a canvas's children are fallback content,
// also when it has no area.
func TestCanvasFallbackIsNeverLaidOut(t *testing.T) {
	for _, display := range []string{"inline", "block", "flex", "inline-block"} {
		box := layoutHTML(t, `<html><body><canvas width="0" height="0" style="display:`+display+`"><p>fallback</p></canvas></body></html>`, 1024)
		if findBox(box, "p") != nil {
			t.Errorf("display:%s: the fallback content of a canvas has a box", display)
		}
		if it := findImageItem(box, "canvas"); it == nil {
			t.Errorf("display:%s: the canvas has no item", display)
		}
	}
}

// TestBlockReplacedWidth is CSS 2.1 §10.3.4: the auto width of a block-level
// replaced element is its own, not its container's, and the margins are then
// those of a box with a definite width. X is that of the content.
func TestBlockReplacedWidth(t *testing.T) {
	for _, c := range []struct {
		name, css  string
		x, w, h    float64
		boxX, boxW float64
	}{
		{"auto", "", 0, 100, 50, 0, 100},
		{"auto margins centre", "margin:0 auto", 150, 100, 50, 150, 100},
		{"left auto margin", "margin-left:auto", 300, 100, 50, 300, 100},
		{"padding", "padding:0 10px", 10, 100, 50, 0, 120},
		{"padding, border-box", "padding:0 10px;box-sizing:border-box", 10, 100, 50, 0, 120},
		{"explicit border-box", "padding:0 10px;box-sizing:border-box;width:100px", 10, 80, 40, 0, 100},
		{"min-width", "min-width:200px", 0, 200, 100, 0, 200},
		{"max-width", "max-width:50px", 0, 50, 25, 0, 50},
		{"percentage", "width:50%", 0, 200, 100, 0, 200},
		{"percentage max-width", "width:300px;max-width:50%", 0, 200, 100, 0, 200},
		{"zero width", "width:0", 0, 0, 0, 0, 0},
	} {
		for _, tag := range []string{"img", "canvas"} {
			t.Run(c.name+"/"+tag, func(t *testing.T) {
				box := layoutHTML(t, `<html><body style="margin:0"><div style="width:400px"><`+tag+
					` width="100" height="50" style="display:block;width:auto;height:auto;`+c.css+`"></div></body></html>`, 1024)
				b := findBox(box, tag)
				if b == nil {
					t.Fatal("no box")
				}
				it := findImageItem(box, tag)
				if it == nil {
					t.Fatal("no item")
				}
				assertF(t, "content x", it.X, c.x)
				assertF(t, "content width", it.Width, c.w)
				assertF(t, "content height", it.LineHeight, c.h)
				assertF(t, "box x", b.X, c.boxX)
				assertF(t, "box width", b.W, c.boxW)
			})
		}
	}
}

// TestCenteredBlockCanvas: <center> centres a block-level canvas, as it does
// any box narrower than itself.
func TestCenteredBlockCanvas(t *testing.T) {
	box := layoutHTML(t, `<html><body style="margin:0;width:400px"><center><canvas width="100" height="50" style="display:block"></canvas></center></body></html>`, 1024)
	it := findImageItem(box, "canvas")
	if it == nil {
		t.Fatal("no item")
	}
	assertF(t, "x", it.X, 150)
	assertF(t, "width", it.Width, 100)
}

// TestCanvasInShrinkToFitContexts: what a canvas contributes to a container
// sized by its contents is its used width, not its natural one.
func TestCanvasInShrinkToFitContexts(t *testing.T) {
	const canvas = `<canvas width="100" height="50" style="display:block;width:200px;padding:0 10px"></canvas>`
	for _, c := range []struct{ name, html, tag string }{
		{"float", `<section style="float:left">` + canvas + `</section>`, "section"},
		{"flex item", `<div style="display:flex"><section>` + canvas + `</section></div>`, "section"},
		{"min-content", `<section style="width:min-content">` + canvas + `</section>`, "section"},
	} {
		t.Run(c.name, func(t *testing.T) {
			box := layoutHTML(t, `<html><body style="margin:0">`+c.html+`</body></html>`, 1024)
			b := findBox(box, c.tag)
			if b == nil {
				t.Fatal("no box")
			}
			assertF(t, "container width", b.W, 220)
		})
	}
}

// TestFloatedReplacedPadding: the padding of a float is around its content,
// not counted in it as well.
func TestFloatedReplacedPadding(t *testing.T) {
	for _, tag := range []string{"img", "canvas"} {
		box := layoutHTML(t, `<html><body style="margin:0"><`+tag+` width="100" height="50" style="float:left;width:auto;height:auto;padding:0 10px"></body></html>`, 1024)
		b, it := findBox(box, tag), findImageItem(box, tag)
		if b == nil || it == nil {
			t.Fatalf("%s: no box or no item", tag)
		}
		assertF(t, tag+" box width", b.W, 120)
		assertF(t, tag+" content width", it.Width, 100)
		assertF(t, tag+" content height", it.LineHeight, 50)
	}
}

// TestFloatPaddingIsNotCountedTwice is the same for a float of text.
func TestFloatPaddingIsNotCountedTwice(t *testing.T) {
	box := layoutHTML(t, `<html><body style="margin:0"><section style="float:left;padding:0 10px">abcd</section></body></html>`, 1024)
	b := findBox(box, "section")
	if b == nil {
		t.Fatal("no box")
	}
	assertF(t, "box width", b.W, 60) // 4 runes of 10 and the padding
}

// TestReplacedContributionBorderBox: the width of a border-box element has its
// padding in it already.
func TestReplacedContributionBorderBox(t *testing.T) {
	root, err := dom.Parse(`<html><body><canvas width="100" height="50"></canvas></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	n := firstTag(root, "canvas")
	l := &layouter{}
	st := &css.Style{BoxSizing: css.BorderBox, Width: css.Length{Px: 80}, Height: css.Length{Auto: true},
		MaxWidth: css.Length{Auto: true}, Padding: css.Edges{Left: 10, Right: 10}}
	assertF(t, "explicit", l.replacedContribution(n, st), 80)
	st.Width = css.Length{Px: 5}
	assertF(t, "narrower than its padding", l.replacedContribution(n, st), 20)
	st.Width = css.Length{Auto: true}
	assertF(t, "auto", l.replacedContribution(n, st), 120)
	st.Width = css.Length{Px: 50, IsPercent: true}
	assertF(t, "percentage", l.replacedContribution(n, st), 120)
	st.BoxSizing, st.Width = css.ContentBox, css.Length{Px: 80}
	assertF(t, "content-box", l.replacedContribution(n, st), 100)
}

// TestAttributeSizesAreCSSPx: at 2 device px to a CSS px, a natural size read
// from attributes doubles; one that was loaded is in device px already.
func TestAttributeSizesAreCSSPx(t *testing.T) {
	root, err := dom.Parse(`<html><body><canvas width="100" height="50"></canvas><iframe></iframe><img width="30" height="20"></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	canvas, iframe, img := firstTag(root, "canvas"), firstTag(root, "iframe"), firstTag(root, "img")
	l := &layouter{scale: 2, imgSize: map[*dom.Node][2]float64{canvas: {7, 7}}}
	check := func(what string, n *dom.Node, w, h float64) {
		t.Helper()
		gw, gh := l.imageSize(n)
		assertF(t, what+" width", gw, w)
		assertF(t, what+" height", gh, h)
	}
	check("canvas", canvas, 200, 100)
	check("iframe", iframe, 600, 300)
	check("img", img, 60, 40)
	l.imgSize[img] = [2]float64{31, 21}
	check("loaded img", img, 31, 21)
	l.scale = 0
	check("canvas, no scale", canvas, 100, 50)
}

func firstTag(n *dom.Node, tag string) *dom.Node {
	if n.Type == dom.Element && n.Tag == tag {
		return n
	}
	for _, c := range n.Children {
		if got := firstTag(c, tag); got != nil {
			return got
		}
	}
	return nil
}
