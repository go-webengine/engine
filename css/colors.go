// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import "strings"

// namedColors is the small set of CSS named colours Phase 0 recognises. It is
// intentionally not the full X11 list — just the ones common in real pages and
// in the user-agent stylesheet.
var namedColors = map[string]Color{
	"black":       {0, 0, 0, 255},
	"white":       {255, 255, 255, 255},
	"red":         {255, 0, 0, 255},
	"green":       {0, 128, 0, 255},
	"lime":        {0, 255, 0, 255},
	"blue":        {0, 0, 255, 255},
	"navy":        {0, 0, 128, 255},
	"yellow":      {255, 255, 0, 255},
	"orange":      {255, 165, 0, 255},
	"purple":      {128, 0, 128, 255},
	"gray":        {128, 128, 128, 255},
	"grey":        {128, 128, 128, 255},
	"silver":      {192, 192, 192, 255},
	"maroon":      {128, 0, 0, 255},
	"teal":        {0, 128, 128, 255},
	"olive":       {128, 128, 0, 255},
	"aqua":        {0, 255, 255, 255},
	"cyan":        {0, 255, 255, 255},
	"fuchsia":     {255, 0, 255, 255},
	"magenta":     {255, 0, 255, 255},
	"lightgray":   {211, 211, 211, 255},
	"lightgrey":   {211, 211, 211, 255},
	"darkgray":    {169, 169, 169, 255},
	"darkgrey":    {169, 169, 169, 255},
	"whitesmoke":  {245, 245, 245, 255},
	"lightblue":   {173, 216, 230, 255},
	"steelblue":   {70, 130, 180, 255},
	"dodgerblue":  {30, 144, 255, 255},
	"royalblue":   {65, 105, 225, 255},
	"darkblue":    {0, 0, 139, 255},
	"lightyellow": {255, 255, 224, 255},
	"tan":         {210, 180, 140, 255},
	"gold":        {255, 215, 0, 255},
	"crimson":     {220, 20, 60, 255},
	"darkgreen":   {0, 100, 0, 255},
	"forestgreen": {34, 139, 34, 255},
}

// systemColors maps each CSS system colour keyword (CSS Color 4 §6.2) to a
// light-dark() expression giving this engine's chosen light/dark defaults.
// The spec leaves the actual RGB values implementation-defined ("UAs should
// use the operating system's colors, if possible" — CSS Color 4 §6.2; MDN's
// <system-color> reference page repeats this); these follow Chromium's
// default light-scheme UI colours (DevTools "Rendering > Emulate CSS
// prefers-color-scheme: light") and its dark-scheme counterparts, since the
// render reference for this engine is headless Chromium.
var systemColors = map[string]string{
	"accentcolor":      "light-dark(#0b57d0, #8ab4f8)",
	"accentcolortext":  "light-dark(#ffffff, #002e6a)",
	"activetext":       "light-dark(#ee0000, #ff6161)",
	"buttonborder":     "light-dark(#767676, #858585)",
	"buttonface":       "light-dark(#f0f0f0, #3b3b3b)",
	"buttontext":       "light-dark(#000000, #ffffff)",
	"canvas":           "light-dark(#ffffff, #121212)",
	"canvastext":       "light-dark(#000000, #e0e0e0)",
	"field":            "light-dark(#ffffff, #1e1e1e)",
	"fieldtext":        "light-dark(#000000, #ffffff)",
	"graytext":         "light-dark(#6d6d6d, #a0a0a0)",
	"highlight":        "light-dark(#b4d7ff, #2f5faa)",
	"highlighttext":    "light-dark(#000000, #ffffff)",
	"linktext":         "light-dark(#0000ee, #8ab4f8)",
	"mark":             "light-dark(#ffff00, #806600)",
	"marktext":         "light-dark(#000000, #ffffff)",
	"selecteditem":     "light-dark(#0060df, #0a60ff)",
	"selecteditemtext": "light-dark(#ffffff, #ffffff)",
	"visitedtext":      "light-dark(#551a8b, #c58af9)",
}

// colorValuedProperties is the set of CSS property names (css/parse.go's own
// apply switch) whose value can carry a <color> — including a system colour
// keyword — as opposed to a bare identifier that means something else
// entirely (font-family: Field, counter(mark), list-style-type: disc, an
// animation or grid-area name): expandSystemColors must never fire for the
// latter, since a bare word there is never a colour. background/background-
// image are included for their gradient colour stops, not because every one
// of their tokens is a colour.
var colorValuedProperties = map[string]bool{
	"color":                   true,
	"fill":                    true,
	"stroke":                  true,
	"background-color":        true,
	"background":              true,
	"background-image":        true,
	"box-shadow":              true,
	"filter":                  true,
	"backdrop-filter":         true,
	"-webkit-backdrop-filter": true,
	"border":                  true,
	"border-top":              true,
	"border-right":            true,
	"border-bottom":           true,
	"border-left":             true,
	"border-color":            true,
}

// isColorValuedProperty reports whether prop is one of colorValuedProperties.
func isColorValuedProperty(prop string) bool {
	return colorValuedProperties[prop]
}

// expandSystemColors replaces every CSS system colour keyword (see
// systemColors) appearing in value with its light-dark() expansion, so the
// same resolveLightDark pass that already resolves an author's own
// light-dark() call also resolves these — no separate colour-scheme-aware
// path is needed for parseColor's many call sites. Scanning tracks single-
// and double-quoted string literals so a keyword spelled inside one (e.g.
// content: "Mark", grid-template-areas "canvas nav") is left untouched, and
// likewise skips the entire parenthesised span of a url(...) token (quoted or
// not) verbatim, since an unquoted url's path component is not CSS identifier
// syntax at all and must never be scanned for keywords (e.g.
// url(images/mark.png) is a path, not the word "mark").
func expandSystemColors(value string) string {
	var b strings.Builder
	var quote byte
	for i := 0; i < len(value); {
		c := value[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(value) {
				i++
				b.WriteByte(value[i])
			} else if c == quote {
				quote = 0
			}
			i++
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			b.WriteByte(c)
			i++
			continue
		}
		isIdentStart := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if isIdentStart && (i == 0 || !isIdentChar(value[i-1])) {
			j := i + 1
			for j < len(value) && isIdentChar(value[j]) {
				j++
			}
			token := value[i:j]
			if strings.EqualFold(token, "url") && j < len(value) && value[j] == '(' {
				if end, ok := matchParen(value, j); ok {
					b.WriteString(value[i : end+1])
					i = end + 1
					continue
				}
			}
			if expansion, ok := systemColors[strings.ToLower(token)]; ok {
				b.WriteString(expansion)
			} else {
				b.WriteString(token)
			}
			i = j
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}
