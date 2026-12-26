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
	check := func(what string, want float64) {
		t.Helper()
		assertF(t, what+": max-content", l.preferredWidth(n, st), want)
		assertF(t, what+": min-content", l.minContentWidth(n, st), want)
	}
	check("explicit", 80)
	st.Width = css.Length{Px: 5}
	check("narrower than its padding", 20)
	st.Width = css.Length{Auto: true}
	check("auto", 120)
	st.Width = css.Length{Px: 50, IsPercent: true}
	check("percentage", 120)
	st.BoxSizing, st.Width = css.ContentBox, css.Length{Px: 80}
	check("content-box", 100)
	st.MaxWidth = css.Length{Px: 50}
	check("max-width", 70)
	st.MaxWidth = css.Length{Px: 50, IsPercent: true}
	check("percentage max-width", 100)
	// Another node contributes nothing as a replaced element.
	if w, ok := l.replacedContribution(firstTag(root, "body"), st); w != 0 || ok {
		t.Errorf("body: got %v, %v, want 0, false", w, ok)
	}
}

// TestUnsizedImageContribution: an image that is not loaded and gives only its
// width is not laid out as a replaced element, but still asks for that width.
func TestUnsizedImageContribution(t *testing.T) {
	root, err := dom.Parse(`<html><body><img width="100"></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	n := firstTag(root, "img")
	l := &layouter{}
	st := &css.Style{Width: css.Length{Auto: true}, Height: css.Length{Auto: true},
		MaxWidth: css.Length{Auto: true}, Padding: css.Edges{Left: 10, Right: 10}}
	if w, ok := l.replacedContribution(n, st); w != 0 || ok {
		t.Errorf("got %v, %v, want 0, false", w, ok)
	}
	assertF(t, "max-content", l.preferredWidth(n, st), 120)
	assertF(t, "min-content", l.minContentWidth(n, st), 120)
}

// TestReplacedRatio: the aspect-ratio of the style comes first, and there is no
// ratio without a style or with an empty natural size.
func TestReplacedRatio(t *testing.T) {
	plain, square := &css.Style{}, &css.Style{AspectRatio: 1}
	for _, tc := range []struct {
		what   string
		st     *css.Style
		iw, ih float64
		rw, rh float64
		ok     bool
	}{
		{"natural", plain, 100, 50, 100, 50, true},
		{"aspect-ratio", square, 100, 50, 1, 1, true},
		{"aspect-ratio, no natural size", square, 0, 0, 1, 1, true},
		{"no style", nil, 100, 50, 100, 50, false},
		{"no width", plain, 0, 50, 0, 50, false},
		{"no height", plain, 100, 0, 100, 0, false},
	} {
		if rw, rh, ok := replacedRatio(tc.st, tc.iw, tc.ih); rw != tc.rw || rh != tc.rh || ok != tc.ok {
			t.Errorf("%s: got %v, %v, %v, want %v, %v, %v", tc.what, rw, rh, ok, tc.rw, tc.rh, tc.ok)
		}
	}
}

// TestScaledToWidth: a size scaled to the width it has does not go through
// ih * w / iw, which can round it.
func TestScaledToWidth(t *testing.T) {
	if w, h := scaledToWidth(50, 100, 60); w != 50 || h != 30 {
		t.Errorf("halved: got %v x %v, want 50 x 30", w, h)
	}
	iw, ih := 3.0, 0.1
	if p := ih * iw; p/iw == ih {
		t.Fatal("this size does not round: the case below checks nothing")
	}
	if w, h := scaledToWidth(iw, iw, ih); w != iw || h != ih {
		t.Errorf("same width: got %v x %v, want %v x %v", w, h, iw, ih)
	}
}

// TestReplacedSizeOfOtherNodes: only a replaced element has a natural size,
// whatever attributes another node carries.
func TestReplacedSizeOfOtherNodes(t *testing.T) {
	root, err := dom.Parse(`<html><body><div width="100" height="50"></div><img width="100" height="50"></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	l := &layouter{}
	size := func(what string, n *dom.Node) (w, h float64, ok bool) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s: panic: %v", what, r)
			}
		}()
		return l.replacedSize(n)
	}
	if w, h, ok := size("img", firstTag(root, "img")); w != 100 || h != 50 || !ok {
		t.Errorf("img = %v,%v,%v want 100,50,true", w, h, ok)
	}
	for what, n := range map[string]*dom.Node{
		"no node":          nil,
		"a text node":      {Type: dom.Text, Tag: "canvas"},
		"a div with sizes": firstTag(root, "div"),
	} {
		if w, h, ok := size(what, n); w != 0 || h != 0 || ok {
			t.Errorf("%s = %v,%v,%v want 0,0,false", what, w, h, ok)
		}
	}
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

