// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

// Package paint rasterises a laid-out box tree onto an *image.RGBA using
// go-opentype for anti-aliased text, go-widgets/painter for backgrounds and
// go-gfx-decoded bitmaps for <img>. It also provides the Measurer the
// layout package needs (advances + vertical metrics from real font faces).
package paint

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"

	"github.com/go-opentype/opentype"
	"github.com/go-webengine/engine/css"
)

// styleKey identifies one concrete font file: a family in a given weight class
// (bold or not) and slant (italic or not). The four combinations are the real
// static faces bundled by go-opentype/fonts — no faux-bold or synthesised
// oblique.
type styleKey struct {
	fam    css.FontFamily
	bold   bool
	italic bool
}

// Fonts is a registry of parsed font families (per family × bold × italic) with
// a per-size Face cache. It is not safe for concurrent use (Faces cache
// glyphs); build one per render.
type Fonts struct {
	fonts map[styleKey]*lazyFont
	faces map[faceKey]*opentype.Face

	// fallback is the last-resort family — DejaVu Sans, for its coverage
	// (arrows, enclosed alphanumerics, mathematical operators, box drawing,
	// Greek, Cyrillic, …) rather than its looks — set per character the
	// family's own face has no glyph for; see Runs. A browser falls back
	// per character to the system's fonts; a self-contained engine bundles
	// its equivalent. CJK is beyond it: a character neither face covers
	// stays with the family and draws as nothing, as before.
	fallback      map[faceStyle]*lazyFont
	fallbackFaces map[fallbackKey]*opentype.Face

	// named holds the faces a document's own @font-face rules brought, keyed
	// by family name (lowercased) and slot. font() consults it before the
	// bundled families, which is what lets a page be MEASURED in the typeface
	// it asked for rather than in whichever bundled family the generic
	// heuristic picked for it. namedWeight remembers the weight each stored
	// face carries, so a second rule for the same slot only displaces the
	// first when it sits closer to that slot's canonical weight.
	named       map[namedKey]*lazyFont
	namedWeight map[namedKey]int

	// measureCache memoizes Measure's result per (text, family, size, weight,
	// italic): Measure re-shapes text (Runs + per-run Face.Shape, each
	// walking cmap coverage and GSUB lookups) from scratch on every call,
	// with nothing between here and a fresh render caching that work. A real
	// page's own text is full of exact repeats — the same nav-link label in
	// a header and a footer, the same badge/button text across many list
	// items — each previously re-shaped in full every time layout measured
	// it (which line-breaking and intrinsic-width computation both do,
	// often more than once for the very same run). Confirmed load-bearing
	// live: profiling a real, text-heavy page (cia.gov) put ~25% of total
	// CPU time in Measure, almost all of it inside Face.Shape — a single
	// render-scoped cache (Fonts is already documented as "build one per
	// render", so no cross-render staleness is possible) turns every repeat
	// into a plain map lookup.
	measureCache map[measureKey]float64

	// axes caches each font's weight axis range (see wghtAxis).
	axes map[*opentype.Font]weightAxis
	// exactFaces and exactFallbacks hold the faces the raster painter draws
	// with, at the exact (fractional) size; see drawFace.
	exactFaces     map[exactKey]*opentype.Face
	exactFallbacks map[exactFallbackKey]*opentype.Face
	// styleAxes caches, per style, the weight axis of the font font() answers
	// with ({min, max, 1} when it has one); register clears it.
	styleAxes map[styleKey]weightAxis
	// instances is this render's lock-free view of the process-wide
	// sharedInstances cache glyphFont draws from.
	instances map[instanceKey]*opentype.Font
}

