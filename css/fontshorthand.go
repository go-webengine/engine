// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import "strings"

// expandFont expands the `font` shorthand (CSS Fonts 4 §2.7):
//
//	[ [ <font-style> || <font-variant-css2> || <font-weight> || <font-width-css3> ]?
//	  <font-size> [ / <line-height> ]? <font-family># ]
//
// into the longhands this engine models. The shorthand first resets every
// longhand it covers, so style, weight and line-height are always emitted
// (normal when the value omits them), and so are font-variant-numeric and
// font-feature-settings, which the shorthand can only reset, never set.
// small-caps and the font-width keywords are accepted and dropped, the engine
// having no model for them. The font-size and the
// font-family list are required: a value without both is invalid and expands
// to nothing, as does a system-font keyword (caption, menu, …) and anything
// holding var(), whose value is only known at cascade time.
//
// A CSS-wide keyword (inherit/initial/unset/revert/revert-layer) is NOT such a
// value: it expands to that keyword on every longhand the shorthand covers, per
// CSS Cascade 3 §7.4 — see the block below.
func expandFont(val string, important bool) []Declaration {
	lv := strings.TrimSpace(strings.ToLower(val))
	if strings.Contains(lv, "var(") {
		return nil
	}
	// A CSS-wide keyword is a valid `font` value and means "apply this keyword to
	// every longhand the shorthand covers" (CSS Cascade 3 §7.4: a shorthand
	// carrying a CSS-wide keyword sets all of its longhands to it). It must be
	// expanded into per-longhand declarations rather than dropped, because each
	// longhand resolves the keyword differently — `inherit` copies the parent's
	// computed value, `initial` resets, `unset` picks inherit-vs-initial by the
	// longhand's own inheriting-ness.
	//
	// Dropping it was a real, visible defect on the official DSH frontend
	// (task-216): `<kbd>` gets the UA default `font-family: monospace` (css/ua.go),
	// and every author rule that wants the interface font back writes exactly
	// `font: inherit` (the shortcut chip's own `._key_{…;font:inherit}`). The
	// whole declaration expanded to nothing, so the keys rendered in the
	// monospace fallback — measured 28.80px for "Ctrl" against the official
	// 18.58px, i.e. +10px on every single key cap, enough to shift the entire
	// Ctrl+Alt+N chip 13px left and widen it by the same amount.
	if isCSSWideKeyword(lv) {
		out := make([]Declaration, 0, 5)
		for _, prop := range []string{"font-style", "font-weight", "font-size", "line-height", "font-family"} {
			out = append(out, Declaration{Property: prop, Value: lv, Important: important})
		}
		return out
	}
	toks := splitTopLevel(val)
	style, weight := "normal", "normal"
	i := 0
scan:
	for ; i < len(toks); i++ {
		t := strings.ToLower(toks[i])
		switch {
		case t == "normal", t == "small-caps", fontWidthKeyword(t):
		case t == "italic" || t == "oblique":
			style = t
			// oblique takes an optional angle: `oblique 10deg`.
			if i+1 < len(toks) && strings.HasSuffix(strings.ToLower(toks[i+1]), "deg") {
				i++
			}
		case t == "bold" || t == "bolder" || t == "lighter":
			weight = t
		case isFontWeightNumber(t):
			weight = t
		default:
			break scan
		}
	}
	if i >= len(toks) { // no font-size
		return nil
	}
	sz, lh := toks[i], "normal"
	if k := strings.IndexByte(sz, '/'); k >= 0 {
		sz, lh = sz[:k], sz[k+1:]
		if lh == "" { // `32px/ 1.5`
			if i+1 >= len(toks) {
				return nil
			}
			i++
			lh = toks[i]
		}
	} else if i+1 < len(toks) && strings.HasPrefix(toks[i+1], "/") {
		i++
		lh = toks[i][1:]
		if lh == "" { // `32px / 1.5`
			if i+1 >= len(toks) {
				return nil
			}
			i++
			lh = toks[i]
		}
	}
	family := strings.TrimSpace(strings.Join(toks[i+1:], " "))
	if sz == "" || lh == "" || family == "" {
		return nil
	}
	return []Declaration{
		{Property: "font-style", Value: style, Important: important},
		{Property: "font-weight", Value: weight, Important: important},
		{Property: "font-size", Value: sz, Important: important},
		{Property: "line-height", Value: lh, Important: important},
		{Property: "font-family", Value: family, Important: important},
		{Property: "font-variant-numeric", Value: "normal", Important: important},
		{Property: "font-feature-settings", Value: "normal", Important: important},
	}
}

// fontWidthKeyword reports a <font-width-css3> keyword (font-stretch values).
func fontWidthKeyword(t string) bool {
	switch t {
	case "ultra-condensed", "extra-condensed", "condensed", "semi-condensed",
		"semi-expanded", "expanded", "extra-expanded", "ultra-expanded":
		return true
	}
	return false
}

// isFontWeightNumber reports a bare number 1..1000: a size always has a unit,
// so before the size a unitless number is the weight.
func isFontWeightNumber(t string) bool {
	n, ok := atoiPositive(t)
	return ok && n >= 1 && n <= 1000
}

// isCSSWideKeyword reports whether v is one of CSS's five CSS-wide keywords
// (CSS Cascade 3 §7.3), which any property — and any shorthand, applying it to
// every longhand it covers — accepts as a whole value.
func isCSSWideKeyword(v string) bool {
	switch strings.TrimSpace(strings.ToLower(v)) {
	case "inherit", "initial", "unset", "revert", "revert-layer":
		return true
	}
	return false
}