// TestReplacedWidthInEveryContext: the ratio, min-width, max-width and
// box-sizing give a replaced element the same size whatever lays it out.
func TestReplacedWidthInEveryContext(t *testing.T) {
	contexts := []struct{ name, open, css, close string }{
		{"block", `<div style="width:400px">`, "display:block", `</div>`},
		{"float", `<div style="width:400px">`, "float:left", `</div>`},
		{"absolute", `<div style="position:relative;width:400px;height:300px">`, "position:absolute;left:0;top:0", `</div>`},
		{"absolute, inset 0", `<div style="position:relative;width:400px;height:300px">`, "position:absolute;left:0;top:0;right:0;bottom:0", `</div>`},
		{"flex row", `<div style="display:flex;width:400px">`, "", `</div>`},
		{"flex column", `<div style="display:flex;flex-direction:column;width:400px">`, "", `</div>`},
		{"grid", `<div style="display:grid;width:400px">`, "", `</div>`},
		{"grid, start", `<div style="display:grid;width:400px;justify-items:start;align-items:start">`, "", `</div>`},
	}
	for _, c := range []struct {
		name, css  string
		boxW, boxH float64
		w, h       float64
	}{
		{"natural", "", 100, 50, 100, 50},
		{"height", "height:100px", 200, 100, 200, 100},
		{"border-box height", "height:100px;padding:10px;box-sizing:border-box", 180, 100, 160, 80},
		{"min-width", "min-width:200px", 200, 100, 200, 100},
		{"max-width", "max-width:50px", 50, 25, 50, 25},
		{"border-box max-width", "max-width:40px;padding:10px;box-sizing:border-box", 40, 30, 20, 10},
		{"explicit width", "width:200px", 200, 100, 200, 100},
		{"border-box width", "width:120px;padding:10px;box-sizing:border-box", 120, 70, 100, 50},
	} {
		for _, ctx := range contexts {
			for _, tag := range []string{"img", "canvas"} {
				t.Run(c.name+"/"+ctx.name+"/"+tag, func(t *testing.T) {
					box := layoutHTML(t, `<html><body style="margin:0">`+ctx.open+`<`+tag+
						` width="100" height="50" style="width:auto;height:auto;`+ctx.css+`;`+c.css+`"></`+tag+`>`+ctx.close+`</body></html>`, 1024)
					b, it := findBox(box, tag), findImageItem(box, tag)
					if b == nil || it == nil {
						t.Fatal("no box or no item")
					}
					assertF(t, "box width", b.W, c.boxW)
					assertF(t, "box height", b.H, c.boxH)
					assertF(t, "content width", it.Width, c.w)
					assertF(t, "content height", it.LineHeight, c.h)
				})
			}
		}
	}
}

// TestReplacedFlexItemMainSize: a replaced flex item is as wide as the flex
// algorithm makes it, and what follows it starts where it ends.
func TestReplacedFlexItemMainSize(t *testing.T) {
	for _, c := range []struct {
		name, row, attrs, css string
		w, h                  float64
	}{
		{"grows", "width:400px", `width="100" height="100"`, "flex:1", 350, 350},
		{"shrinks with min-width 0", "width:200px", `width="400" height="100"`, "flex:1;min-width:0", 150, 37.5},
		{"keeps its content size", "width:200px", `width="400" height="100"`, "", 400, 100},
		{"stretched height gives the width", "width:800px;height:200px", `width="100" height="50"`, "", 400, 200},
		{"does not shrink below the stretched width", "width:400px;height:200px", `width="100" height="50"`, "", 400, 200},
		{"does not grow to its content size", "width:200px", `width="400" height="100"`, "width:180px", 180, 45},
		{"shrinks from a specified width", "width:200px", `width="100" height="50"`, "width:500px", 150, 75},
	} {
		for _, tag := range []string{"img", "canvas"} {
			t.Run(c.name+"/"+tag, func(t *testing.T) {
				box := layoutHTML(t, `<html><body style="margin:0"><div style="display:flex;`+c.row+`"><`+tag+` `+c.attrs+
					` style="width:auto;height:auto;`+c.css+`"></`+tag+`><p style="margin:0;flex:none;width:50px">a</p></div></body></html>`, 1024)
				b, p := findBox(box, tag), findBox(box, "p")
				if b == nil || p == nil {
					t.Fatal("no box")
				}
				assertF(t, "width", b.W, c.w)
				assertF(t, "height", b.H, c.h)
				assertF(t, "x of the next item", p.X, c.w)
			})
		}
	}
}