// measureKey identifies one Measure call's exact inputs. sizePx is a plain
// float64 key: it comes from deterministic CSS computation (never averaged
// or otherwise perturbed between two calls for what is conceptually "the
// same" size), so bit-for-bit equality is the right comparison, the same way
// faceKey/fallbackKey already key on a size (rounded to an int there, since
// those pick a RASTER face at whole-pixel sizes — see styleFace's own doc
// comment — whereas Measure's own size stays exact, to measure the true,
// sub-pixel-accurate size a PDF or other true-scale consumer draws at).
type measureKey struct {
	text   string
	fam    css.FontFamily
	sizePx float64
	weight int
	italic bool
	// features is the caller's extra Shape features (see Measure), joined
	// with a separator. Every tag is exactly four characters, so two
	// different feature requests never collide into the same cache entry,
	// even when a tag contains the separator — a bare field of type
	// []string cannot be a map key at all.
	features string
}

// namedKey identifies one slot of one named family.
type namedKey struct {
	family string
	faceStyle
}

// faceStyle is a weight/slant pair, the part of a styleKey a fallback
// face still varies by.
type faceStyle struct{ bold, italic bool }

type fallbackKey struct {
	faceStyle
	size int
}

type faceKey struct {
	style styleKey
	size  int
	// wght is the weight a variable font is instanced at (OpenType fvar axis
	// "wght"), 0 for a static font, whose face does not depend on it.
	wght int
}

// weightAxis is a font's wght axis (OpenType fvar): ok is false for a font
// without one, a static font or a variable one with other axes only.
type weightAxis struct {
	lo, def, hi float64
	ok          bool
}

// weight returns the whole-number axis position CSS weight asks for, clamped to
// the axis range; 0 for a font without the axis.
func (a weightAxis) weight(weight int) int {
	if !a.ok {
		return 0
	}
	return clampWeight(weight, a.lo, a.hi)
}

// atDefault reports whether w is the font's own default master, which needs no
// variation applied (and so keeps the fast static outline path).
func (a weightAxis) atDefault(w int) bool { return w == int(a.def+0.5) }

// wghtAxis returns ft's weight axis, cached per font: Axes allocates.
func (f *Fonts) wghtAxis(ft *opentype.Font) weightAxis {
	if r, hit := f.axes[ft]; hit {
		return r
	}
	var r weightAxis
	for _, a := range ft.Axes() {
		if a.Tag == "wght" {
			r = weightAxis{a.Min, a.Default, a.Max, true}
			break
		}
	}
	if f.axes == nil {
		f.axes = map[*opentype.Font]weightAxis{}
	}
	f.axes[ft] = r
	return r
}

// NewFonts parses the bundled families in all four styles: sans = Inter, serif =
// Lora (both with real Bold/Italic/BoldItalic), mono = Go Mono (Regular only —
// bold/italic fall back to it, as the family ships no other styles). It panics
// only if a bundled font fails to parse, which would be a build-time defect in
// the fonts module, not a runtime condition.
//
// The bundled files are parsed once per process and the parsed fonts shared
// by every Fonts: an *opentype.Font is read-only once parsed (a Face, which
// caches glyphs, is what is per-registry). Parsing them per registry — once
// per render — was most of the time and allocation of rendering a small page.
// Each face is parsed the first time a render asks for it, not all at once,
// so a build whose fonts are fetched (webengine_fontsext, SetFontSource)
// fetches only the faces it draws.
func NewFonts() *Fonts {
	b := bundled()
	f := &Fonts{fonts: make(map[styleKey]*lazyFont, len(b.fonts)), faces: map[faceKey]*opentype.Face{},
		fallback: make(map[faceStyle]*lazyFont, len(b.fallback)), fallbackFaces: map[fallbackKey]*opentype.Face{},
		named: map[namedKey]*lazyFont{}, namedWeight: map[namedKey]int{}}
	maps.Copy(f.fonts, b.fonts)
	maps.Copy(f.fallback, b.fallback)
	return f
}

// bundledFonts are the bundled families, parsed on first use and shared
// read-only.
type bundledFonts struct {
	fonts    map[styleKey]*lazyFont
	fallback map[faceStyle]*lazyFont
}

var bundled = sync.OnceValue(bundled0)

