// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import (
	"strings"
	"testing"
)

func TestParseStylesheetSupportsColorMix(t *testing.T) {
	// Tailwind probes Lab, then uses Oklab for the actual alpha colour.
	const sheet = `
	#s { background-color: #000 }
	@supports (color:color-mix(in lab,red,red)) {
		#s { background-color: color-mix(in oklab,#000 5%,transparent) }
	}
	@supports not (color:color-mix(in lab,red,red)) {
		#s { background-color: red }
	}`
	got := declValues(ParseStylesheetVW(sheet, 340))["background-color"]
	if got != "color-mix(in oklab,#000 5%,transparent)" {
		t.Errorf("background-color = %q, want the alpha colour", got)
	}
}

func TestSupportsCondition(t *testing.T) {
	const mix = "(color: color-mix(in oklab, rgb(1 2 3), blue))"
	const unknown = "(display: grid)"
	for _, tc := range []struct {
		cond string
		want bool
	}{
		{mix, true},
		{"( COLOR : COLOR-MIX(in SRGB, red, blue) )", true},
		{"(color: color-mix(in lch, red, blue))", false},
		{"(color: color-mix(in lab, red 120%, blue))", false},
		{"(color: color-mix(in lab, red, blue) junk)", false},
		{"(color: light-dark(tan, color-mix(in lab, blue, red)))", true},
		{"(color: CanvasText)", true},
		{"(color: light-dark(red, bogus))", false},
		{"(color: light-dark(bogus, red))", false},
		{"(color: light-dark(red))", false},
		{mix + " and (color: light-dark(red, blue)) and (color: #fff)", true},
		{mix + " and " + unknown, false},
		{unknown + " or " + mix, true},
		{mix + " or " + unknown, true},
		{`selector([title=")"]) or ` + mix, true},
		{"not " + mix, false},
		{"not (" + mix + " and " + unknown + ")", true},
		{"(" + mix + " or " + unknown + ") and (not " + unknown + ")", true},
		{mix + " or " + unknown + " and " + mix, false},
		{mix + " or not " + unknown, false},
		{"not " + unknown + " and " + mix, false},
		{mix + " or", false},
		{mix + " junk", false},
		{mix + " or (", false},
		{mix + " or 123(x)", false},
		{unknown + " or\r\n" + mix, true},
		{"not\f" + unknown, true},
		{"not", false},
		{strings.Repeat("(", 300) + mix + strings.Repeat(")", 300), false},
	} {
		if got := supportsConditionHolds(tc.cond); got != tc.want {
			t.Errorf("@supports %s = %v, want %v", tc.cond, got, tc.want)
		}
	}
}