// TestBorderBoxHeightInEveryContext: an explicit border-box height includes the
// padding of an ordinary box too, whatever lays it out.
func TestBorderBoxHeightInEveryContext(t *testing.T) {
	for _, c := range []struct{ name, parent, css string }{
		{"block", "", ""},
		{"float", "", "float:left"},
		{"absolute", "position:relative", "position:absolute"},
		{"flex row", "display:flex", ""},
		{"flex column", "display:flex;flex-direction:column", ""},
		{"grid", "display:grid", ""},
		{"percentage", "height:200px", "height:50%"},
		{"absolute percentage", "position:relative;height:200px", "position:absolute;height:50%"},
		{"flex row percentage", "display:flex;height:200px", "height:50%"},
	} {
		t.Run(c.name, func(t *testing.T) {
			box := layoutHTML(t, `<html><body style="margin:0"><div style="`+c.parent+
				`"><section style="width:200px;height:100px;padding:10px;box-sizing:border-box;`+c.css+`">a</section></div></body></html>`, 1024)
			b := findBox(box, "section")
			if b == nil {
				t.Fatal("no box")
			}
			assertF(t, "width", b.W, 200)
			assertF(t, "height", b.H, 100)
		})
	}
	for _, display := range []string{"inline-block", "inline-flex"} {
		t.Run(display, func(t *testing.T) {
			items := firstLineItems(layoutHTML(t, `<html><body style="margin:0"><section style="width:200px;height:100px;padding:10px;box-sizing:border-box;display:`+
				display+`">a</section></body></html>`, 1024))
			if len(items) != 1 || items[0].NestedBox == nil {
				t.Fatalf("items = %v, want one with a box", texts(items))
			}
			assertF(t, "width", items[0].NestedBox.W, 200)
			assertF(t, "height", items[0].NestedBox.H, 100)
		})
	}
	t.Run("table cell", func(t *testing.T) {
		box := layoutHTML(t, `<html><body style="margin:0"><table style="border-spacing:0"><tr><td style="width:200px;height:100px;padding:10px;box-sizing:border-box">a</td></tr></table></body></html>`, 1024)
		b := findBox(box, "td")
		if b == nil {
			t.Fatal("no box")
		}
		assertF(t, "height", b.H, 100)
	})
}

// TestReplacedTableCell: a replaced element made a table cell has its own size,
// not its column's.
func TestReplacedTableCell(t *testing.T) {
	for _, tag := range []string{"img", "canvas"} {
		t.Run(tag, func(t *testing.T) {
			box := layoutHTML(t, `<html><body style="margin:0"><section style="display:table;width:400px;border-spacing:0"><div style="display:table-row"><`+
				tag+` width="100" height="50" style="display:table-cell"></`+tag+`></div></section></body></html>`, 1024)
			b := findBox(box, "section")
			if b == nil {
				t.Fatal("no box")
			}
			assertF(t, "height of the table", b.H, 50)
		})
	}
}

// TestAutoReplacedWidthOfAHeightInsideItsPadding: a border-box height smaller
// than the vertical padding leaves an empty content box, not a negative one.
func TestAutoReplacedWidthOfAHeightInsideItsPadding(t *testing.T) {
	st := &css.Style{BoxSizing: css.BorderBox, Height: css.Length{Px: 5}}
	st.Padding.Top, st.Padding.Bottom = 10, 10
	assertF(t, "width", (&layouter{}).autoReplacedWidth(st, 100, 50), 0)
}