func bundled0() bundledFonts {
	b := bundledFonts{fonts: map[styleKey]*lazyFont{}, fallback: map[faceStyle]*lazyFont{}}
	b.fallback[faceStyle{false, false}] = bundledFace(fileDejaVu)
	b.fallback[faceStyle{true, false}] = bundledFace(fileDejaVuBold)
	b.fallback[faceStyle{false, true}] = bundledFace(fileDejaVuItalic)
	b.fallback[faceStyle{true, true}] = bundledFace(fileDejaVuBoldIt)
	set := func(fam css.FontFamily, reg, bold, italic, boldItalic string) {
		b.fonts[styleKey{fam, false, false}] = bundledFace(reg)
		b.fonts[styleKey{fam, true, false}] = bundledFace(bold)
		b.fonts[styleKey{fam, false, true}] = bundledFace(italic)
		b.fonts[styleKey{fam, true, true}] = bundledFace(boldItalic)
	}
	set(css.Sans, fileInter, fileInterBold, fileInterItalic, fileInterBoldItalic)
	set(css.Serif, fileLora, fileLoraBold, fileLoraItalic, fileLoraBoldItalic)
	set(css.Mono, fileGoMono, fileGoMonoBold, fileGoMonoItalic, fileGoMonoBoldIt)
	return b
}

// font resolves the parsed font for a (family, bold, italic) request, falling
// back to the generic bucket's own style (every bundled bucket has all four) and
// finally to the sans regular so a lookup always yields a usable face.
func (f *Fonts) font(k styleKey) *opentype.Font {
	// The families the declaration NAMED come first, in the order it named
	// them: that is CSS's own rule, and the only way a document's own
	// typeface can win over a bundled one. Within a named family, a slot it
	// does not ship falls back to its regular rather than to another
	// typeface — the upright of the right face is closer than the italic of
	// the wrong one.
	for _, name := range k.fam.NamedFamilies() {
		if ft := f.named[namedKey{name, faceStyle{k.bold, k.italic}}].get(); ft != nil {
			return ft
		}
		if ft := f.named[namedKey{name, faceStyle{false, false}}].get(); ft != nil {
			return ft
		}
	}
	if ft := f.fonts[k].get(); ft != nil {
		return ft
	}
	// The generic bucket, which every FontFamily carries: a key built with a
	// named family that nothing registered still resolves to Inter/Lora/Go
	// Mono as it did before named families existed.
	if ft := f.fonts[styleKey{FontFamilyOf(k.fam.Generic), false, false}].get(); ft != nil {
		return ft
	}
	return f.fonts[styleKey{css.Sans, false, false}].get()
}

// FontFamilyOf is the bare generic bucket as a FontFamily — the key the
// bundled families are registered under.
func FontFamilyOf(g css.Generic) css.FontFamily { return css.FontFamily{Generic: g} }

// Register adds a face a document's own @font-face rule brought, parsed from
// SFNT bytes, under family (matched case-insensitively against the names a
// `font-family` declaration gives) at the weight and slant the rule declared.
//
// The slot it occupies is the one the layout will ask for: bold is weight
// >= 600, the same threshold styleFace applies to a CSS weight, so a 600 and a
// 700 face compete for one slot and the one nearer 700 keeps it. Registering
// invalidates the face cache, since a cached Face was built from whichever
// font answered before.
func (f *Fonts) Register(family string, weight int, italic bool, sfnt []byte) error {
	family = strings.ToLower(strings.TrimSpace(family))
	if family == "" {
		return errors.New("paint: Register: no family name")
	}
	ft, err := opentype.Parse(sfnt)
	if err != nil {
		return fmt.Errorf("paint: Register %q: %w", family, err)
	}
	return f.RegisterFont(family, weight, italic, ft)
}

// RegisterFont is Register for a font already parsed, which a caller that
// parsed it to validate it, or keeps parsed fonts across renders, passes
// instead of the bytes. The font is only read, never modified, so one
// *opentype.Font may be registered with any number of registries,
// concurrently.
func (f *Fonts) RegisterFont(family string, weight int, italic bool, ft *opentype.Font) error {
	family = strings.ToLower(strings.TrimSpace(family))
	if family == "" {
		return errors.New("paint: RegisterFont: no family name")
	}
	if ft == nil {
		return fmt.Errorf("paint: RegisterFont %q: no font", family)
	}
	return f.register(family, weight, italic, parsedLazy(ft))
}

