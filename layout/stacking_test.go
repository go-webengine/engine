package layout

import (
	"testing"

	"github.com/go-webengine/engine/css"
)

// A negative z-index box is filed first under its stacking context's box:
// body's when <html> paints no background of its own, else the root box.
func TestNegativeZIndexFiledUnderStackingContext(t *testing.T) {
	const under = `<div id="u" style="position:absolute;z-index:-1;width:10px;height:10px"></div>`
	for _, tc := range []struct{ name, src, parent string }{
		{"propagated body background", `<body>x` + under + `</body>`, "body"},
		{"html background", `<html style="background:#0f0"><body>x` + under + `</body></html>`, "html"},
		{"sticky ancestor, through a plain box", `<body><div id="c" style="position:sticky"><div>x` + under + `</div></div></body>`, "div"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var parent *Box
			var walk func(*Box)
			walk = func(b *Box) {
				for _, ch := range b.Children {
					if ch.PaintsBelowContent() {
						parent = b
						if b.Children[0] != ch {
							t.Error("not the first child")
						}
					}
					walk(ch)
				}
			}
			walk(layoutHTML(t, tc.src, 200))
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
			var walk func(*Box)
			walk = func(b *Box) {
				for _, ch := range b.Children {
					if ch.PaintsBelowContent() {
						parent = b.Node.Tag
					}
					walk(ch)
				}
			}
			walk(layoutHTML(t, tc.src, 200))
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