// TestReplacedPercentageHeight: a percentage of a definite height gives a
// replaced element its height and, by its ratio, its width; a percentage of an
// indefinite one is auto (CSS 2.1 §10.5).
func TestReplacedPercentageHeight(t *testing.T) {
	const parent = `width:400px;`
	for _, c := range []struct {
		name, parent, css string
		boxW, boxH        float64
		w, h              float64
	}{
		{"block", "height:200px", "display:block;height:50%", 200, 100, 200, 100},
		{"float", "height:200px", "float:left;height:50%", 200, 100, 200, 100},
		{"absolute", "position:relative;height:200px", "position:absolute;height:50%", 200, 100, 200, 100},
		{"absolute in a padding box", "position:relative;height:180px;padding:10px 0", "position:absolute;height:50%", 200, 100, 200, 100},
		{"flex row", "display:flex;height:200px", "height:50%", 200, 100, 200, 100},
		{"flex column", "display:flex;flex-direction:column;align-items:flex-start;height:200px", "height:50%", 200, 100, 200, 100},
		{"border-box", "height:200px", "display:block;height:50%;padding:10px;box-sizing:border-box", 180, 100, 160, 80},
		{"explicit width", "height:200px", "display:block;width:30px;height:50%", 30, 100, 30, 100},
		{"max-width", "height:200px", "display:block;height:50%;max-width:50px", 50, 100, 50, 100},
		{"zero", "height:200px", "display:block;height:0%", 0, 0, 0, 0},
		{"indefinite block", "", "display:block;height:50%", 100, 50, 100, 50},
		{"indefinite float", "", "float:left;height:50%", 100, 50, 100, 50},
		{"indefinite flex row", "display:flex;align-items:flex-start", "height:50%", 100, 50, 100, 50},
		{"indefinite, CSS width", "", "display:block;width:200px;height:50%", 200, 100, 200, 100},
	} {
		for _, tag := range []string{"img", "canvas"} {
			t.Run(c.name+"/"+tag, func(t *testing.T) {
				box := layoutHTML(t, `<html><body style="margin:0"><div style="`+parent+c.parent+`"><`+tag+
					` width="100" height="50" style="width:auto;`+c.css+`"></`+tag+`></div></body></html>`, 1024)
				b, it := findBox(box, tag), findImageItem(box, tag)
				if b == nil || it == nil {
					t.Fatal("no box or no item")
				}
				assertF(t, "box width", b.W, c.boxW)
				assertF(t, "box height", b.H, c.boxH)
				assertF(t, "content width", it.Width, c.w)
				assertF(t, "content height", it.LineHeight, c.h)
			})
		}
	}
}

// TestReplacedAspectRatio: aspect-ratio takes the place of the natural ratio of
// a replaced element, whichever of its sizes leads, and the picture has the
// size of its box.
func TestReplacedAspectRatio(t *testing.T) {
	const block, inline = "display:block;", ""
	for _, c := range []struct {
		name, display, parent, css string
		w, h                       float64
	}{
		{"width leads", block, "", "width:80px;aspect-ratio:1", 80, 80},
		{"height leads", block, "", "height:80px;aspect-ratio:1", 80, 80},
		{"percentage height leads", block, "height:200px", "height:50%;aspect-ratio:1/2", 50, 100},
		{"natural width leads", block, "", "aspect-ratio:1", 100, 100},
		{"both sizes", block, "", "width:30px;height:80px;aspect-ratio:1", 30, 80},
		{"max-width", block, "", "height:80px;max-width:20px;aspect-ratio:1", 20, 80},
		{"auto", block, "", "height:80px;aspect-ratio:auto 1/1", 160, 80},
		{"negative height", block, "", "height:-5px", 100, 50},
		{"float, height leads", "float:left;", "", "height:80px;aspect-ratio:1", 80, 80},
		{"absolute, height leads", "position:absolute;", "", "height:80px;aspect-ratio:1", 80, 80},
		{"flex row, height leads", inline, "display:flex;align-items:flex-start", "height:80px;aspect-ratio:1", 80, 80},
		{"flex row, width leads", inline, "display:flex;align-items:flex-start", "width:80px;aspect-ratio:1", 80, 80},
		{"inline, width leads", inline, "", "width:80px;aspect-ratio:1", 80, 80},
		{"inline, height leads", inline, "", "height:80px;aspect-ratio:1", 80, 80},
		{"inline, natural width leads", inline, "", "aspect-ratio:1", 100, 100},
		{"inline, ratio of the natural width", inline, "", "aspect-ratio:100", 100, 1},
		{"inline, both sizes", inline, "", "width:30px;height:80px;aspect-ratio:1", 30, 80},
		{"inline, natural", inline, "", "", 100, 50},
	} {
		for _, tag := range []string{"img", "canvas"} {
			t.Run(c.name+"/"+tag, func(t *testing.T) {
				box := layoutHTML(t, `<html><body style="margin:0"><div style="width:400px;`+c.parent+`"><`+tag+
					` width="100" height="50" style="width:auto;height:auto;`+c.display+c.css+`"></`+tag+`></div></body></html>`, 1024)
				it := findImageItem(box, tag)
				if it == nil {
					t.Fatal("no item")
				}
				assertF(t, "picture width", it.Width, c.w)
				assertF(t, "picture height", it.LineHeight, c.h)
				if b := findBox(box, tag); b != nil {
					assertF(t, "box width", b.W, c.w)
					assertF(t, "box height", b.H, c.h)
				}
			})
		}
	}
}