// RegisterLazy is RegisterFont for a face parsed only when a render first
// asks for it: load is called then, at most once, and a face whose load
// fails is passed over as if it were not registered. A host that offers many
// installed faces (a slide deck's theme fonts) and draws few of them
// fetches and parses only those.
func (f *Fonts) RegisterLazy(family string, weight int, italic bool, load func() (*opentype.Font, error)) error {
	family = strings.ToLower(strings.TrimSpace(family))
	if family == "" {
		return errors.New("paint: RegisterLazy: no family name")
	}
	if load == nil {
		return fmt.Errorf("paint: RegisterLazy %q: no loader", family)
	}
	return f.register(family, weight, italic, &lazyFont{load: load})
}

func (f *Fonts) register(family string, weight int, italic bool, ft *lazyFont) error {
	if weight <= 0 {
		weight = 400
	}
	bold := weight >= 600
	k := namedKey{family, faceStyle{bold, italic}}
	if _, taken := f.named[k]; taken {
		canonical := 400
		if bold {
			canonical = 700
		}
		if weightDistance(weight, canonical) >= weightDistance(f.namedWeight[k], canonical) {
			return nil // the face already in this slot is at least as apt
		}
	}
	f.named[k], f.namedWeight[k] = ft, weight
	f.faces = map[faceKey]*opentype.Face{}
	f.exactFaces = nil
	f.styleAxes = nil // font() may now answer with this face
	// A measurement cached before this registration may have measured with
	// whatever font() resolved to before — the bundled fallback, or a
	// lower-priority named face this one just displaced (see the
	// weightDistance check above) — invalidated for the same reason the
	// Face cache just above is.
	f.measureCache = nil
	return nil
}

// Registered reports whether any face has been registered for a family.
func (f *Fonts) Registered(family string) bool {
	family = strings.ToLower(strings.TrimSpace(family))
	for _, st := range []faceStyle{{false, false}, {true, false}, {false, true}, {true, true}} {
		if _, ok := f.named[namedKey{family, st}]; ok {
			return true
		}
	}
	return false
}

// weightDistance is how far a face's weight sits from a slot's canonical one,
// which decides which of two competing faces keeps the slot.
func weightDistance(weight, canonical int) int {
	if d := weight - canonical; d < 0 {
		return -d
	}
	return weight - canonical
}

// face returns a cached Face for a family + style at an integer pixel size (>=1).
//
// A variable font with a weight axis is instanced at the CSS weight (clamped to
// the axis range, OpenType fvar/gvar via opentype.Face.SetVariation), so one
// file serves every weight a page asks of it; any other font ignores weight
// beyond the bold slot.
func (f *Fonts) face(fam css.FontFamily, sizePx float64, weight int, italic bool) *opentype.Face {
	size := int(sizePx + 0.5)
	if size < 1 {
		size = 1
	}
	style := styleKey{fam, weight >= 600, italic}
	// Whether the style's font is variable is asked of font() once per style
	// (it splits the family list, which allocates), not on every call.
	ax := f.styleAxis(style)
	w := ax.weight(weight)
	key := faceKey{style, size, w}
	if fc, ok := f.faces[key]; ok {
		return fc
	}
	fc := f.font(style).NewFace(size)
	if w != 0 && !ax.atDefault(w) {
		fc.SetVariation(map[string]float64{"wght": float64(w)})
	}
	f.faces[key] = fc
	return fc
}

// styleAxis is the weight axis of the font font(style) answers with, cached
// per style (font() splits the family list, which allocates).
func (f *Fonts) styleAxis(style styleKey) weightAxis {
	ax, seen := f.styleAxes[style]
	if !seen {
		ax = f.wghtAxis(f.font(style))
		if f.styleAxes == nil {
			f.styleAxes = map[styleKey]weightAxis{}
		}
		f.styleAxes[style] = ax
	}
	return ax
}

