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
	}
	for _, c := range cases {
		if got := expandSystemColors(c.in); got != c.want {
			t.Errorf("%s: expandSystemColors(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

// TestSystemColorsResolveByScheme exercises a full declaration through
// resolveDeclValueScheme (the same path the cascade uses), checking that a
// system colour keyword resolves to a different literal colour under light
// vs dark, via the same light-dark() machinery an author's own light-dark()
// call uses.
func TestSystemColorsResolveByScheme(t *testing.T) {
	light, ok := resolveDeclValueScheme("Canvas", nil, false)
	if !ok {
		t.Fatal("light resolution failed")
	}
	dark, ok := resolveDeclValueScheme("Canvas", nil, true)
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
