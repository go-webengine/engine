// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import (
	"slices"
	"strings"
	"testing"
)

// The `font` shorthand (CSS Fonts 4 §2.7) expands to the longhands it covers,
// resetting style, weight and line-height when it omits them
// (go-webengine/engine#404).
func TestFontShorthandExpansion(t *testing.T) {
	for _, tc := range []struct {
		in                                 string
		style, weight, size, lineH, family string
	}{
		{`32px V, serif`, "normal", "normal", "32px", "normal", "V, serif"},
		{`32px/40px V,serif`, "normal", "normal", "32px", "40px", "V,serif"},
		{`italic bold 12px/1.5 "Open Sans", sans-serif`, "italic", "bold", "12px", "1.5", `"Open Sans", sans-serif`},
		{`700 small-caps condensed 1em Georgia`, "normal", "700", "1em", "normal", "Georgia"},
		{`oblique 10deg lighter 14px Arial`, "oblique", "lighter", "14px", "normal", "Arial"},
		{`normal normal 16px Arial`, "normal", "normal", "16px", "normal", "Arial"},
		{`20px /1.2 Arial`, "normal", "normal", "20px", "1.2", "Arial"},
		{`20px / 1.2 Arial`, "normal", "normal", "20px", "1.2", "Arial"},
		{`20px/ 1.2 Arial`, "normal", "normal", "20px", "1.2", "Arial"},
		{`calc(10px + 2px) Arial`, "normal", "normal", "calc(10px + 2px)", "normal", "Arial"},
	} {
		got := ParseDeclarations("font:" + tc.in)
		want := []Declaration{
			{Property: "font-style", Value: tc.style}, {Property: "font-weight", Value: tc.weight},
			{Property: "font-size", Value: tc.size}, {Property: "line-height", Value: tc.lineH},
			{Property: "font-family", Value: tc.family},
			{Property: "font-variant-numeric", Value: "normal"},
			{Property: "font-feature-settings", Value: "normal"},
		}
		if len(got) != len(want) {
			t.Errorf("%q -> %v", tc.in, got)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%q: %v, want %v", tc.in, got[i], want[i])
			}
		}
	}
	d := ParseDeclarations("font:14px Arial !important")
	if len(d) != 7 {
		t.Errorf("font:14px Arial !important -> %v", d)
	}
	for _, decl := range d {
		if !decl.Important {
			t.Errorf("!important lost on %v", decl)
		}
	}
	// Invalid or unresolvable at parse time: nothing, as before.
	//
	// `inherit` is deliberately NOT in this list any more. It used to be, on the
	// theory that a CSS-wide keyword is unparsable here — it is not: CSS Cascade 3
	// §7.4 says a shorthand given a CSS-wide keyword sets ALL of its longhands to
	// that keyword, so the correct expansion is five `inherit` declarations, not
	// nothing. Dropping it silently was a real, visible defect (task-216): the
	// official DSH frontend's shortcut key caps are `<kbd>` elements whose UA
	// default is `font-family:monospace`, and the author's only way back is
	// exactly `font: inherit` — so every key measured in the monospace fallback.
	for _, bad := range []string{`bold Arial`, `12px`, `12px/`, `12px /`, `12px/1.5`, `var(--f)`, `italic`} {
		if d := ParseDeclarations("font:" + bad); len(d) != 0 {
			t.Errorf("%q expanded to %v", bad, d)
		}
	}
}

// A CSS-wide keyword on the `font` shorthand reaches EVERY longhand it covers
// (CSS Cascade 3 §7.4) — see the block above for the real page this broke.
func TestFontShorthandCSSWideKeyword(t *testing.T) {
	for _, kw := range []string{"inherit", "initial", "unset", "revert", "revert-layer"} {
		got := ParseDeclarations("font:" + kw)
		want := []Declaration{
			{Property: "font-style", Value: kw}, {Property: "font-weight", Value: kw},
			{Property: "font-size", Value: kw}, {Property: "line-height", Value: kw},
			{Property: "font-family", Value: kw},
		}
		if len(got) != len(want) {
			t.Errorf("font:%s -> %v, want 5 longhands", kw, got)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("font:%s: %v, want %v", kw, got[i], want[i])
			}
		}
	}
	// !important survives the keyword expansion too.
	if d := ParseDeclarations("font:inherit !important"); len(d) != 5 || !d[0].Important || !d[4].Important {
		t.Errorf("!important lost on font:inherit: %v", d)
	}
}

// End to end: the shorthand reaches the computed style, family included, and a
// later longhand still wins over it.
func TestFontShorthandCascade(t *testing.T) {
	p := styleOf(t, `<html><head><style>p{font:italic 700 32px/48px Foo,serif}</style></head><body><p>a</p></body></html>`, "p")
	if p.FontSize != 32 || p.FontWeight != 700 || !p.Italic || !strings.Contains(p.FontFamily.Names, "foo") {
		t.Errorf("p: size %v weight %d italic %v family %q", p.FontSize, p.FontWeight, p.Italic, p.FontFamily.Names)
	}
	q := styleOf(t, `<html><head><style>q{font:32px Foo; font-size:20px}</style></head><body><q>b</q></body></html>`, "q")
	if q.FontSize != 20 || q.FontFamily.Names != "foo" {
		t.Errorf("q: size %v family %q", q.FontSize, q.FontFamily.Names)
	}
}

// font-variant-numeric and font-feature-settings inherit, and the shorthand
// resets both (CSS Fonts 4 §2.7, "Reset Implicitly") whether the value came
// from the parent or from an earlier declaration of the same rule; a longhand
// written after the shorthand still applies.
func TestFontShorthandResetsFontFeatures(t *testing.T) {
	const page = `<html><head><style>
		div{font-variant-numeric:tabular-nums;font-feature-settings:"ss01"}
		%s
	</style></head><body><div><p>1</p></div></body></html>`
	for _, tc := range []struct {
		rule string
		want []string
	}{
		{``, []string{"tnum", "ss01"}},
		{`p{font:16px serif}`, nil},
		{`p{font-variant-numeric:ordinal;font-feature-settings:"ss02";font:16px serif}`, nil},
		{`p{font:16px serif;font-variant-numeric:ordinal;font-feature-settings:"ss02"}`, []string{"ordn", "ss02"}},
		{`p{font:16px}`, []string{"tnum", "ss01"}}, // invalid shorthand: resets nothing
	} {
		p := styleOf(t, strings.Replace(page, "%s", tc.rule, 1), "p")
		if got := p.ActiveFontFeatures(); !slices.Equal(got, tc.want) {
			t.Errorf("%q: features %v, want %v", tc.rule, got, tc.want)
		}
	}
}