// glyphFont is the font a vector consumer (a PDF embedding the outlines) must
// use for text set at weight: the static instance of a variable font at that
// weight, the font itself otherwise. The raster painter does not need it, since
// face applies the variation to the face; an exporter has only the font.
func (f *Fonts) glyphFont(style styleKey, weight int) *opentype.Font {
	ft := f.font(style)
	ax := f.wghtAxis(ft)
	w := ax.weight(weight)
	if w == 0 || ax.atDefault(w) {
		return ft
	}
	key := instanceKey{ft, w}
	if inst, hit := f.instances[key]; hit {
		return inst
	}
	inst, err := sharedInstance(ft, w)
	if err != nil {
		inst = ft // an instance that cannot be built draws as the default master
	}
	if f.instances == nil {
		f.instances = map[instanceKey]*opentype.Font{}
	}
	f.instances[key] = inst
	return inst
}

// instantiate builds a static instance of a variable font; a variable so a test
// can make it fail.
var instantiate = (*opentype.Font).Instance

// styleFace maps a CSS weight/italic to the concrete face.
func (f *Fonts) styleFace(fam css.FontFamily, sizePx float64, weight int, italic bool) *opentype.Face {
	return f.face(fam, sizePx, weight, italic)
}

// requiredLigatureFeature is the one GSUB feature Measure and drawText always
// shape with: OpenType's "rlig" (Required Ligatures), whose spec is explicit
// that it is not optional — "Control of this feature should not generally be
// exposed to the user" (Microsoft's OpenType feature registry, tag rlig) —
// unlike "liga" (Standard Ligatures), which a real browser turns off under a
// non-zero letter-spacing (MDN's letter-spacing page: with letter-spacing set,
// "user agents do not apply optional ligatures, such as the liga... and clig
// ... features") or a page's own font-variant-ligatures. Neither of those is
// modeled here — Measure has no letter-spacing parameter, and plumbing one in
// would touch every one of its call sites for a feature this engine does not
// otherwise model — so a font leaning on "liga" for cosmetic ffi/fl-style
// ligatures still renders unshaped, exactly as before this change.
//
// What rlig alone already fixes: the required-substitution case the spec
// names — Arabic lam-alef, Syriac ligatures — and, found by this engine on a
// real page (go.dev/blog), Google's icon web fonts (Material Icons, Material
// Symbols), which substitute a whole ASCII word like "arrow_drop_down" into
// one pictogram glyph under rlig specifically so it renders correctly even
// with ligatures otherwise off. Before this, @font-face loaded and sized the
// icon font correctly (paint/fonts_test.go and fontfaces_test.go already
// covered that), but every icon glyph painted nothing at all: each letter of
// the word maps to its own real (non-.notdef) glyph in the font's cmap — a
// deliberate authoring convention so a renderer that skips rlig shows nothing
// rather than mangled tofu-like letter shapes — so the old per-rune paint path
// drew each of those individually-blank glyphs instead of ever asking for the
// one substituted icon.
const requiredLigatureFeature = "rlig"

