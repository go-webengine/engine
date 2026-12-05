// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import (
	"regexp"
	"strconv"
	"strings"
)

// Media is what a stylesheet is evaluated against: the media TYPE — screen
// (the zero value) or print — that "@media print", "@media screen" and a
// <link media="print"> select on, and the viewport width that min-width /
// max-width features compare with. A browser's screen render and its print
// preview of the same page differ by exactly this value: sites hide their
// navigation, sidebars and footers under @media print, and a print-only
// stylesheet is skipped on screen. Every Cascade*/ParseStylesheet* entry
// point that takes only a viewport width evaluates for screen.
type Media struct {
	Type  string  // Screen ("" or "screen") or Print; compared case-insensitively
	Width float64 // viewport width, CSS px
	// Height is the viewport height, CSS px — what min-height / max-height
	// and the `orientation` feature (width >= height ? landscape : portrait)
	// compare against. 0 means the caller did not supply one (the width-only
	// compatibility entry points: CascadeVW, MediaMatches, MediaApplies); the
	// height-dependent features are then not answerable and match nothing,
	// which — per Media Queries 4 §3 — is how any feature this environment
	// cannot answer is treated. A caller that knows the viewport (every
	// engine render, js/window.go's matchMedia) passes it.
	Height float64
	// Scale is the device pixel ratio: device pixels per CSS px (CSSOM View
	// devicePixelRatio). 0 means 1. It is what the `resolution` media feature
	// reports (Media Queries 4 §5.1, in dppx), and a cascade run against it
	// computes every absolute length in device pixels (see scaleLengths).
	Scale float64
	// Advance, when set, measures text in the page's fonts so that the
	// font-relative ch unit is the advance of "0" in the element's own font
	// (see resolveCh); unset, ch is the spec's 0.5em fallback.
	Advance Advance
}

// scale returns m.Scale, with 0 (unset) and negative values meaning 1.
func (m Media) scale() float64 {
	if m.Scale <= 0 {
		return 1
	}
	return m.Scale
}

// Media types a Media.Type can name. Any other type (speech, tv, …) never
// matches.
const (
	Screen = "screen"
	Print  = "print"
)

// isPrint reports whether m is the print medium; anything else is screen.
func (m Media) isPrint() bool { return strings.EqualFold(strings.TrimSpace(m.Type), Print) }

// mediaTypes are the CSS media types recognised at the head of a query. Only
// all/screen/print can ever match; the deprecated ones are listed so that a
// query naming one is understood as a type (and rejected) rather than passed
// through to the feature evaluation as an unknown word.
var mediaTypes = map[string]bool{
	"all": true, "screen": true, "print": true,
	"speech": true, "aural": true, "braille": true, "embossed": true,
	"handheld": true, "projection": true, "tty": true, "tv": true,
}

// mediaMatchesOn evaluates a media condition — everything after "@media", or a
// <link media> / @import query — against m. A comma-separated list matches
// if any of its queries does (an empty condition always matches). Within one
// query, in order: a leading "only" is ignored (it exists to hide the query
// from ancient browsers); a leading "not" negates the rest — which is how
// Tailwind's "not all and (min-width:…)" idiom for a max-width breakpoint
// reads (see notAllAndPrefix for the history); a leading media type selects
// on m.Type — "print" matches only print, "screen" only screen, "all"
// always, any other type never; and then the remaining condition must hold
// (see mediaConditionHolds, which owns the feature table: viewport dimensions
// and aspect ratio, `orientation`, the input-capability features, the
// desktop rendering context's fixed answers, and the rule that a feature this
// engine does not recognise makes the query FALSE rather than true).
func mediaMatchesOn(cond string, m Media) bool {
	for _, q := range splitMediaList(cond) {
		if mediaQueryMatches(q, m) {
			return true
		}
	}
	return false
}