// TestReplacedContributionOfAPercentageHeight: a contribution is asked for
// before the containing block of the element is known, so the height that is
// definite at that time is not the one its percentage is of.
func TestReplacedContributionOfAPercentageHeight(t *testing.T) {
	root, err := dom.Parse(`<html><body><canvas width="100" height="50"></canvas></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	l := &layouter{cbH: 800, cbHDefinite: true}
	st := &css.Style{Width: css.Length{Auto: true}, MaxWidth: css.Length{Auto: true}, Height: css.Length{Px: 50, IsPercent: true}}
	check := func(what string, want float64) {
		t.Helper()
		w, ok := l.replacedContribution(firstTag(root, "canvas"), st)
		if !ok {
			t.Errorf("%s: a canvas is not sized as a replaced element", what)
		}
		assertF(t, what, w, want)
	}
	check("percentage", 100)
	st.Height = css.Length{Px: 100}
	check("px", 200)
}

// TestFloatedReplacedWiderThanItsContainer: a replaced float has its own width
// (CSS 2.1 §10.3.6); only the others shrink to fit (§10.3.5).
func TestFloatedReplacedWiderThanItsContainer(t *testing.T) {
	for _, c := range []struct {
		name, attrs, css string
		w, h             float64
	}{
		{"natural", `width="400" height="100"`, "", 400, 100},
		{"height", `width="100" height="50"`, "height:150px", 300, 150},
		{"height and margins", `width="100" height="50"`, "margin:10px;height:100px", 200, 100},
		{"max-width", `width="400" height="100"`, "max-width:100%", 200, 50},
	} {
		for _, tag := range []string{"img", "canvas"} {
			t.Run(c.name+"/"+tag, func(t *testing.T) {
				box := layoutHTML(t, `<html><body style="margin:0"><div style="width:200px"><`+tag+` `+c.attrs+
					` style="float:left;width:auto;height:auto;`+c.css+`"></`+tag+`></div></body></html>`, 1024)
				b := findBox(box, tag)
				if b == nil {
					t.Fatal("no box")
				}
				assertF(t, "width", b.W, c.w)
				assertF(t, "height", b.H, c.h)
			})
		}
	}
	box := layoutHTML(t, `<html><body style="margin:0"><div style="width:50px"><section style="float:left">abcd efgh</section></div></body></html>`, 1024)
	b := findBox(box, "section")
	if b == nil {
		t.Fatal("no box")
	}
	assertF(t, "width of a float of text", b.W, 50)
}

// TestBorderBoxOfASolvedHeight: a height that the insets or the flex line give
// a border-box element is that of its border box, and its percentage-height
// children have the content box that leaves.
func TestBorderBoxOfASolvedHeight(t *testing.T) {
	for _, c := range []struct {
		name, parent, css string
		h, childH         float64
	}{
		{"both insets", "position:relative;height:300px", "position:absolute;top:10px;bottom:20px;width:100px", 270, 246},
		{"stretched flex item", "display:flex;height:150px", "", 150, 126},
	} {
		t.Run(c.name, func(t *testing.T) {
			box := layoutHTML(t, `<html><body style="margin:0"><div style="`+c.parent+
				`"><section style="box-sizing:border-box;padding:10px;border:2px solid #000;`+c.css+
				`"><p style="margin:0;height:100%">a</p></section></div></body></html>`, 1024)
			b, p := findBox(box, "section"), findBox(box, "p")
			if b == nil || p == nil {
				t.Fatal("no box")
			}
			assertF(t, "height", b.H, c.h)
			assertF(t, "height of the child", p.H, c.childH)
		})
	}
}

// TestGridRowOfExplicitWidthImage: the row is as tall as the image is at its
// own width, not at its cell's.
func TestGridRowOfExplicitWidthImage(t *testing.T) {
	box := layoutHTML(t, `<html><body style="margin:0"><section style="display:grid;width:400px"><canvas width="100" height="50" style="width:200px"></canvas></section></body></html>`, 1024)
	b := findBox(box, "section")
	if b == nil {
		t.Fatal("no box")
	}
	assertF(t, "row height", b.H, 100)
}

// TestAttrFloatRefusesWhatIsNotASize: ParseFloat reads more than sizes.
func TestAttrFloatRefusesWhatIsNotASize(t *testing.T) {
	for v, want := range map[string]float64{
		"100": 100, " 12.5px ": 12.5, "2147483647": 2147483647,
		"2147483648": 0, "1e300": 0, "Inf": 0, "-Inf": 0, "NaN": 0, "abc": 0,
	} {
		root, err := dom.Parse(`<html><body><img width="` + v + `"></body></html>`)
		if err != nil {
			t.Fatal(err)
		}
		assertF(t, "width="+v, attrFloat(firstTag(root, "img"), "width"), want)
	}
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