// Measure returns the advance width of text in CSS px at the exact size
// asked: the shaped glyphs' advances in font units scaled to sizePx,
// unrounded, for the family's face and for the fallback face on the runs
// that need it (see Runs). The raster painter still draws with a face at the
// nearest whole-pixel size and whole-pixel advances, so its glyphs sit on the
// pixel grid; layout, though, measures the truth — a consumer that draws at
// the true size (a PDF) then finds the words where the layout put them.
// Before this, a 14.4 px bold word was measured with a 14 px face, 2.8 %
// short, and printed at 14.4 px it ran into the space after it.
//
// Shaping (see requiredLigatureFeature) runs per Run, after Runs has already
// split the text by cmap coverage: a ligature never spans a fallback-font
// boundary, matching how a real text shaper only ever merges glyphs within
// one already-selected face.
//
// features are extra OpenType GSUB feature tags to shape with, on top of
// requiredLigatureFeature — a style's font-variant-numeric/font-feature-
// settings (see css.Style.ActiveFontFeatures), passed by a caller that has
// the style at hand so layout measures the SAME glyphs paint later draws: a
// feature whose glyph has a different advance than the plain digit (this
// engine's own fontcheck found "pnum" do exactly that on a real font) would
// otherwise measure one width and paint another, drifting out of the slot
// layout reserved for it. A caller with no style in scope (or whose style
// requests no extra feature) passes none, exactly reproducing the pre-
// existing behaviour.
func (f *Fonts) Measure(text string, fam css.FontFamily, sizePx float64, weight int, italic bool, features ...string) float64 {
	key := measureKey{text, fam, sizePx, weight, italic, strings.Join(features, ",")}
	if w, ok := f.measureCache[key]; ok {
		return w
	}
	w := f.measure(text, fam, sizePx, weight, italic, features...)
	if f.measureCache == nil {
		f.measureCache = map[measureKey]float64{}
	}
	f.measureCache[key] = w
	return w
}

// measure is Measure's uncached computation.
func (f *Fonts) measure(text string, fam css.FontFamily, sizePx float64, weight int, italic bool, features ...string) float64 {
	shapeFeatures := append([]string{requiredLigatureFeature}, features...)
	w := 0.0
	for _, run := range f.Runs(text, fam, weight, italic) {
		font := f.font(styleKey{fam, weight >= 600, italic})
		face := f.styleFace(fam, sizePx, weight, italic)
		if run.Fallback {
			font = f.fallbackFont(weight >= 600, italic)
			face = f.fallbackFace(sizePx, weight >= 600, italic)
		}
		upem := float64(font.UnitsPerEm())
		for _, gid := range face.Shape(run.Text, shapeFeatures...) {
			if gid == 0 {
				// Shape maps a rune neither face's cmap covers to glyph 0
				// (.notdef) rather than dropping it (its own doc comment:
				// "an unmapped rune becomes glyph 0"), so a GSUB-produced
				// .notdef reads the same as an unshaped, uncovered rune —
				// both cases render nothing (see drawText) and so must
				// measure nothing, matching Runs, which still routes such a
				// rune into a run rather than excluding it outright.
				continue
			}
			w += face.AdvanceIndexUnits(gid) * sizePx / upem
		}
	}
	return w
}

// Run is a maximal stretch of a text set in one face: the family's own, or
// — Fallback — the last-resort family's, because the family has no glyph
// for those characters.
type Run struct {
	Text     string
	Fallback bool
}

// Runs splits s into the runs the family's face and the fallback face set
// between them: a character goes to the fallback exactly when the family
// has no glyph for it and the fallback has; one neither covers stays with
// the family. A space or other whitespace joins whichever run it is in,
// so "① ②" is one fallback run rather than three. Measure and the painter
// walk these runs, and a consumer that sets the same text elsewhere (a PDF
// exporter embedding both fonts) must walk them too, so its glyphs come
// from the faces the layout measured with.
func (f *Fonts) Runs(s string, fam css.FontFamily, weight int, italic bool) []Run {
	prim := f.font(styleKey{fam, weight >= 600, italic})
	// the fallback is asked for only when the family lacks a glyph: a text
	// its family covers never loads it
	var fb *opentype.Font
	fbAsked := false
	var runs []Run
	var b strings.Builder
	cur := -1 // 0 family, 1 fallback, -1 none yet
	flush := func() {
		if b.Len() > 0 {
			runs = append(runs, Run{Text: b.String(), Fallback: cur == 1})
			b.Reset()
		}
	}
	for _, r := range s {
		use := 0
		switch {
		case r == ' ' || r == '\t' || r == '\n' || r == '\u00a0':
			use = cur // whitespace never starts a run of its own
			if use < 0 {
				use = 0
			}
		default:
			if _, ok := prim.GlyphIndex(r); !ok {
				if !fbAsked {
					fb, fbAsked = f.fallbackFont(weight >= 600, italic), true
				}
				if _, ok := fb.GlyphIndex(r); ok {
					use = 1
				}
			}
		}
		if use != cur {
			flush()
			cur = use
		}
		b.WriteRune(r)
	}
	flush()
	return runs
}