// mediaQueryMatches evaluates one query (no commas) against m.
func mediaQueryMatches(q string, m Media) bool {
	q = strings.TrimSpace(strings.ToLower(q))
	if rest, ok := cutLeadingWord(q, "only"); ok {
		q = rest
	}
	negate := false
	if rest, ok := cutLeadingWord(q, "not"); ok {
		negate, q = true, rest
	}
	val, known := mediaQueryHolds(q, m)
	if !known {
		// An unknown feature is not "assumed true", and not "assumed false
		// then negated" either: Media Queries 4 §3 makes a query using an
		// unknown feature invalid, so `not (unknown-feature)` is false too,
		// not true. See mediaConditionHolds.
		return false
	}
	if negate {
		return !val
	}
	return val
}

// mediaQueryHolds evaluates one query's media type and condition (the parts
// mediaQueryMatches has already stripped `only`/`not` off), reporting whether
// it holds and whether every feature in it is one this engine understands.
func mediaQueryHolds(q string, m Media) (val, known bool) {
	if typ, rest, ok := leadingWord(q); ok && mediaTypes[typ] {
		switch typ {
		case "all":
		case "print":
			if !m.isPrint() {
				return false, true
			}
		case "screen":
			if m.isPrint() {
				return false, true
			}
		default:
			return false, true
		}
		q = rest
	}
	if val, known = mediaConditionHolds(q, m); !known || !val {
		return false, known
	}
	return widthFeaturesHold(q, m.Width) && inputFeaturesHold(q) && resolutionFeaturesHold(q, m.scale()), true
}

var (
	// (resolution: 2dppx), (min-resolution: 192dpi), (max-resolution: 1x)
	mediaResolutionRe = regexp.MustCompile(`(min-|max-)?resolution\s*:\s*([0-9]*\.?[0-9]+)\s*(dppx|x|dpi|dpcm)`)
	// Level 4 range form: (resolution >= 2dppx)
	mediaResolutionCmpRe = regexp.MustCompile(`resolution\s*(<=|>=|<|>)\s*([0-9]*\.?[0-9]+)\s*(dppx|x|dpi|dpcm)`)
	// The legacy WebKit spelling, a unitless dppx value.
	mediaDPRRe = regexp.MustCompile(`-webkit-(min-|max-)?device-pixel-ratio\s*:\s*([0-9]*\.?[0-9]+)`)
)

// toDPPX converts a <resolution> to dppx (CSS Values 4 §7.4: 1dppx = 96dpi,
// 1dpcm = 2.54dpi; x is an alias of dppx).
func toDPPX(num, unit string) float64 {
	v, _ := strconv.ParseFloat(num, 64)
	switch unit {
	case "dpi":
		return v / 96
	case "dpcm":
		return v * 2.54 / 96
	}
	return v
}

// resolutionFeaturesHold reports whether every resolution feature in q holds
// at scale device pixels per CSS px (Media Queries 4 §5.1). A condition with
// no such feature holds. Equality is compared with a small tolerance, since
// a dpi value rarely divides exactly.
func resolutionFeaturesHold(q string, scale float64) bool {
	const eps = 1e-6
	check := func(prefix string, v float64) bool {
		switch prefix {
		case "min-":
			return scale >= v-eps
		case "max-":
			return scale <= v+eps
		}
		return scale > v-eps && scale < v+eps
	}
	for _, m := range mediaResolutionRe.FindAllStringSubmatch(q, -1) {
		if !check(m[1], toDPPX(m[2], m[3])) {
			return false
		}
	}
	for _, m := range mediaDPRRe.FindAllStringSubmatch(q, -1) {
		if !check(m[1], toDPPX(m[2], "dppx")) {
			return false
		}
	}
	for _, m := range mediaResolutionCmpRe.FindAllStringSubmatch(q, -1) {
		v := toDPPX(m[2], m[3])
		var ok bool
		switch m[1] {
		case "<":
			ok = scale < v-eps
		case "<=":
			ok = scale <= v+eps
		case ">":
			ok = scale > v+eps
		default: // ">="
			ok = scale >= v-eps
		}
		if !ok {
			return false
		}
	}
	return true
}

