// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package layout

import (
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// boxOfID finds the box of an element wherever it is: among the block boxes, or
// nested in a line (inline-block, inline-flex).
func boxOfID(b *Box, id string) *Box {
	if got := findBoxByID(b, id); got != nil {
		return got
	}
	if it := findItemByID(b, id); it != nil {
		return it.NestedBox
	}
	return nil
}

// TestBorderBoxHeightInEveryContext lays out one element, 100px wide and 60px
// tall with box-sizing:border-box, in every context that lays a box out on its
// own. Its edges are inside those 60px everywhere, as they are in normal flow.
func TestBorderBoxHeightInEveryContext(t *testing.T) {
	const el = `box-sizing:border-box;width:100px;height:60px;padding:5px;border:10px solid #000;`
	div := func(extra string) string { return `<div id="x" style="` + el + extra + `">a</div>` }
	for _, tc := range []struct{ name, src string }{
		{"normal flow", div("")},
		{"absolute", div("position:absolute")},
		{"fixed", div("position:fixed")},
		{"float", div("float:left")},
		{"flex row", `<div style="display:flex">` + div("") + `</div>`},
		{"flex row, not stretched", `<div style="display:flex;align-items:center">` + div("") + `</div>`},
		{"flex column", `<div style="display:flex;flex-direction:column">` + div("") + `</div>`},
		{"grid", `<div style="display:grid">` + div("") + `</div>`},
		{"grid, not stretched", `<div style="display:grid;align-items:start;justify-items:start">` + div("") + `</div>`},
		{"inline-block", `<p>b ` + div("display:inline-block") + `</p>`},
		{"inline-flex", `<p>b ` + div("display:inline-flex") + `</p>`},
		{"flex container, absolute", div("position:absolute;display:flex")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boxOfID(layoutHTML(t, `<html><body style="margin:0">`+tc.src+`</body></html>`, 800), "x")
			if b == nil {
				t.Fatal("no box")
			}
			assertF(t, "W", b.W, 100)
			assertF(t, "H", b.H, 60)
			assertF(t, "ContentH", b.ContentH, 30)
		})
	}
}

// TestIsolatedBorderBoxHeightValues varies the height itself, for a box laid out
// on its own and for a float.
func TestIsolatedBorderBoxHeightValues(t *testing.T) {
	const edges = `box-sizing:border-box;width:100px;padding:5px;border:10px solid #000;`
	for _, tc := range []struct {
		name, height, box string
		want              float64
	}{
		{"smaller than its edges", "height:20px", "", 30},
		{"exactly its edges", "height:30px", "", 30},
		{"percentage of a definite height", "height:50%", "height:200px", 100},
		{"automatic", "", "height:200px", 30 + 20},
		{"content-box is unchanged", "box-sizing:content-box;height:60px", "", 90},
	} {
		for _, how := range []struct{ name, outer, inner string }{
			{"absolute", "position:relative;", "position:absolute;"},
			{"float", "", "float:left;"},
			{"flex column", "display:flex;flex-direction:column;", "flex-shrink:0;"},
		} {
			t.Run(tc.name+"/"+how.name, func(t *testing.T) {
				b := boxOfID(layoutHTML(t, `<html><body style="margin:0;line-height:20px">`+
					`<div style="`+how.outer+tc.box+`">`+
					`<div id="x" style="`+edges+how.inner+tc.height+`">a</div></div></body></html>`, 800), "x")
				assertF(t, "H", b.H, tc.want)
			})
		}
	}
}

// TestTableCellHeightIsAMinimum: a cell's height never cuts its content (CSS 2.1
// §17.5.3), whichever box the height is that of.
func TestTableCellHeightIsAMinimum(t *testing.T) {
	for _, tc := range []struct {
		name, style string
		want        float64
	}{
		{"border-box, room to spare", "box-sizing:border-box;height:60px", 60},
		{"border-box, content too tall", "box-sizing:border-box;height:30px", 40},
		{"border-box, smaller than its edges", "box-sizing:border-box;height:5px", 40},
		{"content-box, room to spare", "box-sizing:content-box;height:60px", 80},
		{"content-box, content too tall", "box-sizing:content-box;height:5px", 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boxOfID(layoutHTML(t, `<html><body style="margin:0;line-height:20px"><table style="border-spacing:0"><tr>`+
				`<td id="x" style="padding:10px;border:0;`+tc.style+`">a</td></tr></table></body></html>`, 800), "x")
			assertF(t, "H", b.H, tc.want)
		})
	}
}

// TestTableCellOutsideATableIsABlock: a float, an absolutely positioned box and a
// flex or grid item computes display:table-cell to block (CSS 2.1 §9.7), so its
// height is the one that is set and taller content overflows.
func TestTableCellOutsideATableIsABlock(t *testing.T) {
	for _, tc := range []struct {
		name, outer, inner string
		want               float64
	}{
		{"float", "", "float:left;height:30px", 30},
		{"absolute", "position:relative;height:50px", "position:absolute;height:30px", 30},
		{"absolute between two insets", "position:relative;height:50px", "position:absolute;top:0;bottom:0", 50},
		{"flex row", "display:flex;align-items:flex-start", "height:30px", 30},
		{"flex column", "display:flex;flex-direction:column", "height:30px", 30},
		{"grid, stretched", "display:grid", "height:30px", 30},
		{"grid, at its own width", "display:grid;align-items:start;justify-items:start", "height:30px", 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boxOfID(layoutHTML(t, `<html><body style="margin:0"><div style="`+tc.outer+`">`+
				`<div id="x" style="display:table-cell;`+tc.inner+`"><div style="width:40px;height:80px"></div></div>`+
				`</div></body></html>`, 800), "x")
			assertF(t, "H", b.H, tc.want)
		})
	}
}

