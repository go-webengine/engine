// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package paint

import (
	"math"
	"os"
	"testing"

	"github.com/go-webengine/engine/css"
)

// ebGaramondFamily registers the real EB Garamond static regular font (Google
// Fonts, SIL Open Font License 1.1 — see testdata/ebgaramond-LICENSE.txt)
// fetched live from fonts.gstatic.com: the exact file behind the real-world
// report that started this feature (a page setting font-variant-numeric:
// lining-nums on an EB Garamond heading and seeing no effect, because the
// engine never read the property at all — see css/parse.go's
// "font-variant-numeric"/"font-feature-settings" cases and
// css.Style.ActiveFontFeatures). This specific font file's GSUB table has no
// "lnum"/"onum" (lining-nums/oldstyle-nums — the figures the original report
// was about), but does have "pnum" (proportional-nums) and "tnum"
// (tabular-nums), each with its own glyphs and advance widths distinct from
// the font's default digits, which is what this test proves end to end: the
// CSS parsing and the Shape plumbing are generic OpenType feature-tag
// plumbing, so lining-nums/oldstyle-nums work the same way once a font that
// defines those two tags is used.
func ebGaramondFamily(t *testing.T) (*Fonts, css.FontFamily) {
	t.Helper()
	data, err := os.ReadFile("testdata/ebgaramond-regular.ttf")
	if err != nil {
		t.Fatal(err) // committed with the tests: missing is a broken checkout, not a skip
	}
	f := NewFonts()
	if err := f.Register("EB Garamond Test", 400, false, data); err != nil {
		t.Fatalf("Register: %v", err)
	}
	// Register lowercases the family name it stores under; a FontFamily
	// built by hand (unlike one css/parse.go produces from a real
	// declaration) must already be lowercase to resolve to it — see
	// materialIconsFamily's own comment on the same trap.
	return f, css.FontFamily{Names: "eb garamond test", Generic: css.GenericSerif}
}

// TestFontVariantNumericChangesMeasuredWidth is the layout-facing half of the
// fix: before font-variant-numeric/font-feature-settings were plumbed through
// css.Style.ActiveFontFeatures into every paint/layout Measure call site,
// Measure always shaped with only requiredLigatureFeature, so a style
// requesting "pnum" (proportional-nums) measured the exact same width as the
// unstyled default — silently wrong whenever the feature's glyphs have a
// different advance than the plain digit, which this engine's own fontcheck
// found EB Garamond's "pnum" does.
func TestFontVariantNumericChangesMeasuredWidth(t *testing.T) {
	f, fam := ebGaramondFamily(t)
	plain := f.Measure("11", fam, 48, 400, false)
	pnum := f.Measure("11", fam, 48, 400, false, "pnum")
	if pnum == plain {
		t.Fatalf(`Measure("11", ..., "pnum") = %v, want different from the unstyled default %v (EB Garamond's "pnum" digits are narrower)`, pnum, plain)
	}
	// tabular-nums ("tnum") is this font's default digit width, so it must
	// measure identically to plain — proving the feature list actually
	// reaches Shape rather than every features... argument silently
	// widening/narrowing text regardless of which tag was requested.
	tnum := f.Measure("11", fam, 48, 400, false, "tnum")
	if tnum != plain {
		t.Errorf(`Measure("11", ..., "tnum") = %v, want equal to the unstyled default %v (EB Garamond's "tnum" glyphs are its default digits)`, tnum, plain)
	}
}

// TestStyleActiveFontFeaturesDrivesMeasure exercises the exact path a real
// page takes: a Style with font-variant-numeric: proportional-nums parsed by
// css/parse.go (see TestParseFontVariantNumeric in css/parse_test.go for the
// parsing side) produces the same tag list Measure must be called with for
// layout and paint to agree on width — this is that agreement, checked
// against the real font rather than a fake Measurer.
func TestStyleActiveFontFeaturesDrivesMeasure(t *testing.T) {
	f, fam := ebGaramondFamily(t)
	st := &css.Style{FontFamily: fam, FontSize: 48, FontWeight: 400, FontVariantNumeric: []string{"pnum"}}
	got := f.Measure("11", fam, st.FontSize, st.FontWeight, st.Italic, st.ActiveFontFeatures()...)
	want := f.Measure("11", fam, 48, 400, false, "pnum")
	if got != want {
		t.Errorf("Measure via st.ActiveFontFeatures() = %v, want %v (same as passing the tag directly)", got, want)
	}
	plain := f.Measure("11", fam, 48, 400, false)
	if got == plain {
		t.Errorf("Measure via st.ActiveFontFeatures() = %v, want different from the plain default %v", got, plain)
	}
}

// TestPaintAdvancesAsMeasuredWithFontFeatures is the painting half: the pen
// drawTextAt returns must have moved by exactly the width layout reserved with
// Measure. Shaping with the features on one side only would leave the text
// overlapping what follows it, or a gap after it.
func TestPaintAdvancesAsMeasuredWithFontFeatures(t *testing.T) {
	f, fam := ebGaramondFamily(t)
	const x = 4.0
	advance := func(tags ...string) float64 {
		t.Helper()
		dst := white(120, 80)
		st := &css.Style{FontFamily: fam, FontSize: 48, FontWeight: 400, Color: css.Color{A: 255}, FontVariantNumeric: tags}
		got := drawTextAt(dst, newTestPainter(dst), f, st, "11", x, 60, st.Color, dst.Bounds()) - x
		want := f.Measure("11", fam, 48, 400, false, st.ActiveFontFeatures()...)
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("%v: drawTextAt advanced by %v, Measure says %v", tags, got, want)
		}
		return got
	}
	if plain, pnum := advance(), advance("pnum"); plain == pnum {
		t.Errorf(`drawTextAt advanced by %v with and without "pnum", want different widths`, plain)
	}
}

// TestFontFeatureSettingsOverridesFontVariantNumeric covers CSS Fonts 4 §7.2:
// font-feature-settings applies after font-variant-numeric and wins on
// conflict, so an explicit "pnum" 0 turns proportional-nums back off even
// though font-variant-numeric asked for it.
func TestFontFeatureSettingsOverridesFontVariantNumeric(t *testing.T) {
	st := &css.Style{
		FontVariantNumeric:  []string{"pnum"},
		FontFeatureSettings: []css.FontFeature{{Tag: "pnum", On: false}},
	}
	got := st.ActiveFontFeatures()
	for _, tag := range got {
		if tag == "pnum" {
			t.Fatalf(`ActiveFontFeatures() = %v, still contains "pnum" which font-feature-settings explicitly turned off`, got)
		}
	}
}