// leadingWord splits a leading identifier ([a-z-]+) off q when one is there
// and is followed by whitespace or the end of q — "screen and (…)" → "screen",
// " and (…)"; "(min-width:…)" → not ok.
func leadingWord(q string) (word, rest string, ok bool) {
	i := 0
	for i < len(q) && (q[i] >= 'a' && q[i] <= 'z' || q[i] == '-') {
		i++
	}
	if i == 0 || (i < len(q) && q[i] != ' ' && q[i] != '\t' && q[i] != '\n') {
		return "", q, false
	}
	return q[:i], strings.TrimSpace(q[i:]), true
}

// cutLeadingWord strips word from the head of q when q begins with exactly
// that identifier.
func cutLeadingWord(q, word string) (string, bool) {
	if w, rest, ok := leadingWord(q); ok && w == word {
		return rest, true
	}
	return q, false
}

// splitMediaList splits a media list on the commas outside parentheses —
// never the comma inside a calc() or a min()/max() feature value.
func splitMediaList(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// mediaConditionHolds evaluates a media CONDITION against m — the part of a
// query after the optional media type: one "(feature)" group, or groups
// combined with and/or/not — reporting whether it holds and whether every
// feature in it is one this engine understands at all.
//
// The second return value carries Media Queries 4 §3: "A media query that
// uses an unknown media feature is invalid", i.e. it does NOT match. So an
// unrecognised feature must resolve to false. This engine used to answer
// TRUE for everything it did not parse ("optimistic"), which made every
// mutually exclusive environment a page can probe for simultaneously true:
// landscape AND portrait, a foldable reporting two viewport segments, a
// hover-capable mouse AND a touchscreen, a standalone PWA that is also a
// browser tab. That is what mis-sized the DSH frontend's sidebar: its
// useFoldedLandscape() reads
// matchMedia('(orientation: landscape) and (horizontal-viewport-segments: 2)')
// and, matching on a plain 1180px desktop, took the 590px half-viewport
// branch instead of the 280px one.
//
// known == false propagates out of the whole condition rather than being
// confined to one group, so `not (unknown-feature)` is false too — an
// invalid query is not rescued by negation.
func mediaConditionHolds(c string, m Media) (val, known bool) {
	c = strings.TrimSpace(c)
	if c == "" {
		return true, true
	}
	if rest, ok := cutLeadingWord(c, "not"); ok {
		v, k := mediaConditionHolds(rest, m)
		return !v, k
	}
	if parts := splitTopLevelWord(c, "or"); len(parts) > 1 {
		for _, p := range parts {
			v, k := mediaConditionHolds(p, m)
			if !k {
				return false, false
			}
			if v {
				return true, true
			}
		}
		return false, true
	}
	if parts := splitTopLevelWord(c, "and"); len(parts) > 1 {
		for _, p := range parts {
			v, k := mediaConditionHolds(p, m)
			if !k {
				return false, false
			}
			if !v {
				return false, true
			}
		}
		return true, true
	}
	if strings.HasPrefix(c, "(") {
		end, ok := matchParen(c, 0)
		if !ok || strings.TrimSpace(c[end+1:]) != "" {
			return false, false
		}
		inner := strings.TrimSpace(c[1:end])
		if inner == "" {
			return false, false
		}
		if mediaIsNestedCondition(inner) {
			return mediaConditionHolds(inner, m)
		}
		return mediaFeatureHolds(inner, m)
	}
	return false, false
}

// mediaIsNestedCondition reports whether the inside of a "(...)" holds a
// whole condition — "(a) and (b)", "not (a)" — rather than one feature.
func mediaIsNestedCondition(inner string) bool {
	if strings.HasPrefix(inner, "(") {
		return true
	}
	if _, ok := cutLeadingWord(inner, "not"); ok {
		return true
	}
	return len(splitTopLevelWord(inner, "and")) > 1 || len(splitTopLevelWord(inner, "or")) > 1
}

// splitTopLevelWord splits s on whole-word occurrences of word outside any
// parentheses — the "and" in "(a) and (b)", never one inside a feature value.
// A string with no such occurrence is returned whole.
func splitTopLevelWord(s, word string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		}
		if depth != 0 || !strings.HasPrefix(s[i:], word) {
			continue
		}
		if i > 0 && isMediaWordByte(s[i-1]) {
			continue
		}
		if j := i + len(word); j < len(s) && isMediaWordByte(s[j]) {
			continue
		}
		out = append(out, s[start:i])
		start = i + len(word)
		i = start - 1
	}
	if len(out) == 0 {
		return []string{s}
	}
	return append(out, s[start:])
}

