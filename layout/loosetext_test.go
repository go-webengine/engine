// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package layout

import (
	"strings"
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// spacedText returns all the text of b, line by line and then child by child,
// with a space wherever two items of a line do not touch.
func spacedText(b *Box) string {
	var sb strings.Builder
	for _, ln := range b.Lines {
		end := ln.X
		for _, it := range ln.Items {
			if it.X > end+0.5 {
				sb.WriteByte(' ')
			}
			sb.WriteString(it.Text)
			end = it.X + it.Width
		}
	}
	for _, c := range b.Children {
		sb.WriteString(spacedText(c))
	}
	return sb.String()
}

// childTexts returns the trimmed text of each child box of the first div.
func childTexts(t *testing.T, src string) []string {
	t.Helper()
	box := findBox(layoutHTML(t, src, 400), "div")
	out := []string{}
	for _, c := range box.Children {
		out = append(out, strings.TrimSpace(spacedText(c)))
	}
	return out
}

func assertTexts(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") || len(got) != len(want) {
		t.Fatalf("children = %q, want %q", got, want)
	}
}

// Text placed directly in a grid container is wrapped in an anonymous grid
// item, one per run of text between two elements.
func TestGridLooseText(t *testing.T) {
	const open = `<html><body style="margin:0"><div style="display:grid;grid-template-columns:100px 100px">`
	const end = `</div></body></html>`
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"only text", `aa`, []string{"aa"}},
		{"before, between and after", `aa<p>bb</p>cc<p>dd</p>ee`, []string{"aa", "bb", "cc", "dd", "ee"}},
		{"white space", " \n<p>bb</p> \n<p>dd</p>\n", []string{"bb", "dd"}},
		{"an inline element is its own item", `aa<b>bb</b>cc`, []string{"aa", "bb", "cc"}},
		{"a comment does not cut the text", `aa<!-- x -->cc`, []string{"aacc"}},
		{"a hidden element does not cut the text", `aa<i style="display:none">x</i>cc`, []string{"aacc"}},
		{"an absolute element cuts the text", `aa<i style="position:absolute">x</i>cc`, []string{"aa", "cc"}},
		{"a no-break space is not white space", `&nbsp;<p>bb</p>`, []string{"", "bb"}},
		{"text of a display:contents child", `aa<span style="display:contents">bb</span><p>dd</p>`, []string{"aabb", "dd"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := childTexts(t, open+tc.src+end)
			if strings.Contains(tc.src, "absolute") && len(got) > 0 && got[len(got)-1] == "x" {
				got = got[:len(got)-1] // the absolute box itself, placed last
			}
			assertTexts(t, got, tc.want...)
		})
	}
}

// The anonymous item takes a cell like any other item.
func TestGridLooseTextTakesACell(t *testing.T) {
	g := findBox(layoutHTML(t, `<html><body style="margin:0"><div style="display:grid;grid-template-columns:100px 100px">`+
		`aa<p style="margin:0">bb</p>cc</div></body></html>`, 400), "div")
	assertTexts(t, childTexts(t, `<html><body style="margin:0"><div style="display:grid;grid-template-columns:100px 100px">`+
		`aa<p style="margin:0">bb</p>cc</div></body></html>`), "aa", "bb", "cc")
	assertF(t, "first x", g.Children[0].X, 0)
	assertF(t, "second x", g.Children[1].X, 100)
	assertF(t, "third x", g.Children[2].X, 0)
	assertF(t, "third y", g.Children[2].Y, 20)
	assertF(t, "container height", g.H, 40)
}

// An auto track is as wide as the loose text in it, and the text keeps the
// inherited style of the container but none of its box properties.
func TestGridLooseTextSizesItsTrack(t *testing.T) {
	g := findBox(layoutHTML(t, `<html><body style="margin:0"><div style="display:grid;grid-template-columns:auto 1fr;padding:5px;background:red">`+
		`abcd<p style="margin:0">bb</p></div></body></html>`, 400), "div")
	if len(g.Children) != 2 {
		t.Fatalf("children = %d, want 2", len(g.Children))
	}
	assertF(t, "text x", g.Children[0].X, 5)
	assertF(t, "text w", g.Children[0].W, 40)
	assertF(t, "second x", g.Children[1].X, 45)
	if g.Children[0].Style.Background.A != 0 {
		t.Errorf("the anonymous item repeats the background of its container")
	}
}

