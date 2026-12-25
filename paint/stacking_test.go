package paint

import (
	"image"
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/layout"
)

// A negative z-index child paints under its parent's own inline content, in
// both the raster and the vector painter.
func TestNegativeZIndexChildPaintsBelowContent(t *testing.T) {
	ts := &css.Style{FontSize: 20, Color: rgb(0, 0, 0)}
	under := &layout.Box{Node: div(), W: 60, H: 30, Position: css.PositionAbsolute, BelowContent: true,
		Style: &css.Style{Position: css.PositionAbsolute, ZIndex: -1, Background: rgb(255, 0, 0)}}
	box := &layout.Box{Node: div(), W: 60, H: 30, Style: &css.Style{ZIndexAuto: true},
		Children: []*layout.Box{under}, Below: []*layout.Box{under},
		Lines: []*layout.LineBox{{
			Items: []*layout.InlineItem{{Text: "█", Style: ts, X: 10, Y: 2, Ascent: 18, Width: 20, LineHeight: 26}},
		}},
	}
	c, _ := parity(t, box, 60, 30, nil, nil, 0.05)
	// The text's ink survives, over the child's red.
	dark := 0
	for y := 0; y < 30; y++ {
		for x := 0; x < 60; x++ {
			if c.img.RGBAAt(x, y).R < 64 {
				dark++
			}
		}
	}
	if dark == 0 {
		t.Error("vector: the negative z-index child covers the text")
	}
	img := image.NewRGBA(image.Rect(0, 0, 60, 30))
	Paint(img, box, NewFonts(), nil)
	dark = 0
	for y := 0; y < 30; y++ {
		for x := 0; x < 60; x++ {
			if img.RGBAAt(x, y).R < 64 {
				dark++
			}
		}
	}
	if dark == 0 {
		t.Error("raster: the negative z-index child covers the text")
	}
}

// An offscreen layer (opacity, filter) is sized from the subtree it paints,
// including the boxes it lists in Below and those hanging from a line item.
func TestSubtreeExtentIncludesBelowAndNestedBoxes(t *testing.T) {
	nested := &layout.Box{Node: div(), X: 0, Y: 40, W: 10, H: 10,
		Below: []*layout.Box{{Node: div(), X: 90, Y: 0, W: 10, H: 10}}}
	box := &layout.Box{Node: div(), W: 20, H: 20,
		Lines: []*layout.LineBox{{Items: []*layout.InlineItem{{NestedBox: nested}}}}}
	if got, want := subtreeExtent(box), image.Rect(0, 0, 100, 50); got != want {
		t.Errorf("extent = %v, want %v", got, want)
	}
}