// isMediaWordByte reports whether c is part of an identifier (so "and" is not
// split out of "candy").
func isMediaWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

// isMediaIdent reports whether s is a bare CSS identifier — the feature-name
// shape (letters, digits, hyphen, underscore).
func isMediaIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isMediaWordByte(s[i]) {
			return false
		}
	}
	return true
}

// isMediaFeatureIdent reports whether s can be a media FEATURE NAME — a CSS
// identifier, and so never starting with a digit. This is what tells the two
// sides of a range form apart: in "(1100px <= width)" the left side is an
// identifier by character class too ("1100px" is letters and digits), but only
// the right side can be the feature.
func isMediaFeatureIdent(s string) bool {
	return isMediaIdent(s) && !(s[0] >= '0' && s[0] <= '9')
}

// mediaFeatureHolds evaluates one parenthesised media feature — its contents,
// with the outer parentheses already stripped — against m: "(orientation:
// landscape)", "(min-width: 600px)", "(width >= 48rem)", or the boolean form
// "(hover)". known is false for a feature name this engine does not
// recognise, which makes the whole query false (Media Queries 4 §3).
func mediaFeatureHolds(inner string, m Media) (val, known bool) {
	name, op, value, ok := splitMediaFeature(inner)
	if !ok {
		return false, false
	}
	switch name {
	// Viewport dimensions. widthFeaturesHold still owns the width family over
	// the whole condition (it resolves calc(), rem and the Level 4 range
	// syntax); what this case adds is the exact-value and boolean forms,
	// "device-*", and the height family, which nothing evaluated before.
	case "width", "min-width", "max-width":
		return mediaLengthHolds(m.Width, name, op, value, m)
	case "height", "min-height", "max-height":
		if m.Height <= 0 {
			return false, false // no viewport height supplied: not answerable
		}
		return mediaLengthHolds(m.Height, name, op, value, m)
	case "device-width", "min-device-width", "max-device-width":
		return mediaLengthHolds(m.Width, name, op, value, m)
	case "device-height", "min-device-height", "max-device-height":
		if m.Height <= 0 {
			return false, false
		}
		return mediaLengthHolds(m.Height, name, op, value, m)
	case "aspect-ratio", "min-aspect-ratio", "max-aspect-ratio",
		"device-aspect-ratio", "min-device-aspect-ratio", "max-device-aspect-ratio":
		return mediaAspectRatioHolds(name, op, value, m)
	case "orientation":
		if op != "" {
			return false, false
		}
		if m.Height <= 0 {
			return false, false
		}
		landscape := m.Width >= m.Height
		switch value {
		case "":
			return true, true // boolean form: the viewport has an orientation
		case "landscape":
			return landscape, true
		case "portrait":
			return !landscape, true
		}
		return false, true
	// Integer features: the rendering context's fixed value is actual, the
	// query's value is what to compare it with, and the boolean form is
	// "actual != 0".
	case "color", "min-color", "max-color":
		return mediaIntegerHolds(name, op, value, 8) // 8 bits per channel, sRGB
	case "color-index", "min-color-index", "max-color-index":
		return mediaIntegerHolds(name, op, value, 0) // indexed palette: none
	case "monochrome", "min-monochrome", "max-monochrome":
		return mediaIntegerHolds(name, op, value, 0) // no monochrome framebuffer
	case "grid":
		return mediaIntegerHolds(name, op, value, 0) // bitmap output, not a grid
	case "horizontal-viewport-segments", "vertical-viewport-segments":
		// Media Queries 5 §7: the number of viewport segments in each axis.
		// One unfolded, non-foldable viewport is exactly one segment per axis;
		// a foldable spanning two is what DSH's useFoldedLandscape() probes
		// for, and it must not match here.
		return mediaIntegerHolds(name, op, value, 1)
	// The resolution family is evaluated over the whole condition by
	// resolutionFeaturesHold (which owns the dppx/x/dpi/dpcm unit set and the
	// -webkit- legacy spelling); this case only has to recognise the names and
	// reject a malformed value, rather than answering it optimistically.
	case "resolution", "min-resolution", "max-resolution",
		"-webkit-device-pixel-ratio", "-webkit-min-device-pixel-ratio", "-webkit-max-device-pixel-ratio":
		if value == "" {
			return m.scale() > 0, true
		}
		if !mediaResolutionValueRe.MatchString(strings.TrimSpace(value)) {
			return false, true
		}
		return true, true
	case "hover", "any-hover", "pointer", "any-pointer":
		// Delegated to inputFeaturesHold, which answers for this engine's one
		// mouse-equipped desktop rendering context; the keyword is validated
		// here so "(hover: banana)" is false instead of unconstrained.
		if value == "" {
			return true, true // boolean form: the device has this input
		}
		if (name == "hover" || name == "any-hover") && (value == "hover" || value == "none") {
			return true, true
		}
		if (name == "pointer" || name == "any-pointer") && (value == "fine" || value == "coarse" || value == "none") {
			return true, true
		}
		return false, true
	case "forced-colors", "inverted-colors":
		// Both are at their "off" keyword here, which is also the boolean
		// form's answer (Media Queries 5 defines it as "value != none").
		if value == "" {
			return false, true
		}
		if op != "" {
			return false, false
		}
		return value == "none", true
	case "spanning":
		// Media Queries 5 §7 foldable spanning: with no fold there is no
		// spanning policy, so every value — and the boolean form — is false.
		return false, true
	}
	if f, ok := mediaKeywordFeatures[name]; ok {
		if op != "" {
			return false, false // discrete features take no comparison operator
		}
		return f.holds(value), true
	}
	return false, false
}