// Loose inline content of a multi-column container forms anonymous blocks, as
// it does in normal flow.
func TestMultiColLooseText(t *testing.T) {
	const open = `<html><body style="margin:0"><div style="width:216px;column-count:2">`
	const end = `</div></body></html>`
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"only text", `aa`, []string{"aa"}},
		{"before, between and after", `aa<p>bb</p>cc<p>dd</p>ee`, []string{"aa", "bb", "cc", "dd", "ee"}},
		{"white space", " \n<p>bb</p> \n<p>dd</p>\n", []string{"bb", "dd"}},
		{"an inline element stays in the line", `aa<b>bb</b>cc<p>dd</p>`, []string{"aabbcc", "dd"}},
		{"white space between inline elements", `<b>aa</b> <i>bb</i><p>dd</p>`, []string{"aa bb", "dd"}},
		{"a float is its own box", `aa<i style="float:left">bb</i>cc`, []string{"aa", "bb", "cc"}},
		{"a comment does not cut the line", `aa<!-- x -->cc`, []string{"aacc"}},
		{"a hidden element does not cut the line", `aa<i style="display:none">x</i>cc`, []string{"aacc"}},
		{"an absolute element does not cut the line", `aa<i style="position:absolute">x</i>cc`, []string{"aacc"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := childTexts(t, open+tc.src+end)
			if strings.Contains(tc.src, "absolute") && len(got) > 0 && got[len(got)-1] == "x" {
				got = got[:len(got)-1] // the absolute box itself, placed last
			}
			assertTexts(t, got, tc.want...)
		})
	}
}

// The lines of an anonymous block are shared out between the columns, and so
// are the pictures of a gallery made of inline elements.
func TestMultiColSpreadsLinesOverTheColumns(t *testing.T) {
	const open = `<html><body style="margin:0"><div style="width:216px;column-count:2">`
	const end = `</div></body></html>`
	const tile = `<i style="display:inline-block;width:90px;height:30px"></i> `
	for _, tc := range []struct {
		name, src string
		lineH     float64
	}{
		{"text", `aaaaaaaa bbbbbbbb cccccccc dddddddd`, 20},
		{"inline blocks", tile + tile + tile + tile, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			div := findBox(layoutHTML(t, open+tc.src+end, 400), "div")
			if len(div.Children) != 4 {
				t.Fatalf("children = %d, want one per line, 4", len(div.Children))
			}
			for i, want := range [][2]float64{{0, 0}, {0, tc.lineH}, {116, 0}, {116, tc.lineH}} {
				c := div.Children[i]
				assertF(t, "x", c.X, want[0])
				assertF(t, "y", c.Y, want[1])
				assertF(t, "content y", c.ContentY, want[1])
				assertF(t, "h", c.H, tc.lineH)
				assertF(t, "content h", c.ContentH, tc.lineH)
				if len(c.Lines) != 1 {
					t.Fatalf("box %d has %d lines, want 1", i, len(c.Lines))
				}
				assertF(t, "line x", c.Lines[0].X, want[0])
				assertF(t, "line y", c.Lines[0].Y, want[1])
			}
			assertF(t, "container height", div.H, 2*tc.lineH)
		})
	}
}

// An inline element that holds a block, and an element of several lines, stay
// whole.
func TestMultiColKeepsOtherBoxesWhole(t *testing.T) {
	const open = `<html><body style="margin:0"><div style="width:216px;column-count:2">`
	const end = `</div></body></html>`
	for _, src := range []string{
		`<span>aaaaaaaa<p>bbbbbbbb</p></span>`,
		`<p>aaaaaaaa bbbbbbbb</p>`,
	} {
		if div := findBox(layoutHTML(t, open+src+end, 400), "div"); len(div.Children) != 1 {
			t.Errorf("%s: children = %d, want 1", src, len(div.Children))
		}
	}
}

// An ancestor that measures its content first does not double the text.
func TestLooseTextInAMeasuredContainer(t *testing.T) {
	for _, style := range []string{"display:grid", "column-count:2"} {
		root := layoutHTML(t, `<html><body style="margin:0"><section style="display:flex"><div style="`+style+`">`+
			`aa<p style="margin:0">bb</p>cc</div></section></body></html>`, 400)
		if got := spacedText(root); strings.Count(got, "aa") != 1 || strings.Count(got, "cc") != 1 {
			t.Errorf("%s: text = %q, want aa and cc once each", style, got)
		}
	}
}

// The width of a float is measured before the float is placed, and both lay
// out an inline block in it, with the container that block holds. Each run of
// text must keep one anonymous block, not get one per layout.
func TestLooseTextLaidOutTwiceKeepsItsBlock(t *testing.T) {
	for _, style := range []string{"display:grid", "column-count:2"} {
		doc, err := dom.Parse(`<html><body><section style="float:left"><span style="display:inline-block"><div style="` + style + `">` +
			`aa<p>bb</p>cc</div></span></section></body></html>`)
		if err != nil {
			t.Fatal(err)
		}
		sm := css.Cascade(doc)
		LayoutDocument(doc, sm, 400, fakeMeasurer{}, nil)
		blocks := 0
		for n := range sm {
			if n.Tag == AnonymousTag {
				blocks++
			}
		}
		if blocks != 2 {
			t.Errorf("%s: %d anonymous blocks in the style map, want 2, one per run", style, blocks)
		}
	}
}
