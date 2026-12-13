// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import (
	"testing"

	"github.com/go-webengine/engine/dom"
)

// TestExpandSystemColors checks the token-replacement rules expandSystemColors
// relies on: a bare keyword expands (case-insensitively) to its light-dark()
// text, it does not fire inside a longer identifier or a quoted string
// literal, and text with no system colour keyword at all is returned
// unchanged.
func TestExpandSystemColors(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"plain", "red", "red"},
		{"keyword", "Canvas", systemColors["canvas"]},
		{"case-insensitive", "cAnVaS", systemColors["canvas"]},
		{"in-context", "1px solid LinkText", "1px solid " + systemColors["linktext"]},
		{"not-a-substring-match", "mycanvasthing", "mycanvasthing"},
		{"double-quoted-string", `content: "Mark"`, `content: "Mark"`},
		{"single-quoted-string", `content: 'Mark'`, `content: 'Mark'`},
		{"quoted-grid-areas", `"canvas nav"`, `"canvas nav"`},
		{"two-keywords", "Canvas CanvasText", systemColors["canvas"] + " " + systemColors["canvastext"]},
		{"escaped-quote-in-string", `content: "Mark\"s Canvas"`, `content: "Mark\"s Canvas"`},
	}
	for _, c := range cases {
		if got := expandSystemColors(c.in); got != c.want {
			t.Errorf("%s: expandSystemColors(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

// TestExpandSystemColorsSkipsURLs checks that expandSystemColors never scans
// the inside of a url(...) token: a path component is not CSS identifier
// syntax, so a system-colour-keyword-shaped substring there (mark.png,
// highlight/x.png) must pass through byte-for-byte.
func TestExpandSystemColorsSkipsURLs(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"bare-path", "url(images/mark.png)", "url(images/mark.png)"},
		{"full-url", "url(https://example.com/highlight/x.png)", "url(https://example.com/highlight/x.png)"},
		{"quoted", `url("images/mark.png")`, `url("images/mark.png")`},
		{"mixed-with-keyword", "Canvas url(images/mark.png)", systemColors["canvas"] + " url(images/mark.png)"},
	}
	for _, c := range cases {
		if got := expandSystemColors(c.in); got != c.want {
			t.Errorf("%s: expandSystemColors(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

// TestResolveDeclValueSchemeGatesByProperty checks that system-colour
// expansion in resolveDeclValueScheme fires only for a colour-valued
// property: the reviewer of PR css-colorscheme-and-system-colors found that
// unconditional expansion corrupted a font-family name, a counter() argument,
// and an animation keyword (none of them colour-valued) into a colour
// literal, since each of those bare words happens to also be a system-colour
// keyword.
func TestResolveDeclValueSchemeGatesByProperty(t *testing.T) {
	cases := []struct{ name, prop, in, want string }{
		{"font-family-not-expanded", "font-family", "Field, sans-serif", "Field, sans-serif"},
		{"counter-not-expanded", "content", "counter(mark)", "counter(mark)"},
		{"animation-keyword-not-expanded", "animation", "highlight 1s ease", "highlight 1s ease"},
		{"color-is-expanded", "color", "LinkText", "#0000ee"},
		{"background-image-url-untouched", "background-image", "url(img/mark.png)", "url(img/mark.png)"},
	}
	for _, c := range cases {
		got, ok := resolveDeclValueScheme(c.prop, c.in, nil, false)
		if !ok {
			t.Fatalf("%s: resolution failed", c.name)
		}
		if got != c.want {
			t.Errorf("%s: resolveDeclValueScheme(%q, %q, ...) = %q, want %q", c.name, c.prop, c.in, got, c.want)
		}
	}
}

// TestSystemColorsResolveByScheme exercises a full declaration through
// resolveDeclValueScheme (the same path the cascade uses), checking that a
// system colour keyword resolves to a different literal colour under light
// vs dark, via the same light-dark() machinery an author's own light-dark()
// call uses.
func TestSystemColorsResolveByScheme(t *testing.T) {
	light, ok := resolveDeclValueScheme("color", "Canvas", nil, false)
	if !ok {
		t.Fatal("light resolution failed")
	}
	dark, ok := resolveDeclValueScheme("color", "Canvas", nil, true)
	if !ok {
		t.Fatal("dark resolution failed")
	}
	if light == dark {
		t.Fatalf("Canvas resolved the same (%q) for light and dark", light)
	}
	lc, ok := parseColor(light)
	if !ok {
		t.Fatalf("light value %q did not parse as a colour", light)
	}
	dc, ok := parseColor(dark)
	if !ok {
		t.Fatalf("dark value %q did not parse as a colour", dark)
	}
	if lc != (Color{0xff, 0xff, 0xff, 255}) {
		t.Errorf("Canvas light = %v, want white", lc)
	}
	if dc == lc {
		t.Errorf("Canvas dark = %v, same as light", dc)
	}
}

// TestSystemColorsCascadeEndToEnd checks a system colour keyword reaching a
// real element through the full cascade, under both configured schemes. The
// element opts into both schemes (color-scheme: light dark) so its used
// scheme is exactly the configured preference (UsedDark): without that, an
// element with no color-scheme declared always uses the UA-default light
// scheme regardless of the configured preference, by design.
func TestSystemColorsCascadeEndToEnd(t *testing.T) {
	html := `<html><head><style>html{color-scheme:light dark}</style></head>` +
		`<body><p style="color:LinkText">x</p></body></html>`
	root, err := dom.Parse(html)
	if err != nil {
		t.Fatal(err)
	}
	darkSM := CascadeMedia(root, Media{ColorScheme: "dark"}, nil)
	root2, err := dom.Parse(html)
	if err != nil {
		t.Fatal(err)
	}
	lightSM := CascadeMedia(root2, Media{ColorScheme: "light"}, nil)
	darkP := darkSM[dom.Find(root, "p")]
	lightP := lightSM[dom.Find(root2, "p")]
	if darkP == nil || lightP == nil {
		t.Fatal("no style for <p>")
	}
	if darkP.Color == lightP.Color {
		t.Errorf("LinkText colour = %v for both light and dark", darkP.Color)
	}
}

// TestSystemColorsInsideLightDark covers an author wrapping system colour
// keywords in their own light-dark() call (light-dark(Canvas, CanvasText)) —
// the reviewer of PR css-colorscheme-and-system-colors found expandSystemColors
// runs before resolveLightDark and expands each keyword to its own
// light-dark() expression, so the declaration arrives at resolveLightDark as
// a light-dark() nested inside a light-dark() that must still resolve down to
// a single, parseable colour literal in both schemes.
func TestSystemColorsInsideLightDark(t *testing.T) {
	light, ok := resolveDeclValueScheme("color", "light-dark(Canvas, CanvasText)", nil, false)
	if !ok {
		t.Fatal("light resolution failed")
	}
	dark, ok := resolveDeclValueScheme("color", "light-dark(Canvas, CanvasText)", nil, true)
	if !ok {
		t.Fatal("dark resolution failed")
	}
	lc, ok := parseColor(light)
	if !ok {
		t.Fatalf("light value %q did not parse as a colour", light)
	}
	dc, ok := parseColor(dark)
	if !ok {
		t.Fatalf("dark value %q did not parse as a colour", dark)
	}
	if lc != (Color{0xff, 0xff, 0xff, 255}) {
		t.Errorf("light-dark(Canvas, CanvasText) light = %v, want white (Canvas's light value)", lc)
	}
	if dc != (Color{0xe0, 0xe0, 0xe0, 255}) {
		t.Errorf("light-dark(Canvas, CanvasText) dark = %v, want #e0e0e0 (CanvasText's dark value)", dc)
	}
}

// TestSystemColorsCascadeDoesNotCorruptNonColorProperties is the full-cascade
// regression for the bug the reviewer of PR css-colorscheme-and-system-colors
// found: expandSystemColors used to fire unconditionally on every declaration
// value, so a background-image URL containing "mark" and a font-family named
// "Highlight" both came out corrupted into a colour literal.
func TestSystemColorsCascadeDoesNotCorruptNonColorProperties(t *testing.T) {
	html := `<body><p style="background-image:url(img/mark.png);font-family:Highlight">x</p></body>`
	root, err := dom.Parse(html)
	if err != nil {
		t.Fatal(err)
	}
	sm := CascadeMedia(root, Media{ColorScheme: "light"}, nil)
	p := sm[dom.Find(root, "p")]
	if p == nil {
		t.Fatal("no style for <p>")
	}
	if len(p.BackgroundImages) != 1 || p.BackgroundImages[0].Kind != BgURL || p.BackgroundImages[0].URL != "img/mark.png" {
		t.Errorf("background-image = %+v, want one BgURL img/mark.png", p.BackgroundImages)
	}
	if p.FontFamily.Names != "highlight" {
		t.Errorf("font-family.Names = %q, want %q", p.FontFamily.Names, "highlight")
	}
}