// mediaKeywordFeatures is the fixed answer this engine's desktop rendering
// context gives to each discrete media feature: on is the keyword the feature
// reports (and what its boolean form answers), off lists the remaining values
// it recognises as not holding. A feature absent from this table is unknown to
// the engine, and its query is false.
var mediaKeywordFeatures = map[string]mediaKeywordFeature{
	// A mouse: it hovers, and it points finely.
	"hover":       {on: "hover", off: []string{"none"}},
	"any-hover":   {on: "hover", off: []string{"none"}},
	"pointer":     {on: "fine", off: []string{"coarse", "none"}},
	"any-pointer": {on: "fine", off: []string{"coarse", "none"}},
	// A browser tab, not an installed app window.
	"display-mode": {on: "browser", off: []string{
		"standalone", "fullscreen", "minimal-ui", "window-controls-overlay", "picture-in-picture", "tabbed"}},
	// Scripts run.
	"scripting": {on: "enabled", off: []string{"none", "initial-only"}},
	// Frames are drawn as fast as they can be.
	"update": {on: "fast", off: []string{"slow", "none"}},
	// The viewport scrolls in both axes.
	"overflow-block":  {on: "scroll", off: []string{"none", "optional-paged", "paged"}},
	"overflow-inline": {on: "scroll", off: []string{"none"}},
	// sRGB output, standard dynamic range, progressive scan.
	"color-gamut":         {on: "srgb", off: []string{"p3", "rec2020"}},
	"dynamic-range":       {on: "standard", off: []string{"high"}},
	"video-dynamic-range": {on: "standard", off: []string{"high"}},
	"scan":                {on: "progressive", off: []string{"interlace"}},
	"device-posture":      {on: "continuous", off: []string{"folded"}},
	// The preferences this engine renders with: dark, motion allowed, normal
	// contrast, full data — the same answers js/window.go's matchMedia gives,
	// because both now come from this one table.
	"prefers-color-scheme":         {on: "dark", off: []string{"light"}},
	"prefers-reduced-motion":       {on: "no-preference", off: []string{"reduce"}},
	"prefers-reduced-transparency": {on: "no-preference", off: []string{"reduce"}},
	"prefers-reduced-data":         {on: "no-preference", off: []string{"reduce"}},
	"prefers-contrast":             {on: "no-preference", off: []string{"more", "less", "custom"}},
}