// fallbackFont returns the last-resort font for a weight/slant.
func (f *Fonts) fallbackFont(bold, italic bool) *opentype.Font {
	return f.fallback[faceStyle{bold, italic}].get()
}

// fallbackFace returns the last-resort face at sizePx, cached.
func (f *Fonts) fallbackFace(sizePx float64, bold, italic bool) *opentype.Face {
	size := int(sizePx + 0.5)
	if size < 1 {
		size = 1
	}
	key := fallbackKey{faceStyle{bold, italic}, size}
	if fc, ok := f.fallbackFaces[key]; ok {
		return fc
	}
	fc := f.fallbackFont(bold, italic).NewFace(size)
	f.fallbackFaces[key] = fc
	return fc
}

// exactKey identifies a face at an exact size: a family style, the size as the
// declaration computed it, and the weight a variable font is instanced at.
type exactKey struct {
	style styleKey
	size  float64
	wght  int
}

type exactFallbackKey struct {
	faceStyle
	size float64
}

// drawFace is the face the raster painter DRAWS a run with: built at the exact
// size, so the outlines have the size layout measured, and with the same weight
// instancing as face. Layout metrics keep the whole-pixel face (see face), so
// line boxes do not move; only glyph shapes and, with them, the advances the
// painter walks do. The size is clamped to at least 1px.
func (f *Fonts) drawFace(run Run, fam css.FontFamily, sizePx float64, weight int, italic bool) *opentype.Face {
	if sizePx < 1 {
		sizePx = 1
	}
	if run.Fallback {
		key := exactFallbackKey{faceStyle{weight >= 600, italic}, sizePx}
		if fc, ok := f.exactFallbacks[key]; ok {
			return fc
		}
		fc := f.fallbackFont(weight >= 600, italic).NewFaceAt(sizePx)
		if f.exactFallbacks == nil {
			f.exactFallbacks = map[exactFallbackKey]*opentype.Face{}
		}
		f.exactFallbacks[key] = fc
		return fc
	}
	style := styleKey{fam, weight >= 600, italic}
	ax := f.styleAxis(style)
	w := ax.weight(weight)
	key := exactKey{style, sizePx, w}
	if fc, ok := f.exactFaces[key]; ok {
		return fc
	}
	fc := f.font(style).NewFaceAt(sizePx)
	if w != 0 && !ax.atDefault(w) {
		fc.SetVariation(map[string]float64{"wght": float64(w)})
	}
	if f.exactFaces == nil {
		f.exactFaces = map[exactKey]*opentype.Face{}
	}
	f.exactFaces[key] = fc
	return fc
}

// runFace is the face a run is set in.
func (f *Fonts) runFace(run Run, fam css.FontFamily, sizePx float64, weight int, italic bool) *opentype.Face {
	if run.Fallback {
		return f.fallbackFace(sizePx, weight >= 600, italic)
	}
	return f.styleFace(fam, sizePx, weight, italic)
}

// Metrics implements layout.Measurer: ascent and line height.
func (f *Fonts) Metrics(fam css.FontFamily, sizePx float64, weight int, italic bool) (ascent, lineHeight float64) {
	m := f.styleFace(fam, sizePx, weight, italic).Metrics()
	lh := float64(m.Height)
	if min := 1.15 * sizePx; lh < min {
		lh = min
	}
	return float64(m.Ascent), lh
}

// clampWeight is the CSS weight limited to a font's weight axis range, as the
// whole number the face and instance caches key on.
func clampWeight(weight int, lo, hi float64) int {
	w := float64(weight)
	if w < lo {
		w = lo
	}
	if w > hi {
		w = hi
	}
	return int(w + 0.5)
}
