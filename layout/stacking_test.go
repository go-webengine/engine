package layout

import (
	"slices"
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// listedUnder returns the box whose Below holds a negative z-index box, and
// checks that the listed box stayed a child of the root.
func listedUnder(t *testing.T, root *Box) *Box {
	t.Helper()
	var owner *Box
	var walk func(*Box)
	walk = func(b *Box) {
		for _, under := range b.Below {
			owner = b
			if !under.PaintsBelowContent() || !slices.Contains(root.Children, under) {
				t.Error("a listed box must be marked and stay a child of the root")
			}
		}
		for _, ch := range b.Children {
			walk(ch)
		}
	}
	walk(root)
	return owner
}

// An ancestor with no style of its own is looked past, not taken for the end of
// the chain: a rotated box above it still captures the paint.
func TestPaintOrderLooksPastAnUnstyledAncestor(t *testing.T) {
	outer := &dom.Node{Type: dom.Element, Tag: "div"}
	unstyled := &dom.Node{Type: dom.Element, Tag: "div", Parent: outer}
	inner := &dom.Node{Type: dom.Element, Tag: "div", Parent: unstyled}
	for deg, want := range map[float64]bool{0: false, 45: true} {
		l := &layouter{sm: css.StyleMap{outer: {ZIndexAuto: true, RotateDeg: deg}}}
		if got := l.paintOrderUnsafe(inner); got != want {
			t.Errorf("under a box rotated by %v degrees: unsafe = %v, want %v", deg, got, want)
		}
	}
}

// A negative z-index box is painted by its stacking context's box: body's when
// <html> paints no background of its own, else the root box.
func TestNegativeZIndexFiledUnderStackingContext(t *testing.T) {
	const under = `<div id="u" style="position:absolute;z-index:-1;width:10px;height:10px"></div>`
	for _, tc := range []struct{ name, src, parent string }{
		{"propagated body background", `<body>x` + under + `</body>`, "body"},
		{"html background", `<html style="background:#0f0"><body>x` + under + `</body></html>`, "html"},
		{"sticky ancestor, through a plain box", `<body><div id="c" style="position:sticky"><div>x` + under + `</div></div></body>`, "div"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := listedUnder(t, layoutHTML(t, tc.src, 200))
			if parent == nil || parent.Node.Tag != tc.parent {
				t.Fatalf("filed under %v, want <%s>", parent, tc.parent)
			}
		})
	}
	// A flex or grid item with a z-index establishes a context; a box whose
	// context is a plain inline element has nowhere to be filed.
	for _, tc := range []struct {
		name, src string
		filed     bool
	}{
		{"flex item", `<body><div style="display:flex"><div style="z-index:0">x` + under + `</div></div></body>`, true},
		{"grid item", `<body><div style="display:grid"><div style="z-index:0">x` + under + `</div></div></body>`, true},
		{"block child with z-index", `<body><div><div style="z-index:0">x` + under + `</div></div></body>`, true},
		{"inline context", `<body><span style="position:relative;z-index:0">x` + under + `</span></body>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var parent string
			if owner := listedUnder(t, layoutHTML(t, tc.src, 200)); owner != nil {
				parent = owner.Node.Tag
			}
			want := ""
			if tc.filed {
				want = "div"
				if tc.name == "block child with z-index" {
					want = "body"
				}
			}
			if parent != want {
				t.Errorf("filed under %q, want %q", parent, want)
			}
		})
	}
	var none *Box
	if none.PaintsBelowContent() {
		t.Error("a nil box paints nowhere")
	}
}

// Under a rotate or scale, or below a clip that is not the context's own, the
// box keeps painting on top: moving it could lose pixels.
func TestNegativeZIndexKeptOnTopWhenMovingCouldCrop(t *testing.T) {
	const under = `<div style="position:absolute;z-index:-1;width:10px;height:10px"></div>`
	wrap := func(outer, inner string) string {
		return `<body><div style="` + outer + `"><div style="` + inner + `">x` + under + `</div></div></body>`
	}
	for _, tc := range []struct {
		name, src string
		listed    bool
	}{
		{"rotated context", wrap("", "transform:rotate(1deg)"), false},
		{"scaled ancestor", wrap("transform:scale(.5)", "opacity:.5"), false},
		{"clip-x above the context", wrap("overflow-x:hidden", "opacity:.5"), false},
		{"clip-y above the context", wrap("overflow-y:clip", "opacity:.5"), false},
		{"clip on the context itself", wrap("", "opacity:.5;overflow:hidden"), true},
		{"clip inside the context", wrap("opacity:.5", "overflow:hidden"), true},
		{"body clip", `<body style="overflow:hidden"><div style="opacity:.5">` + under + `</div></body>`, true},
		{"body clip, percent height", `<body style="overflow:hidden;height:100%"><div style="opacity:.5">` + under + `</div></body>`, true},
		{"body clip, definite height", `<body style="overflow:hidden;height:50px"><div style="opacity:.5">` + under + `</div></body>`, false},
		{"body clip, nowrap", `<body style="overflow:hidden;white-space:nowrap"><div style="opacity:.5">` + under + `</div></body>`, false},
		{"html clip, definite height", `<html style="overflow:hidden;height:50px"><body><div style="opacity:.5">` + under + `</div></body></html>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := listedUnder(t, layoutHTML(t, tc.src, 200)) != nil; got != tc.listed {
				t.Errorf("listed = %v, want %v", got, tc.listed)
			}
		})
	}
}

func TestCreatesStackingContext(t *testing.T) {
	auto := func(f func(*css.Style)) *css.Style {
		st := &css.Style{ZIndexAuto: true}
		f(st)
		return st
	}
	for name, st := range map[string]*css.Style{
		"fixed":           auto(func(s *css.Style) { s.Position = css.PositionFixed }),
		"sticky":          auto(func(s *css.Style) { s.Position = css.PositionSticky }),
		"relative z":      {Position: css.PositionRelative},
		"opacity":         auto(func(s *css.Style) { s.HasOpacity, s.Opacity = true, 0.5 }),
		"filter":          auto(func(s *css.Style) { s.Filters = make([]css.Filter, 1) }),
		"backdrop-filter": auto(func(s *css.Style) { s.BackdropFilters = make([]css.Filter, 1) }),
		"translate":       auto(func(s *css.Style) { s.TranslateY = css.Length{Px: 1} }),
		"rotate":          auto(func(s *css.Style) { s.RotateDeg = 1 }),
		"scale":           auto(func(s *css.Style) { s.HasScale = true }),
		"mask":            auto(func(s *css.Style) { s.MaskImage = "m" }),
		"clip-path":       auto(func(s *css.Style) { s.ClipPath = "polygon()" }),
		"transform":       auto(func(s *css.Style) { s.HasTransform = true }),
		"isolation":       auto(func(s *css.Style) { s.Isolate = true }),
		"will-change":     auto(func(s *css.Style) { s.WillChangeContext = true }),
	} {
		if !createsStackingContext(st) {
			t.Errorf("%s: no stacking context", name)
		}
	}
	for name, st := range map[string]*css.Style{
		"none":          nil,
		"plain":         auto(func(*css.Style) {}),
		"relative auto": auto(func(s *css.Style) { s.Position = css.PositionRelative }),
		"static z":      {ZIndex: 3},
		"opaque":        auto(func(s *css.Style) { s.HasOpacity, s.Opacity = true, 1 }),
	} {
		if createsStackingContext(st) {
			t.Errorf("%s: a stacking context", name)
		}
	}
}