// mediaKeywordFeature is one discrete feature's fixed answer.
type mediaKeywordFeature struct {
	on  string
	off []string
}

// holds reports whether the query's value ("" for the boolean form) holds.
func (f mediaKeywordFeature) holds(value string) bool {
	if value == "" {
		return true
	}
	if value == f.on {
		return true
	}
	for _, v := range f.off {
		if value == v {
			return false
		}
	}
	return false
}

// mediaResolutionValueRe is the shape of a <resolution> value, or of the
// legacy unitless device-pixel-ratio value.
var mediaResolutionValueRe = regexp.MustCompile(`^[0-9]*\.?[0-9]+\s*(dppx|x|dpi|dpcm)?$`)

// mediaLengthRe is a single <length> in a media feature: a number and a unit.
// A unitless number is not a valid length (CSS Values 4 §6), so it does not
// parse here — the width family then stays with widthFeaturesHold's own
// reading of the condition, exactly as before.
var mediaLengthRe = regexp.MustCompile(`^([0-9]*\.?[0-9]+)\s*(px|rem|em|vw|vh)$`)

// mediaRatioRe is an <ratio>: "16/9", "16 / 9", or a bare number ("1.5").
var mediaRatioRe = regexp.MustCompile(`^([0-9]*\.?[0-9]+)\s*(?:/\s*([0-9]*\.?[0-9]+))?$`)

// splitMediaFeature splits the inside of one parenthesised media feature into
// its name, comparison operator ("" for the colon and boolean forms) and
// value. It accepts the colon form "(min-width: 600px)", the Level 4 range
// form in either order ("width >= 600px", "600px <= width"), and the boolean
// form "(hover)".
func splitMediaFeature(inner string) (name, op, value string, ok bool) {
	inner = strings.TrimSpace(inner)
	if i := strings.Index(inner, ":"); i >= 0 {
		name = strings.TrimSpace(inner[:i])
		if !isMediaFeatureIdent(name) {
			return "", "", "", false
		}
		return name, "", strings.TrimSpace(inner[i+1:]), true
	}
	for _, tok := range []string{"<=", ">=", "<", ">", "="} {
		i := strings.Index(inner, tok)
		if i < 0 {
			continue
		}
		l, r := strings.TrimSpace(inner[:i]), strings.TrimSpace(inner[i+len(tok):])
		o := tok
		if o == "=" {
			o = ""
		}
		if isMediaFeatureIdent(l) {
			return l, o, r, true
		}
		if isMediaFeatureIdent(r) {
			return r, flipCmp(o), l, true
		}
		return "", "", "", false
	}
	if !isMediaIdent(inner) {
		return "", "", "", false
	}
	return inner, "", "", true
}

