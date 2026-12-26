package engine

import "testing"

// A negative z-index box paints above the background of its stacking context
// and below that context's in-flow content (CSS 2.1 Appendix E), whatever
// establishes the context. The first case is hextra's sticky navbar, whose
// blurred white backdrop is a z-index:-1 absolute box.
func TestNegativeZIndexStaysInItsStackingContext(t *testing.T) {
	const under = `<div style="position:absolute;z-index:-1;top:0;left:0;width:100%;height:40px;background:#f00"></div>`
	const over = `<div style="width:40px;height:40px;background:#00f"></div>`
	for _, tc := range []struct{ name, context string }{
		{"root", ``},
		{"sticky", `position:sticky;top:0;z-index:20`},
		{"fixed", `position:fixed;top:0;left:0;width:200px`},
		{"relative z-index", `position:relative;z-index:0`},
		{"opacity", `opacity:0.99`},
		{"transform", `transform:translate(1px,0)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := New()
			e.DisableJS = true
			img := paintHTML(t, e, `<body style="margin:0;background:#fff"><div style="`+tc.context+`">`+
				`<span></span>`+under+over+`</div></body>`)
			if c := img.RGBAAt(20, 20); c.B < 200 || c.R > 50 {
				t.Errorf("in-flow content = %v, want blue over the z-index:-1 box", c)
			}
			if c := img.RGBAAt(100, 20); c.R < 200 || c.B > 50 {
				t.Errorf("beside the content = %v, want the red z-index:-1 box", c)
			}
		})
	}
}

// With a background on <html>, <body>'s own is an ordinary block background
// and covers the root context's negative boxes.
func TestNegativeZIndexUnderBodyWhenHTMLPaintsCanvas(t *testing.T) {
	e := New()
	e.DisableJS = true
	img := paintHTML(t, e, `<html style="background:#0f0"><body style="margin:0;background:#00f;height:40px">`+
		`<div style="position:absolute;z-index:-1;top:0;left:0;width:40px;height:40px;background:#f00"></div></body></html>`)
	if c := img.RGBAAt(20, 20); c.B < 200 || c.R > 50 {
		t.Errorf("over the body background = %v, want blue", c)
	}
}

// A negative z-index box stays above its stacking context's own background.
func TestNegativeZIndexAboveContextBackground(t *testing.T) {
	e := New()
	e.DisableJS = true
	img := paintHTML(t, e, `<body style="margin:0"><div style="position:relative;z-index:1;background:#0f0;height:40px">`+
		`<div style="position:absolute;z-index:-1;top:0;left:0;width:40px;height:40px;background:#f00"></div></div></body>`)
	if c := img.RGBAAt(20, 20); c.R < 200 || c.G > 50 {
		t.Errorf("over the context background = %v, want red", c)
	}
}