// TestTableCellOutOfFlowInARowIsABlock: the same holds for a cell taken out of
// the flow of a real row, unlike one that is only shifted.
func TestTableCellOutOfFlowInARowIsABlock(t *testing.T) {
	for _, tc := range []struct {
		how  string
		want float64
	}{
		{"float:left", 30},
		{"position:absolute", 30},
		{"position:fixed", 30},
		{"position:relative", 80},
	} {
		t.Run(tc.how, func(t *testing.T) {
			b := boxOfID(layoutHTML(t, `<html><body style="margin:0"><table><tr>`+
				`<td id="x" style="padding:0;height:30px;`+tc.how+`"><div style="width:40px;height:80px"></div></td>`+
				`</tr></table></body></html>`, 800), "x")
			assertF(t, "H", b.H, tc.want)
		})
	}
}

// TestIsolatedBorderBoxPercentageHeight: a percentage with a definite basis is
// that share of it, edges included.
func TestIsolatedBorderBoxPercentageHeight(t *testing.T) {
	b := boxOfID(layoutHTML(t, `<html><body style="margin:0"><div style="position:relative;height:200px">`+
		`<div id="x" style="position:absolute;box-sizing:border-box;height:50%;width:60px;border:10px solid #000;overflow:hidden">`+
		`<div style="height:300px"></div></div></div></body></html>`, 800), "x")
	assertF(t, "H", b.H, 100)
	assertF(t, "content H", b.ContentH, 80)
}

// TestIsolatedBorderBoxPercentageOfAnAutomaticHeight: a percentage without a
// definite basis is auto, so the edges come on top of the one 20px line.
func TestIsolatedBorderBoxPercentageOfAnAutomaticHeight(t *testing.T) {
	for _, how := range []struct{ name, outer, inner string }{
		{"float", "", "float:left"},
		{"flex column", "display:flex;flex-direction:column", ""},
		{"grid", "display:grid", ""},
	} {
		t.Run(how.name, func(t *testing.T) {
			b := boxOfID(layoutHTML(t, `<html><body style="margin:0;line-height:20px"><div style="`+how.outer+`">`+
				`<div id="x" style="box-sizing:border-box;height:50%;border:10px solid #000;`+how.inner+`">a</div>`+
				`</div></body></html>`, 800), "x")
			assertF(t, "H", b.H, 40)
		})
	}
}

// TestPercentageInsideIsolatedBorderBox: the containing block of the children is
// the content box, so their percentages exclude its edges.
func TestPercentageInsideIsolatedBorderBox(t *testing.T) {
	for _, how := range []string{"position:absolute", "float:left"} {
		b := boxOfID(layoutHTML(t, `<html><body style="margin:0">`+
			`<div style="box-sizing:border-box;width:100px;height:100px;border:10px solid #000;`+how+`">`+
			`<div id="x" style="height:50%"></div></div></body></html>`, 800), "x")
		assertF(t, how+": child H", b.H, 40)
	}
}

// TestIsolatedBorderBoxImage: an image's height is the content height, and an
// automatic width follows it by the image's ratio.
func TestIsolatedBorderBoxImage(t *testing.T) {
	for _, tc := range []struct {
		name, outer, style     string
		boxW, boxH, imgW, imgH float64
	}{
		{"absolute", "", "position:absolute;height:70px", 120, 70, 100, 50},
		{"absolute, both sizes", "", "position:absolute;height:70px;width:70px", 70, 70, 50, 50},
		{"absolute, percentage", "", "position:absolute;height:35%", 120, 70, 100, 50},
		{"float, both sizes", "", "float:left;height:70px;width:70px", 70, 70, 50, 50},
		{"float, percentage", "", "float:left;height:35%;width:70px", 70, 70, 50, 50},
		{"grid", "display:grid;align-items:start;justify-items:start;", "height:70px", 120, 70, 100, 50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := dom.Parse(`<html><body style="margin:0"><div style="position:relative;height:200px;` + tc.outer + `">` +
				`<img id="x" style="box-sizing:border-box;border:10px solid #000;` + tc.style + `"></div></body></html>`)
			if err != nil {
				t.Fatal(err)
			}
			sizes := map[*dom.Node][2]float64{findByID(root, "x"): {200, 100}}
			page, _ := LayoutDocument(root, css.Cascade(root), 800, fakeMeasurer{}, sizes)
			b := boxOfID(page, "x")
			assertF(t, "box W", b.W, tc.boxW)
			assertF(t, "box H", b.H, tc.boxH)
			img := b.Lines[0].Items[0]
			assertF(t, "image W", img.Width, tc.imgW)
			assertF(t, "image H", img.Ascent, tc.imgH)
		})
	}
}

// TestIsolatedBorderBoxFormControl: the control fills the content box its
// height leaves, instead of overflowing it by its own edges.
func TestIsolatedBorderBoxFormControl(t *testing.T) {
	b := boxOfID(layoutHTML(t, `<html><body style="margin:0"><div style="display:flex;align-items:center">`+
		`<input id="x" style="box-sizing:border-box;width:100px;height:40px;padding:5px;border:1px solid #000"></div></body></html>`, 800), "x")
	assertF(t, "box H", b.H, 40)
	assertF(t, "control H", b.Lines[0].Items[0].Ascent, 28)
}