// compareMedia compares actual against want under a media-range operator ("" is
// equality), with the small tolerance an exact dppx/ratio value needs.
func compareMedia(actual float64, op string, want float64) bool {
	const eps = 1e-6
	switch op {
	case "<":
		return actual < want-eps
	case "<=":
		return actual <= want+eps
	case ">":
		return actual > want+eps
	case ">=":
		return actual >= want-eps
	}
	return actual > want-eps && actual < want+eps
}

// parseMediaLength converts a media-feature <length> to CSS px against m, at
// the same 16px root approximation lengthToPx uses for rem so a page's rem
// breakpoints and rem sizes agree; vw/vh resolve against the viewport.
func parseMediaLength(v string, m Media) (float64, bool) {
	sub := mediaLengthRe.FindStringSubmatch(strings.TrimSpace(v))
	if sub == nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(sub[1], 64)
	if err != nil {
		return 0, false
	}
	switch sub[2] {
	case "rem", "em":
		return n * 16, true
	case "vw":
		return n * m.Width / 100, true
	case "vh":
		if m.Height <= 0 {
			return 0, false
		}
		return n * m.Height / 100, true
	}
	return n, true
}

// mediaLengthHolds evaluates one <length> media feature against actual — a
// viewport dimension in CSS px — in the colon, range or boolean form. A value
// this package cannot resolve to a length (calc()/min()/clamp(), or a
// malformed one) is reported as NO CONSTRAINT rather than a failed one:
// widthFeaturesHold evaluates the width family over the whole condition
// itself, resolving calc() and rem, so deferring here keeps that path — and
// the engine's previous answer for exotic values — exactly as it was.
func mediaLengthHolds(actual float64, name, op, value string, m Media) (bool, bool) {
	if op == "" && value == "" {
		return actual > 0, true // boolean form: a non-zero viewport dimension
	}
	switch {
	case strings.HasPrefix(name, "min-") && op == "":
		op = ">="
	case strings.HasPrefix(name, "max-") && op == "":
		op = "<="
	}
	px, ok := parseMediaLength(value, m)
	if !ok {
		return true, true // unresolvable length: leave it unconstrained
	}
	return compareMedia(actual, op, px), true
}

// mediaIntegerHolds evaluates one integer media feature (color, monochrome,
// grid, the viewport-segment counts) whose rendering context's value is
// actual, in the min-/max-, range or boolean form.
func mediaIntegerHolds(name, op, value string, actual float64) (bool, bool) {
	if op == "" && value == "" {
		return actual != 0, true
	}
	switch {
	case strings.HasPrefix(name, "min-") && op == "":
		op = ">="
	case strings.HasPrefix(name, "max-") && op == "":
		op = "<="
	}
	want, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return false, true // malformed value for a known feature: no match
	}
	return compareMedia(actual, op, want), true
}

// mediaAspectRatioHolds evaluates one aspect-ratio feature against the
// viewport's width/height ratio. device-aspect-ratio is the same number here:
// this engine's device viewport is the CSS viewport scaled equally in both
// axes.
func mediaAspectRatioHolds(name, op, value string, m Media) (bool, bool) {
	if m.Height <= 0 {
		return false, false // no viewport height supplied: not answerable
	}
	switch {
	case strings.HasPrefix(name, "min-") && op == "":
		op = ">="
	case strings.HasPrefix(name, "max-") && op == "":
		op = "<="
	}
	sub := mediaRatioRe.FindStringSubmatch(strings.TrimSpace(value))
	if sub == nil {
		return true, true // unresolvable ratio: leave it unconstrained
	}
	want, err := strconv.ParseFloat(sub[1], 64)
	if err != nil {
		return true, true
	}
	if sub[2] != "" {
		d, err := strconv.ParseFloat(sub[2], 64)
		if err != nil || d == 0 {
			return true, true
		}
		want /= d
	}
	return compareMedia(m.Width/m.Height, op, want), true
}
