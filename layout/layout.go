// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package layout

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// layouter carries the shared state for one layout pass.
type layouter struct {
	sm      css.StyleMap
	m       Measurer
	imgSize map[*dom.Node][2]float64 // intrinsic sizes for <img>, may be nil
	floats  *floatCtx
	// scale is how many px of this layout one CSS px is, for the sizes that
	// come from HTML attributes and not from the cascade; 0 is 1 (see cssPx).
	scale float64

	// pseudoNodes caches the synthetic ::before/::after element renderedChildren
	// builds for a given pseudo-element style (see pseudoElementNode), so
	// repeated calls for the same real element — layout visits a node more
	// than once: real placement, and intrinsic-width estimation in
	// floats.go/mincontent.go — return the SAME *dom.Node rather than a fresh
	// one each time. Node identity matters here exactly as it does for any
	// other node: it is the map key the style map (l.sm) itself uses.
	pseudoNodes map[*css.Style]*dom.Node
	// anonNodes does the same for the anonymous blocks wrapLooseText builds,
	// keyed by the first node each one wraps.
	anonNodes map[*dom.Node]*dom.Node
	// outOfFlow collects absolutely/fixed-positioned elements encountered during
	// the in-flow pass (and while laying out other positioned subtrees). They are
	// placed against their containing block after the in-flow layout.
	outOfFlow []outOfFlowItem

	// Inline whitespace-collapsing state, valid only while collecting one inline
	// formatting context (reset at each collectInline / collectInlineFrom entry).
	// wsPending records that the content emitted so far ends with collapsible
	// whitespace, so the next word takes a leading space; wsEmitted records that
	// at least one inline item has been emitted, so leading whitespace at the very
	// start of the context collapses away (no spurious indent). CSS collapses
	// whitespace ACROSS inline-element boundaries, which is why this is layouter
	// state threaded through the recursive collection rather than per text node.
	wsPending bool
	wsEmitted bool

	// preCol is the column the next preserved-whitespace character lands
	// in, counted from the start of the current line across every segment
	// that shares it, so a tab reaches its tab stop (see expandTabs). Reset
	// wherever a line starts: the inline context, a forced break, a
	// promoted block.
	preCol int

	// pendingMargin accumulates the margin-left of a plain inline element about
	// to be entered, plus the margin-right of one just left, until the next
	// InlineItem is created — margin-left applies as space before an inline
	// element's own content starts, margin-right as space after it ends.
	// Confirmed live on news.ycombinator.com: `<b class="hnname"
	// style="margin-right:5px">Hacker News</b>` immediately followed by
	// `<a>new</a>` with no source whitespace between them — the engine's own
	// InlineItem carries no margin field, so the gap a real browser renders
	// from margin-right alone was silently dropped, running the two together
	// as "Hacker Newsnew". Reset alongside the whitespace state at a genuine
	// break (a promoted block or forced <br>): unlike whitespace, which can
	// legitimately carry a value AT that point (deferred to whatever comes
	// after), a stale margin from before a hard break has nothing left on the
	// same line to apply to.
	//
	// Consumed into the SAME SpaceBefore field collapsible whitespace uses
	// (see takeMargin), not a dedicated one — a real, narrow consequence:
	// layoutInline/wrapOneLine/WrapItems deliberately ignore SpaceBefore for
	// a line's very FIRST item (so collapsible leading whitespace never
	// creates a phantom indent), so a margin lands on an element that
	// happens to start a line the SAME way — dropped, not applied. This
	// engine's real, confirmed use of inline margin-right is always between
	// two things already sharing a line (see the test above); a margin on a
	// genuinely line-initial element would need its own field to survive
	// line-breaking, not attempted here absent a confirmed live case.
	pendingMargin float64

	// decor is the chain of inline-level ancestors currently being collected
	// that generate a box of their own (background, border or padding),
	// outermost first. Every InlineItem created while it is in scope keeps a
	// reference to it (see InlineItem.decor), which is what lets layout, and
	// any downstream painter, know which piece of which <span> a word belongs
	// to. Nil for ordinary text, and reset at each inline formatting context.
	decor []inlineDecor

	// depth counts nested place calls — every recursive box placement in this
	// package (plain block/inline children, flex items, grid items, floats,
	// multicol columns, inline-block/flex descendants) ultimately calls
	// l.place for each child box, so incrementing it there alone (see place's
	// own doc comment) bounds total Go call-stack depth regardless of which
	// container algorithm is driving the recursion at any given level.
	depth int

	// cbH is the content height of the containing block of the box being
	// placed, and cbHDefinite whether that height is definite (CSS Sizing 3
	// §2.1): what a percentage height resolves against (CSS 2.1 §10.5).
	// place() sets them to its own used content height around its contents,
	// so they always describe the box whose children are being laid out;
	// placeAbsolute sets them to the containing block's padding box; a
	// stretched flex item gets its stretched size (CSS Flexbox 1 §9.8).
	cbH         float64
	cbHDefinite bool

	// ownH / ownHDefinite: the used content height of the box whose contents
	// are being laid out right now — what flex and grid distribute free space
	// in (see flexCrossHeight). Differs from cbH only for grid and table
	// containers, whose children's percentages stay indefinite.
	ownH         float64
	ownHDefinite bool
}

// beginInlineContext resets the whitespace-collapsing and pending-margin state
// at the top of an inline formatting context.
func (l *layouter) beginInlineContext() {
	l.wsPending, l.wsEmitted, l.pendingMargin = false, false, 0
	l.preCol = 0
	l.decor = nil
}

// takeMargin returns the accumulated pending inline margin and resets it —
// called exactly once, when the next InlineItem after it is created. Style's
// own Margin.Left/Right are already plain resolved pixel values by this
// point (a percentage margin collapses to 0 at cascade time — see
// applyMarginShorthand — and an auto one leaves Margin.Left/Right at its zero
// value too, tracked instead via the separate MarginLeftAuto/MarginRightAuto
// bools block layout consults), so callers add them into pendingMargin
// directly with no further resolution needed here.
func (l *layouter) takeMargin() float64 {
	m := l.pendingMargin
	l.pendingMargin = 0
	return m
}

// outOfFlowItem is a queued out-of-flow box plus the approximate static position
// (the normal-flow cursor at the point it was skipped) used to resolve the box's
// auto insets, matching CSS's static-position rule far better than dumping it at
// the containing block origin.
type outOfFlowItem struct {
	node             *dom.Node
	staticX, staticY float64
	hasStatic        bool
}

// bfc is the mutable cursor of a block formatting context: y is the committed
// bottom of the content laid out so far, and carry is the collapsible margin
// still pending below y (not yet materialised).
type bfc struct {
	y     float64
	carry float64
}

// commit materialises the pending margin, advancing y past it, returning new y.
func (b *bfc) commit() float64 {
	b.y += b.carry
	b.carry = 0
	return b.y
}

// collapse combines two adjacent margins per CSS: the larger positive plus the
// smaller (most negative) negative.
func collapse(a, c float64) float64 {
	return math.Max(math.Max(a, 0), math.Max(c, 0)) + math.Min(math.Min(a, 0), math.Min(c, 0))
}

// LayoutDocument lays out the element subtree at root within a viewport of
// width viewportW (CSS pixels), returning the root Box and the total content
// height. imgSize provides intrinsic image dimensions keyed by <img> node; it
// may be nil (images then fall back to width/height attributes).
//
// This is LayoutDocumentViewport with no real viewport height available (most
// existing callers, including nearly every test in this repo): a
// position:fixed element is then anchored against the full document height
// instead of a real viewport, the pre-existing approximation this package has
// always used — see LayoutDocumentViewport's own doc comment for why that is
// wrong for a full-page capture and when it matters.
func LayoutDocument(root *dom.Node, sm css.StyleMap, viewportW float64, m Measurer, imgSize map[*dom.Node][2]float64) (*Box, float64) {
	return LayoutDocumentViewport(root, sm, viewportW, 0, m, imgSize)
}

// LayoutDocumentViewport is LayoutDocument with an explicit viewport height,
// used to anchor position:fixed content against the ACTUAL requested
// viewport rather than the full document height. Real browsers keep a
// position:fixed element pinned to the ORIGINAL viewport bounds even when a
// full-page screenshot captures far more than one viewport's worth of
// content (confirmed against real headless Chrome's own captureBeyondViewport
// behaviour); this engine previously had no viewport height available at
// this entry point at all and used the eventual document height instead, so
// a `bottom:0` fixed element (e.g. a cookie-consent banner) landed at the
// very BOTTOM of the whole page rather than near the top where a real browser
// places it — confirmed live on pkg.go.dev/net/http's own cookie banner
// (round 84) and already flagged, but not fixed, as a separate architectural
// gap after round 74's react.dev investigation.
//
// viewportH<=0 falls back to the same full-document-height approximation
// LayoutDocument has always used (needed by callers, mostly tests, with no
// real viewport height to give — the fixed-position CONTAINING BLOCK is the
// only thing this affects; everything else about layout is unchanged).
func LayoutDocumentViewport(root *dom.Node, sm css.StyleMap, viewportW, viewportH float64, m Measurer, imgSize map[*dom.Node][2]float64) (*Box, float64) {
	return LayoutDocumentScaled(root, sm, viewportW, viewportH, 1, m, imgSize)
}

// LayoutDocumentScaled is LayoutDocumentViewport for a cascade computed in
// device px, scale of them to a CSS px. The viewport and imgSize are in device
// px too; scale applies to what layout reads from the document itself, the
// width and height attributes of a <canvas> or of an image that is not loaded.
func LayoutDocumentScaled(root *dom.Node, sm css.StyleMap, viewportW, viewportH, scale float64, m Measurer, imgSize map[*dom.Node][2]float64) (*Box, float64) {
	l := &layouter{sm: sm, m: m, imgSize: imgSize, floats: &floatCtx{}, scale: scale}
	// The root element's percentage height is relative to the initial
	// containing block (CSS 2.1 §10.5), which has the viewport's size.
	l.cbH, l.cbHDefinite = viewportH, viewportH > 0
	start := firstElement(root)
	if start == nil {
		return &Box{}, 0
	}
	b := &bfc{}
	box := l.place(start, l.sm[start], 0, viewportW, b)
	total := b.commit() // materialise any trailing margin into the page height
	// The page must also cover any float that extends past the flow content.
	if fb := l.floats.bottom(); fb > total {
		total = fb
	}
	// ...and any in-flow content overflowing a fixed-height ancestor: the
	// document's scrollable overflow. Since a percentage height resolves
	// against the viewport for the root (CSS 2.1 §10.5), the ubiquitous
	// `html,body{height:100%}` makes body exactly viewport-tall, and a
	// full-page capture must still reach the content below it.
	if ob := overflowBottom(box); ob > total {
		total = ob
	}
	// Positioned pass: apply relative offsets, then place out-of-flow
	// (absolute/fixed) boxes against their containing blocks. May grow the page
	// height to cover absolutely-positioned content.
	total = l.positioned(box, viewportW, viewportH, total)
	return box, total
}

// overflowBottom returns the lowest edge of box and of every descendant box
// and line box that reaches the page, not descending into a box whose
// overflow clips its contents vertically (that content is not scrollable
// overflow of the document).
func overflowBottom(box *Box) float64 {
	bottom := box.Y + box.H
	if box.Style != nil && box.Style.OverflowY != css.OverflowVisible {
		return bottom
	}
	for _, ln := range box.Lines {
		bottom = math.Max(bottom, ln.Y+ln.H)
	}
	for _, c := range box.Children {
		bottom = math.Max(bottom, overflowBottom(c))
	}
	return bottom
}

func firstElement(n *dom.Node) *dom.Node {
	if n.Type == dom.Element {
		return n
	}
	for _, c := range n.Children {
		if e := firstElement(c); e != nil {
			return e
		}
	}
	return nil
}

// maxLayoutDepth bounds place's own recursion depth — see css.maxTreeDepth
// (the equivalent, independently-enforced bound in the cascade walk that runs
// before layout) for the full rationale and the measured crash threshold this
// reuses the same generous constant against: a script can build a DOM tree far
// deeper than any real page (document.createElement + appendChild in a loop,
// which bypasses the HTML parser's own 512-node depth limit entirely), and
// this package's own place/contents mutual recursion walks node.Children
// directly — independently of however deep css.Cascade's StyleMap actually
// reaches — so it needs its own cap to avoid the same unrecoverable "fatal
// error: stack overflow" even when the StyleMap feeding it was already
// truncated.
const maxLayoutDepth = 512

// place lays out one block-level box within a containing block whose content
// origin x is cx and content width cw, advancing the block formatting context b.
func (l *layouter) place(node *dom.Node, st *css.Style, cx, cw float64, b *bfc) *Box {
	l.depth++
	defer func() { l.depth-- }()
	if st == nil {
		s := css.Style{Display: css.DisplayBlock, Width: css.Length{Auto: true},
			MinWidth: css.Length{Auto: true}, MaxWidth: css.Length{Auto: true},
			Height: css.Length{Auto: true}, ColumnWidth: css.Length{Auto: true}}
		st = &s
	}
	if l.depth > maxLayoutDepth {
		// Beyond the cap, stop descending: return a minimal, childless box
		// (with the same non-nil, fully-populated style every Box carries,
		// computed just above) rather than recursing into contents.
		return &Box{Node: node, Style: st}
	}
	// A percentage padding, margin-top or margin-bottom is of the containing
	// block's width (CSS Box 3 §5): cw, for a box placed in it.
	st = resolvePercentEdges(st, cw)
	st = l.resolveSizingKeyword(node, st, cw)
	box := &Box{Node: node, Style: st}

	bw := st.Border.Widths()
	contentW, ml, mr := resolveWidths(l.blockReplacedStyle(node, st), cw)
	_ = mr
	boxLeft := cx + ml
	contentX := boxLeft + bw.Left + st.Padding.Left

	b.carry = collapse(b.carry, st.Margin.Top)

	topSep := bw.Top + st.Padding.Top
	botSep := bw.Bottom + st.Padding.Bottom
	alignFactor := blockAlignContentFactor(st)
	// A block container whose align-content is not normal establishes an
	// independent formatting context (CSS Box Alignment 3 §5.1.1), so its
	// children's margins stay inside the content it aligns.
	establishes := st.Display == css.DisplayFlex || st.Display == css.DisplayTable ||
		st.Display == css.DisplayGrid || alignFactor > 0

	var borderTopY, contentTopY float64
	sep := topSep > 0 || establishes
	if sep {
		borderTopY = b.commit()
		contentTopY = borderTopY + topSep
		b.y = contentTopY
	} else {
		contentTopY = b.y // provisional; carry still pending, corrected below
	}

	// This box's own used height, resolved against ITS containing block, is
	// then the containing block height its children's percentages see.
	ownH, ownDefinite := usedHeight(st, bw, cw, contentW, l.cbH, l.cbHDefinite)
	savedH, savedDef, savedOwn, savedOwnDef := l.cbH, l.cbHDefinite, l.ownH, l.ownHDefinite
	l.cbH, l.cbHDefinite = ownH, ownDefinite
	l.ownH, l.ownHDefinite = ownH, ownDefinite
	if st.Display == css.DisplayGrid || st.Display == css.DisplayTable {
		// A grid item's containing block is its grid area and a cell's is
		// its row, neither of which is this box's height: leave their
		// percentages indefinite (auto), as before.
		l.cbHDefinite = false
	}
	contentBottom := l.contents(box, node, st, contentX, contentW, contentTopY, b, sep)
	l.cbH, l.cbHDefinite, l.ownH, l.ownHDefinite = savedH, savedDef, savedOwn, savedOwnDef

	var alignShift float64
	if h, ok := ownH, ownDefinite; ok {
		if alignFactor > 0 {
			// align-content on a block container (CSS Box Alignment 3
			// §5.1.1): the whole content, as a unit, moves along the block
			// axis inside the content box. Without an <overflow-position>
			// the alignment is safe, and an overflowing subject stays at the
			// start edge — hence no shift when there is no free space.
			alignShift = math.Max(h-(contentBottom-contentTopY), 0) * alignFactor
		}
		// Without a top separator contentTopY is still the provisional position
		// from before the collapsed margin: a box with nothing inside commits
		// that margin now (it cannot collapse through a box that has a height),
		// else the content's first edge is where the margin ended. Taking
		// contentTopY + h from the provisional one lost the margin-top of every
		// first, fixed-height block.
		if !sep {
			if len(box.Children) == 0 && len(box.Lines) == 0 {
				contentTopY = b.commit()
			} else {
				contentTopY = firstContentTop(box, contentTopY)
			}
		}
		// An explicit height fixes the content box height; taller content
		// overflows (overflow:visible) rather than growing the box — except in a
		// table cell: its row is at least as tall as the content of each of its
		// cells requires, whatever their height (CSS 2.1 §17.5.3).
		if st.Display == css.DisplayTableCell {
			h = math.Max(h, contentBottom-contentTopY)
		}
		contentBottom = contentTopY + h
		b.y = contentBottom
	}

	if !sep {
		borderTopY = firstContentTop(box, contentTopY)
	}

	if botSep > 0 || establishes {
		b.commit()
		b.y += botSep
	}
	borderBottomY := b.y
	if !sep && borderBottomY < borderTopY {
		borderBottomY = borderTopY
	}

	b.carry = collapse(b.carry, st.Margin.Bottom)

	box.X = boxLeft
	box.Y = borderTopY
	box.W = bw.Left + st.Padding.Left + contentW + st.Padding.Right + bw.Right
	// borderBottomY >= borderTopY always (sep boxes grow downward; non-sep boxes
	// are clamped above), so the height is non-negative.
	box.H = borderBottomY - borderTopY
	box.ContentX = contentX
	box.ContentY = contentTopY
	box.ContentW = contentW
	box.ContentH = contentBottom - contentTopY
	if box.ContentH < 0 {
		box.ContentH = 0
	}
	box.Float = st.Float
	box.Position = st.Position
	if alignShift > 0 {
		// Move the content, not the box: translateBox carries the box's own
		// rect along, so put that back.
		translateBox(box, 0, alignShift)
		box.Y -= alignShift
		box.ContentY -= alignShift
	}
	return box
}

// blockAlignContentFactor returns where align-content puts a block
// container's content in its free block-axis space: 0 at the start, 0.5
// centred, 1 at the end. It is 0 for everything but a block or inline-block
// container — flex and grid containers distribute align-content themselves,
// and a table cell is aligned by vertical-align (table.go). normal (and
// stretch, which this engine parses to the same value) behaves as start
// (§5.1.1); a <content-distribution> value uses its fallback alignment
// (§4.3): space-between → start, space-around/space-evenly → center.
// `unsafe` is accepted but not modelled (free space is clamped at 0).
func blockAlignContentFactor(st *css.Style) float64 {
	if st.Display != css.DisplayBlock && st.Display != css.DisplayInlineBlock {
		return 0
	}
	switch st.AlignContent {
	case css.AlignContentCenter, css.AlignContentSpaceAround, css.AlignContentSpaceEvenly:
		return 0.5
	case css.AlignContentEnd:
		return 1
	}
	return 0
}

// firstContentTop returns the top y of the first placed content (the border-top
// of a box with no top border/padding), or the fallback when the box is empty.
func firstContentTop(box *Box, fallback float64) float64 {
	if len(box.Children) > 0 {
		return box.Children[0].Y
	}
	if len(box.Lines) > 0 {
		return box.Lines[0].Y
	}
	return fallback
}

// contents lays out a box's children, dispatching flex and table containers to
// their own algorithms; otherwise an inline formatting context (lines) when it
// has no block-level children, else a sequence of block boxes with anonymous
// inline boxes between runs of inline content. Returns the content bottom y.
func (l *layouter) contents(box *Box, node *dom.Node, st *css.Style, cx, cw, top float64, b *bfc, sep bool) float64 {
	// A replaced element (img / inline svg / canvas) is an atomic box, whatever
	// its `display` value — an <svg display:flex> is still an image, not a flex
	// container over its SVG primitives. This check therefore precedes the
	// flex/grid/table display dispatch. It fills the content width: place has
	// already resolved that from the natural size and the CSS one.
	if w, h, ok := l.replacedSize(node); ok {
		dh := l.replacedHeight(w, h, cw)
		b.commit()
		item := &InlineItem{Image: node, Style: st.ReplacedContent(), ImgW: w, ImgH: h,
			Width: cw, Ascent: dh, LineHeight: dh, X: cx, Y: b.y}
		box.Lines = []*LineBox{{X: cx, Y: b.y, W: cw, H: dh, Items: []*InlineItem{item}}}
		b.y += dh
		return b.y
	}

	// A form control (input/button/select/textarea) is likewise an atomic
	// box — real content, not a container laid out from its DOM children
	// (an <option>'s text is never itself rendered inline; a <button>'s
	// children become its LABEL, not child boxes) — sized explicitly since
	// unlike an image it has no intrinsic bitmap to measure. A hidden input
	// takes no box at all, matching real UA behavior.
	if node.Type == dom.Element && isFormControlTag(node.Tag) {
		if node.Tag == "input" && strings.EqualFold(node.Attr["type"], "hidden") {
			return b.y
		}
		// place has already worked out the content box of a set width or height:
		// box-sizing taken off, a percentage resolved against the containing
		// block. Only an automatic size comes from the control itself.
		w, h := l.formControlDefaultSize(node, st)
		if !st.Width.Auto {
			w = cw
		}
		if l.ownHDefinite {
			h = l.ownH
		}
		label := l.buttonLabel(node)
		var leadingIcon, icon *dom.Node
		if node.Tag == "button" {
			leadingIcon, icon, _, _, _, _ = l.buttonIcons(node)
			if label == "" && icon == nil && leadingIcon != nil {
				// An icon-only button's sole icon is found "before" the
				// (nonexistent) text by buttonIcons — there's no label for
				// it to be leading/trailing OF, so normalise it into Icon,
				// the field paint's own icon-only case actually reads.
				icon, leadingIcon = leadingIcon, nil
			}
		}
		b.commit()
		item := &InlineItem{Node: node, FormControl: node, Style: st.ReplacedContent(),
			Width: w, Ascent: h, LineHeight: h, X: cx, Y: b.y, Label: label, Icon: icon, LeadingIcon: leadingIcon}
		box.Lines = []*LineBox{{X: cx, Y: b.y, W: cw, H: h, Items: []*InlineItem{item}}}
		b.y += h
		return b.y
	}

	// column-count/column-width/columns is an independent property, not a
	// display value — checked before the switch below, and only for a plain
	// block container (the confirmed real trigger, pkg.go.dev's own
	// `.UnitFiles-fileList{columns:...}`, is a plain `display:block` <ul>;
	// see layoutMultiCol's own doc comment for the full, deliberately
	// narrow scope this models).
	if st.Display == css.DisplayBlock && (st.ColumnCount > 0 || !st.ColumnWidth.Auto) {
		bottom := l.layoutMultiCol(box, node, st, cx, cw, top, b)
		b.y = bottom
		return bottom
	}

	switch st.Display {
	case css.DisplayFlex:
		bottom := l.flex(box, node, st, cx, cw, top, b)
		b.y = bottom // flex is out-of-band; advance the block cursor to its bottom
		return bottom
	case css.DisplayGrid:
		bottom := l.grid(box, node, st, cx, cw, top, b)
		b.y = bottom
		return bottom
	case css.DisplayTable:
		bottom := l.table(box, node, st, cx, cw, top, b)
		b.y = bottom
		return bottom
	}

	// A display:block <table> (or any block box whose children are table rows)
	// keeps table layout for them: CSS 2.1 §17.2.1 wraps the misparented rows
	// in an anonymous table, which is shrink-to-fit, not as wide as the block.
	if l.isAnonTableParent(node, st) {
		tw := l.tableMaxContent(node, st)
		if tw > cw || tw == 0 {
			tw = cw
		}
		bottom := l.table(box, node, st, cx, tw, top, b)
		b.y = bottom
		return bottom
	}

	return l.blockOrInlineContents(box, node, st, cx, cw, top, b)
}

// blockOrInlineContents lays node's children out as ordinary block-in-flow
// content: a run of inline siblings collected between block-level children,
// each block-level child placed in turn, floats and out-of-flow items handled
// alongside. This is contents' own default (non-flex/grid/table) path, and is
// ALSO what table's own zero-rows fallback calls: CSS's anonymous-table-object
// synthesis (wrapping non-row/cell children of a display:table box in
// implicit rows/cells) isn't implemented, so a table box with no real
// table-row/table-cell descendant at all — e.g. MediaWiki's own thumbnail
// figure, which uses `figure{display:table}` purely as a shrink-to-fit sizing
// trick around a plain `display:block` image wrapper plus a `figcaption`, with
// no table-row or table-cell anywhere — falls back to this instead of table
// silently dropping the whole box. See table's own doc comment.
func (l *layouter) blockOrInlineContents(box *Box, node *dom.Node, st *css.Style, cx, cw, top float64, b *bfc) float64 {
	pre := st.WhiteSpace == css.WSPre
	// white-space: nowrap collects like normal (whitespace collapsed) but
	// places like pre (never wraps); pre implies both. text-wrap:nowrap
	// (round 95) contributes the SAME never-wraps placement behaviour but,
	// per spec, must never affect whitespace collapsing/preservation — it
	// only ever widens `nowrap` here, never `pre` above.
	nowrap := pre || st.WhiteSpace == css.WSNoWrap || st.TextWrapNowrap
	if !l.hasBlockLevelChild(node) {
		b.commit()
		items := l.collectInline(node, st, pre, cw)
		// hasBlockLevelChild only looks at node's DIRECT children — a
		// block-level element nested deeper, under an inline-context
		// ancestor (e.g. `<a><div>...</div></a>`), still shows up here as a
		// BlockBreak sentinel. The common case (no sentinel at all) keeps
		// the exact previous box shape (box.Lines set directly); only the
		// rarer mixed case pays for building box.Children instead.
		if !hasBlockBreak(items) {
			lines, bottom := l.layoutInline(items, st, cx, cw, b.y, nowrap)
			// -webkit-line-clamp/line-clamp: drop every line past the Nth,
			// shrinking the box to end where the Nth line does (see
			// css.Style.LineClamp's own doc comment for the confirmed real
			// need and the documented scope limit — no ellipsis glyph yet).
			if st.LineClamp > 0 && len(lines) > st.LineClamp {
				lines = lines[:st.LineClamp]
				last := lines[len(lines)-1]
				bottom = last.Y + last.H
			}
			box.Lines = lines
			b.y = bottom
			return bottom
		}
		return l.placeInlineSegments(box, items, st, cx, cw, b, nowrap)
	}

	// List-item counter for this block's direct list-item children. It seeds from
	// an <ol start> and honours a per-item <li value>; nested lists get a fresh
	// counter because each list container runs its own contents() pass.
	counter := listStart(node)

	var run []*dom.Node
	flush := func() {
		if len(run) == 0 {
			return
		}
		items := l.collectInlineFrom(run, st, pre, cw)
		run = nil
		if len(items) == 0 {
			return
		}
		// A run of top-level "inline" siblings can still contain a
		// block-level element nested under one of them (an inline wrapper) —
		// placeInlineSegments handles both the plain case (one anonymous
		// box, identical to what this function built directly before) and
		// the mixed one (splitting around each promoted block box).
		l.placeInlineSegments(box, items, st, cx, cw, b, nowrap)
	}

	for _, c := range l.renderedChildren(node) {
		switch {
		case c.Type == dom.Text:
			if strings.TrimSpace(c.Text) == "" {
				continue
			}
			run = append(run, c)
		case c.Type == dom.Element:
			cs := l.sm[c]
			if cs != nil && cs.Display == css.DisplayNone {
				continue
			}
			if cs != nil && cs.Position.OutOfFlow() {
				// Out of flow: reserve no space here, place later. Do not flush the
				// pending inline run — an out-of-flow box does not break the line.
				// Record the current flow cursor as the box's approximate static
				// position (used when its insets are auto).
				l.outOfFlow = append(l.outOfFlow, outOfFlowItem{
					node: c, staticX: cx, staticY: b.y + math.Max(b.carry, 0), hasStatic: true,
				})
				continue
			}
			if cs != nil && cs.Float != css.FloatNone {
				flush()
				l.placeFloat(box, c, cs, cx, cw, b)
				continue
			}
			if cs != nil && isBlockLevel(cs.Display) {
				flush()
				l.handleClear(cs, b)
				child := l.place(c, cs, cx, cw, b)
				box.Children = append(box.Children, child)
				if cs.ListItem {
					if val, ok := attrInt(c, "value"); ok {
						counter = val
					}
					l.attachMarker(child, cs, counter)
					counter++
				}
			} else {
				run = append(run, c)
			}
		}
	}
	flush()
	return b.y
}

// handleClear moves the cursor below the relevant floats for a clear value.
func (l *layouter) handleClear(st *css.Style, b *bfc) {
	if st.Clear == css.ClearNone {
		return
	}
	y := b.y + b.carry
	if cy := l.floats.clearY(st.Clear, y); cy > y {
		b.commit()
		b.y = cy
	}
}

// isBlockLevel reports whether a display value generates a block-level box in
// the parent's flow (breaking the line).
func isBlockLevel(d css.Display) bool {
	switch d {
	case css.DisplayBlock, css.DisplayFlex, css.DisplayGrid, css.DisplayTable,
		css.DisplayTableRowGroup, css.DisplayTableRow, css.DisplayTableCell:
		return true
	}
	return false
}

func (l *layouter) hasBlockLevelChild(node *dom.Node) bool {
	for _, c := range l.renderedChildren(node) {
		if c.Type != dom.Element {
			continue
		}
		cs := l.sm[c]
		if cs == nil {
			continue
		}
		if cs.Position.OutOfFlow() {
			continue // out-of-flow children do not establish a block context
		}
		if cs.Float != css.FloatNone || isBlockLevel(cs.Display) {
			return true
		}
	}
	return false
}

// hasBlockBreak reports whether items contains a BlockBreak sentinel — a
// block-level element found nested under an inline-context ancestor while
// collecting inline content (see InlineItem.BlockBreak).
func hasBlockBreak(items []*InlineItem) bool {
	for _, it := range items {
		if it.BlockBreak != nil {
			return true
		}
	}
	return false
}

// placeInlineSegments consumes items that may contain BlockBreak sentinels,
// appending the result to box.Children and advancing b.y, returning the new
// bottom. Each run of ordinary inline items between sentinels becomes its
// own anonymous block box — the SAME "wrap the inline run, promote the
// block sibling" treatment contents() already applies when a block-level
// element is a DIRECT child of a block container (CSS 2.1 §9.2.1.1) — and
// each sentinel's node is placed as a real box via the normal place()
// dispatch, so it gets real margins and its own block/flex/grid/table/atomic
// layout instead of having its content silently flattened into surrounding
// text. With no sentinels at all, this produces exactly one anonymous box —
// byte-identical to the plain (pre-BlockBreak) code this replaced.
func (l *layouter) placeInlineSegments(box *Box, items []*InlineItem, st *css.Style, cx, cw float64, b *bfc, nowrap bool) float64 {
	var run []*InlineItem
	// The parent alone paints its background and shadows, and is moved, faded
	// or filtered as a whole. With st itself, each anonymous box would do all
	// of that a second time to its own text.
	anonStyle := st.AnonymousBlock()
	flushRun := func() {
		if len(run) == 0 {
			return
		}
		b.commit()
		anonTop := b.y
		lines, bottom := l.layoutInline(run, st, cx, cw, anonTop, nowrap)
		run = nil
		anon := &Box{Anonymous: true, Style: anonStyle, ContentX: cx, ContentY: anonTop, ContentW: cw}
		anon.Lines = lines
		anon.X, anon.Y, anon.W, anon.H = cx, anonTop, cw, bottom-anonTop
		box.Children = append(box.Children, anon)
		b.y = bottom
	}
	for _, it := range items {
		if it.BlockBreak == nil {
			run = append(run, it)
			continue
		}
		// A FLOATED promoted element (e.g. a classic `<li style="float:left">`
		// button under a `display:inline` `<ul>`, confirmed live on
		// github.com's repo-header action row) does not break the
		// surrounding inline run the way a genuine block does — it is taken
		// out of flow into the float context instead, matching the float
		// check contents() already applies before its own generic block
		// dispatch. Routing it through the plain block l.place() here (as a
		// non-floated BlockBreak correctly is) gave it a full-width,
		// in-flow block box instead of a shrink-to-fit float — and, upstream
		// in preferredWidth, meant its width never counted toward its
		// ancestor's max-content estimate at all, collapsing a
		// flex-shrink:0 container that should have kept its natural width
		// down to zero.
		if it.Style != nil && it.Style.Float != css.FloatNone {
			l.placeFloat(box, it.BlockBreak, it.Style, cx, cw, b)
			continue
		}
		flushRun()
		child := l.place(it.BlockBreak, it.Style, cx, cw, b)
		box.Children = append(box.Children, child)
	}
	flushRun()
	return b.y
}

// resolvePercentEdges returns st with its percentage paddings and its percentage
// margin-top and margin-bottom turned into pixels against the width of the
// containing block, cw (CSS Box 3 §5, CSS 2.1 §8.3 and §8.4: "the percentage is
// calculated with respect to the width of the generated box's containing block",
// for all four sides, whatever the writing mode's axis is not). A style with none
// is returned as it is, with no copy; a percentage of an unsized block is 0.
// Percentages count as 0 in the intrinsic widths (CSS Sizing 3 §5.2.1), which is
// what the preferred-width paths already read.
func resolvePercentEdges(st *css.Style, cw float64) *css.Style {
	if !st.PaddingPct.Any() && !st.MarginVPct.Any() {
		return st
	}
	if cw < 0 {
		cw = 0
	}
	c := *st
	for i := 0; i < 4; i++ {
		if c.PaddingPct.Set[i] {
			*c.Padding.Side(i) = c.PaddingPct.V[i] * cw
		}
		if c.MarginVPct.Set[i] {
			*c.Margin.Side(i) = c.MarginVPct.V[i] * cw
		}
	}
	c.PaddingPct, c.MarginVPct = css.Pct4{}, css.Pct4{}
	return &c
}

// resolveSizingKeyword turns `width: min-content | max-content | fit-content`
// (CSS Sizing 3 §4) on an in-flow block box into a definite width, measured by
// the same preferredWidth/minContentWidth the shrink-to-fit paths use. The
// returned style is a copy; max-width/min-width still clamp it afterwards.
func (l *layouter) resolveSizingKeyword(node *dom.Node, st *css.Style, cw float64) *css.Style {
	if st.WidthSizing == css.SizeNone || node == nil || node.Type != dom.Element {
		return st
	}
	var w float64
	switch st.WidthSizing {
	case css.SizeMinContent:
		w = l.minContentWidth(node, st)
	case css.SizeMaxContent:
		w = l.preferredWidth(node, st)
	default: // fit-content: min(max-content, max(min-content, available))
		w = l.preferredWidth(node, st)
		avail := cw - st.Margin.Left - st.Margin.Right
		if m := l.minContentWidth(node, st); avail < m {
			avail = m
		}
		if w > avail {
			w = avail
		}
	}
	c := *st
	if c.BoxSizing != css.BorderBox {
		bw := c.Border.Widths()
		w -= bw.Left + bw.Right + c.Padding.Left + c.Padding.Right
	}
	c.Width, c.WidthSizing = css.Length{Px: w}, css.SizeNone
	return &c
}

// resolveWidths computes the used content width and left/right margins of a
// block box in its containing block of content width cw, honouring width,
// min/max-width, box-sizing, auto-margin centring (CSS 10.3.3) and a
// percentage margin-left/margin-right (resolved against cw here — the one
// place this value is known — since Style keeps it unresolved in
// MarginLeftPercent/MarginRightPercent; see their own doc comment). Found
// live on en.wikipedia.org: `.ambox{margin:0 10%}` (gated by
// `@media(min-width:720px)`) never narrowed the box at all, since a
// percentage margin was silently treated as 0 everywhere before this.
func resolveWidths(st *css.Style, cw float64) (contentW, ml, mr float64) {
	bw := st.Border.Widths()
	extra := bw.Left + bw.Right + st.Padding.Left + st.Padding.Right
	mlFixed, mrFixed := st.Margin.Left, st.Margin.Right
	if st.MarginLeftIsPercent {
		mlFixed = st.MarginLeftPercent * cw
	}
	if st.MarginRightIsPercent {
		mrFixed = st.MarginRightPercent * cw
	}
	if st.MarginLeftAuto {
		mlFixed = 0
	}
	if st.MarginRightAuto {
		mrFixed = 0
	}

	widthAuto := st.Width.Auto
	if widthAuto {
		contentW = cw - mlFixed - mrFixed - extra
	} else {
		contentW = st.Width.Resolve(cw)
		if st.BoxSizing == css.BorderBox {
			contentW -= extra
		}
	}

	clamped := clampWidth(contentW, st, cw, extra)
	fixed := !widthAuto || clamped != contentW
	contentW = clamped
	if contentW < 0 {
		contentW = 0
	}

	if !fixed {
		return contentW, mlFixed, mrFixed
	}
	leftover := cw - contentW - extra - mlFixed - mrFixed
	switch {
	case st.MarginLeftAuto && st.MarginRightAuto:
		if leftover > 0 {
			ml = leftover / 2
			mr = leftover - ml
		}
	case st.MarginLeftAuto:
		ml, mr = leftover, mrFixed
	case st.MarginRightAuto:
		ml, mr = mlFixed, leftover
	case st.CenterAsBlock && mlFixed == 0 && mrFixed == 0:
		// Legacy <center> / align="center": centre a definite-width block within
		// its container when no explicit margins constrain it. CenterAsBlock,
		// not a direct TextAlign check, so a quirks-mode <table> (whose OWN
		// TextAlign is separately reset to AlignLeft — see css/ua.go) still
		// centres correctly when ITS parent is the <center>.
		if leftover > 0 {
			ml = leftover / 2
			mr = leftover - ml
		}
	default:
		ml, mr = mlFixed, mrFixed+leftover
	}
	return contentW, ml, mr
}

// clampWidth applies min-width/max-width (box-sizing aware) to a content width.
func clampWidth(contentW float64, st *css.Style, cw, extra float64) float64 {
	if v, ok := widthBound(st.MaxWidth, cw, extra, st.BoxSizing); ok && contentW > v {
		contentW = v
	}
	if v, ok := widthBound(st.MinWidth, cw, extra, st.BoxSizing); ok && contentW < v {
		contentW = v
	}
	return contentW
}

func widthBound(l css.Length, cw, extra float64, bs css.BoxSizing) (float64, bool) {
	if l.Auto {
		return 0, false
	}
	v := l.Resolve(cw)
	if bs == css.BorderBox {
		v -= extra
	}
	if v < 0 {
		v = 0
	}
	return v, true
}

// usedHeight returns an explicit content height when height is set (box-sizing
// aware), else — when height is auto/unresolvable but aspect-ratio is set and
// this box's own resolved content width (contentW) is known — the height that
// ratio implies, else (0,false). Percentage heights are skipped (no definite
// basis); contentW is already in content-box terms (resolveWidths' own
// box-sizing adjustment already applied), so no further box-sizing correction
// is needed for the aspect-ratio branch. Only width-known/height-auto is
// resolved here; autoReplacedWidth has the reverse, for replaced elements.
//
// A percentage height resolves against cbH, the containing block's height,
// when cbDefinite (CSS 2.1 §10.5); otherwise it computes to auto.
func usedHeight(st *css.Style, bw css.Edges, cw, contentW, cbH float64, cbDefinite bool) (float64, bool) {
	pct := st.Height.IsPercent && !st.Height.Auto
	if st.Height.Auto || (pct && !cbDefinite) {
		if st.AspectRatio > 0 && contentW > 0 {
			return contentW / st.AspectRatio, true
		}
		return 0, false
	}
	h := st.Height.Px
	if pct {
		h = st.Height.Resolve(cbH)
	}
	if st.BoxSizing == css.BorderBox {
		h -= bw.Top + bw.Bottom + st.Padding.Top + st.Padding.Bottom
	}
	if h < 0 {
		h = 0
	}
	return h, true
}

// blockified returns st, or a copy that is a block when st says table-cell. A
// float and an absolutely positioned box compute that display to block (CSS 2.1
// §9.7), and so does a flex or grid item: none of them is a cell of a table, so
// none grows with its content past the height that is set.
func blockified(st *css.Style) *css.Style {
	if st.Display != css.DisplayTableCell {
		return st
	}
	clone := *st
	clone.Display = css.DisplayBlock
	return &clone
}

// ---- inline collection -----------------------------------------------------

// cw, on every function in this section, is the containing block width a
// form control's own percentage width/height resolves against — see
// appendElementInline's isFormControlTag branch, the one place it's actually
// read. Pass the block's real content width from a genuine in-flow layout
// call site (contents/blockOrInlineContents, flex's mixed-text fallback);
// pass 0 from an INTRINSIC-sizing call site (preferredWidth's/
// minContentWidth's own inline fallbacks in floats.go/mincontent.go), where
// a percentage is meaningless — CSS itself treats a percentage against an
// indeterminate (max-content/min-content) containing block as auto, which a
// 0 here already degrades to (formControlSize's own UA-default fallback),
// so passing 0 in those two places is correct behaviour, not a shortcut.
func (l *layouter) collectInline(node *dom.Node, st *css.Style, pre bool, cw float64) []*InlineItem {
	var items []*InlineItem
	l.beginInlineContext()
	l.appendInline(node, st, &items, pre, cw)
	resolveInlineEdges(items)
	l.markNoWrap(items)
	return items
}

// markNoWrap sets NoWrapBefore on every item whose break opportunity with the
// previous item is suppressed by white-space: per CSS Text 3 §5.5 the
// white-space property on the nearest common ancestor of the two characters
// controls breaking at their boundary, and white-space applies to — and is
// inherited through — inline elements (§3). So the spaces inside an inline
// `white-space:nowrap` (or pre) span break nothing, while the boundaries
// around the span, whose common ancestor is the wrapping parent, still do.
// (The block-level case is the layouter's own nowrap flag.)
func (l *layouter) markNoWrap(items []*InlineItem) {
	for i := 1; i < len(items); i++ {
		a, b := items[i-1].Node, items[i].Node
		if a == nil || b == nil {
			continue
		}
		anc := commonAncestor(a, b)
		if anc == nil {
			continue
		}
		if st := l.sm[anc]; st != nil && (st.WhiteSpace == css.WSNoWrap || st.WhiteSpace == css.WSPre) {
			items[i].NoWrapBefore = true
		}
	}
}

// commonAncestor returns the nearest element that is a or b or an ancestor
// of both (nil when they share none). markNoWrap (the only caller) calls
// this once per adjacent inline-item pair — once per word/line-item
// boundary, document-wide — so it is the textbook zero-allocation
// tree-LCA (equalize depth, then co-walk comparing pointers) rather than
// the simpler but allocating "build a set of a's ancestors, scan b's
// looking for a hit" approach: measured (BenchmarkCommonAncestor, a
// 16-level-deep tree — real markup nesting depth, not a shallow random-
// attachment tree, which has only O(log n) depth and understates the
// difference) at 1508ns/936B/5 allocs per call for the map version
// against 43.6ns/0B/0 allocs for this one — confirmed against the
// original on 2000 random node pairs over a random tree plus disjoint-
// tree/nil-input edge cases before shipping.
func commonAncestor(a, b *dom.Node) *dom.Node {
	if a == b {
		return a
	}
	if a == nil || b == nil {
		return nil
	}
	da, db := nodeDepth(a), nodeDepth(b)
	for da > db {
		a = a.Parent
		da--
	}
	for db > da {
		b = b.Parent
		db--
	}
	// No nil-check needed here: depth-equalized above, a and b are exactly
	// nodeDepth(a) steps from nil at this point (by nodeDepth's own
	// definition), so this loop's two .Parent steps always reach nil on
	// the SAME iteration for both — the loop condition (a != b, both nil)
	// catches that before the body is ever re-entered with either one
	// already nil.
	for a != b {
		a = a.Parent
		b = b.Parent
	}
	return a
}

// nodeDepth is n's distance from its own tree's root (the root itself is 0).
func nodeDepth(n *dom.Node) int {
	d := 0
	for p := n.Parent; p != nil; p = p.Parent {
		d++
	}
	return d
}

func (l *layouter) collectInlineFrom(nodes []*dom.Node, st *css.Style, pre bool, cw float64) []*InlineItem {
	var items []*InlineItem
	l.beginInlineContext()
	for _, n := range nodes {
		if n.Type == dom.Text {
			l.appendWords(n.Text, st, &items, pre, n.Parent)
		} else {
			cs := l.sm[n]
			if cs == nil {
				cs = st
			}
			l.appendElementInline(n, cs, &items, pre, cw)
		}
	}
	resolveInlineEdges(items)
	l.markNoWrap(items)
	return items
}

func (l *layouter) appendInline(node *dom.Node, st *css.Style, items *[]*InlineItem, pre bool, cw float64) {
	for _, c := range l.renderedChildren(node) {
		if c.Type == dom.Text {
			l.appendWords(c.Text, st, items, pre, node)
			continue
		}
		cs := l.sm[c]
		if cs == nil {
			cs = st
		}
		l.appendElementInline(c, cs, items, pre, cw)
	}
}

func (l *layouter) appendElementInline(el *dom.Node, cs *css.Style, items *[]*InlineItem, pre bool, cw float64) {
	if cs.Display == css.DisplayNone {
		return
	}
	if es := l.sm[el]; es != nil && es.Position.OutOfFlow() {
		// Out-of-flow inline-level box: contributes no inline item, placed later.
		// No simple flow cursor here, so its static position falls back to the
		// containing block origin.
		l.outOfFlow = append(l.outOfFlow, outOfFlowItem{node: el})
		return
	}
	switch {
	case el.Tag == "br":
		*items = append(*items, &InlineItem{LineBreak: true, Style: cs, Node: el})
		// A forced break starts a new line: leading whitespace after it
		// collapses, and any pending margin has nothing left on this line to
		// apply to (same reasoning as the BlockBreak case below).
		l.wsPending, l.wsEmitted, l.pendingMargin = false, false, 0
		l.preCol = 0
	case isReplacedTag(el.Tag):
		// img/svg/canvas, via the SAME isReplacedTag this file's other
		// replaced-element call sites already share — this one used to
		// check the tag names directly, which is exactly how <canvas>'s own
		// addition here was first missed: isReplacedTag said true, but
		// nothing here asked it.
		if w, h, ok := l.replacedSize(el); ok {
			dw, dh := resolvedReplacedSize(cs, w, h, cw)
			sb := 0.0
			if l.wsEmitted && l.wsPending {
				sb = l.m.Measure(" ", cs.FontFamily, cs.FontSize, cs.FontWeight, cs.Italic, cs.ActiveFontFeatures()...)
			}
			sb += l.takeMargin() + cs.Margin.Left
			*items = append(*items, &InlineItem{
				Style: cs, Image: el, Node: el, ImgW: w, ImgH: h,
				Width: dw, Ascent: dh, LineHeight: dh,
				BaselineShift: l.baselineShiftFor(cs),
				SpaceBefore:   sb, decor: l.decor,
			})
			l.wsEmitted, l.wsPending = true, false
			l.pendingMargin += cs.Margin.Right
		}
	default:
		// display:inline-flex is an INLINE-level box (unlike plain flex,
		// which is block-level and goes through the BlockBreak promotion
		// below) that lays out its own content with the flex algorithm — an
		// atomic item like an image or form control, except its "bitmap" is
		// a real nested Box tree rather than opaque pixels or a drawn
		// control. Checked against the raw style map entry for the same
		// nil-is-not-this-display reason as the isBlockLevel check below.
		// Confirmed live on pkg.go.dev: `.go-Breadcrumb li{display:inline-
		// flex}` stacked each breadcrumb item onto its own line (treated as
		// block-level) instead of flowing in a row, because inline-flex and
		// flex previously parsed down to the same Display value, losing the
		// "inline" qualifier entirely.
		if es := l.sm[el]; es != nil && es.Display == css.DisplayInlineFlex {
			// layoutNestedInlineFlex lays out el's OWN content, which reuses
			// this SAME layouter's wsPending/wsEmitted fields for ITS
			// internal text — capture the OUTER context's values (from
			// whatever preceded this element) before that call clobbers
			// them, or a real leading space here was silently lost whenever
			// el's own content ended in a state that reset them.
			wasWsEmitted, wasWsPending := l.wsEmitted, l.wsPending
			box := l.layoutNestedInlineFlex(el, es)
			sb := 0.0
			if wasWsEmitted && wasWsPending {
				sb = l.m.Measure(" ", cs.FontFamily, cs.FontSize, cs.FontWeight, cs.Italic, cs.ActiveFontFeatures()...)
			}
			sb += l.takeMargin() + es.Margin.Left
			*items = append(*items, &InlineItem{
				Style: es, NestedBox: box, Node: el,
				Width: box.W, Ascent: box.H, LineHeight: box.H,
				SpaceBefore: sb, decor: l.decor,
			})
			l.wsEmitted, l.wsPending = true, false
			l.pendingMargin += es.Margin.Right
			return
		}
		// display:inline-block is likewise an INLINE-level atomic box whose
		// content is a genuine nested formatting context — see
		// layoutNestedInlineBlock's own doc comment (found live on
		// en.wikipedia.org: an EMPTY `<span style="display:inline-block;
		// width:1rem;height:1rem">` styled entirely via mask-image, which
		// only ever paints through the real Box path this engine previously
		// never gave a plain display:inline-block element at all).
		if es := l.sm[el]; es != nil && es.Display == css.DisplayInlineBlock {
			wasWsEmitted, wasWsPending := l.wsEmitted, l.wsPending
			box := l.layoutNestedInlineBlock(el, es)
			sb := 0.0
			if wasWsEmitted && wasWsPending {
				sb = l.m.Measure(" ", cs.FontFamily, cs.FontSize, cs.FontWeight, cs.Italic, cs.ActiveFontFeatures()...)
			}
			sb += l.takeMargin() + es.Margin.Left
			*items = append(*items, &InlineItem{
				Style: es, NestedBox: box, Node: el,
				Width: box.W, Ascent: inlineBlockAscent(box, es), LineHeight: box.H,
				SpaceBefore: sb, decor: l.decor,
			})
			l.wsEmitted, l.wsPending = true, false
			l.pendingMargin += es.Margin.Right
			return
		}
		// A genuinely block-level element (display:block/flex/grid/table, or
		// a form control explicitly given one of those) found while
		// collecting INLINE content must be promoted to a real sibling box,
		// not flattened into the surrounding text — see BlockBreak's own doc
		// comment for the CSS 2.1 §9.2.1.1 rule and the real pages this was
		// found on. Recursing into its children here (the old behaviour)
		// skipped its own box entirely: no margins, no background, no
		// flex/grid layout for whatever is inside it. placeInlineSegments
		// (called by every consumer of the items this function fills)
		// strips this sentinel out and places the real node via the normal
		// place()/contents() dispatch, which already handles a block-level
		// form control as an atomic box correctly when reached this way
		// (the same path a form control given display:block as a DIRECT
		// child of a block container already went through).
		//
		// Checked against the RAW style map entry (l.sm[el]), not the cs
		// parameter — cs is the caller's already-substituted "use the
		// parent's style when this element has none" fallback (see
		// appendInline/collectInlineFrom), matching the SAME nil-is-not-
		// block-level convention hasBlockLevelChild and contents()'s own
		// per-child dispatch already use, and the out-of-flow check just
		// above in this very function. Using cs.Display directly would
		// treat "no style resolved for this specific element" as "inherit
		// whatever block-level-ness some ancestor happened to have",
		// corrupting layout for a node with a genuinely unresolved style.
		if es := l.sm[el]; es != nil && isBlockLevel(es.Display) {
			*items = append(*items, &InlineItem{BlockBreak: el, Style: cs})
			// The promoted block starts its own anonymous box/line (see
			// placeInlineSegments), so any whitespace pending before it must
			// not carry across as a phantom leading space on the FIRST word
			// of the run that resumes after it — the same reset the "br"
			// case above already applies for the identical reason. Any
			// pending margin (from a preceding sibling's margin-right) is
			// dropped the same way: nothing remains on this line to apply it
			// to once a hard block break ends it.
			l.wsPending, l.wsEmitted, l.pendingMargin = false, false, 0
			l.preCol = 0
			return
		}
		// A form control defaults to display:inline (see css/ua.go) and so is
		// laid out HERE, as a child of whatever block contains it — the
		// common case (an <input> inside a <div>/<label>/<form>). It is
		// still an atomic box like img/svg, just sized differently (no
		// intrinsic bitmap — formControlSize resolves explicit CSS or a
		// UA-shaped default). cw is this function's own parameter (see the
		// doc comment above collectInline), threaded down from whatever real
		// containing width the caller's OWN layout pass has resolved — a
		// percentage width/height on a form control reached through ordinary
		// inline collection (e.g. caniuse.com's own `.ciu-search__input
		// {width:40%}`, previously always resolving to the UA-shaped default
		// regardless of the input's real container, effectively invisible at
		// a few pixels wide) now resolves against it exactly like the
		// display:block-routed form-control branch above already could.
		if isFormControlTag(el.Tag) {
			if el.Tag == "input" && strings.EqualFold(el.Attr["type"], "hidden") {
				return
			}
			w, h := l.formControlSize(el, cs, cw)
			sb := 0.0
			if l.wsEmitted && l.wsPending {
				sb = l.m.Measure(" ", cs.FontFamily, cs.FontSize, cs.FontWeight, cs.Italic, cs.ActiveFontFeatures()...)
			}
			sb += l.takeMargin() + cs.Margin.Left
			label := l.buttonLabel(el)
			var leadingIcon, icon *dom.Node
			if el.Tag == "button" {
				leadingIcon, icon, _, _, _, _ = l.buttonIcons(el)
				if label == "" && icon == nil && leadingIcon != nil {
					// See the mirror comment at contents()'s own identical
					// normalisation above.
					icon, leadingIcon = leadingIcon, nil
				}
			}
			*items = append(*items, &InlineItem{
				Style: cs, FormControl: el, Node: el,
				Width: w, Ascent: h, LineHeight: h,
				SpaceBefore: sb, Label: label, Icon: icon, LeadingIcon: leadingIcon, decor: l.decor,
			})
			l.wsEmitted, l.wsPending = true, false
			l.pendingMargin += cs.Margin.Right
			return
		}
		// A plain inline element contributes no box of its own — its margin
		// is instead space around wherever its content ends up: margin-left
		// as leading space before its first descendant InlineItem,
		// margin-right as trailing space before whatever InlineItem follows
		// it (see pendingMargin's own doc comment). Adjacent inline margins
		// simply add up rather than collapsing, matching real CSS and
		// falling out naturally here since pendingMargin only ever
		// accumulates between takeMargin() calls.
		//
		// A plain inline element DOES, however, generate a box for its own
		// background, border and padding — one fragment per line box it
		// spans. pushDecor records it for every item collected inside it; the
		// horizontal edges it reserves in the line, and the fragment geometry
		// a painter needs, both fall out of that chain (resolveInlineEdges,
		// placeLine).
		l.pendingMargin += cs.Margin.Left
		saved := l.decor
		l.decor = l.pushDecor(el, cs)
		l.appendInline(el, cs, items, pre || cs.WhiteSpace == css.WSPre, cw)
		l.decor = saved
		l.pendingMargin += cs.Margin.Right
	}
}

func (l *layouter) appendWords(text string, st *css.Style, items *[]*InlineItem, pre bool, origin *dom.Node) {
	// Every text node reaches an item through here, which is why the
	// rendering-time case change belongs here: measurement below and paint
	// downstream then see one and the same string.
	text = applyTextTransform(text, st)
	asc, lh := l.lineMetricsFor(st)
	// The white-space value governing this text (CSS Text 3 §3) is that of
	// the element directly containing it, already inherited through its
	// ancestors — so a white-space:normal span inside a <pre> collapses, as
	// in a browser. (pre, the enclosing block's flag, no longer decides here;
	// it still drives the block's own no-wrap placement.)
	ws := st.WhiteSpace
	switch ws {
	case css.WSPreWrap, css.WSBreakSpaces:
		l.appendPreservedWrapping(text, st, items, origin, asc, lh, ws == css.WSBreakSpaces)
		return
	case css.WSPreLine:
		// Spaces collapse as in normal, but every newline is a forced break
		// (§4.1.1/§4.1.2: segment breaks are preserved). Spaces around the
		// break are removed: the next line starts afresh.
		for i, seg := range strings.Split(text, "\n") {
			if i > 0 {
				*items = append(*items, &InlineItem{LineBreak: true, Style: st, Node: origin})
				l.wsPending = false
			}
			l.appendCollapsed(seg, st, items, origin, asc, lh)
		}
		return
	}
	if ws == css.WSPre {
		for i, seg := range strings.Split(text, "\n") {
			if i > 0 {
				*items = append(*items, &InlineItem{LineBreak: true, Style: st, Node: origin})
				l.preCol = 0
			}
			ts := 8
			if st != nil {
				ts = st.TabSize
			}
			seg = l.expandTabs(seg, ts)
			if seg == "" {
				continue
			}
			*items = append(*items, &InlineItem{
				Text:        seg,
				Style:       st,
				Node:        origin,
				Width:       l.m.Measure(seg, st.FontFamily, st.FontSize, st.FontWeight, st.Italic, st.ActiveFontFeatures()...) + letterSpacingWidth(seg, st),
				SpaceBefore: l.takeMargin(),
				Ascent:      asc,
				LineHeight:  lh,
				decor:       l.decor,
			})
		}
		return
	}
	l.appendCollapsed(text, st, items, origin, asc, lh)
}

// appendPreservedWrapping appends text whose spaces and newlines are
// preserved but which may wrap (CSS Text 3 §3: pre-wrap, break-spaces).
// Each newline is a forced break; within a line, leading spaces stay part of
// the first word (indentation survives a wrap-free line start), and each
// following run of spaces is a soft wrap opportunity at its end (§5.1).
// Under pre-wrap the run becomes the next word's SpaceBefore — measured at
// its real width, and, like any SpaceBefore, not counted at a line start or
// end, which is how preserved spaces at the end of a line hang (§4.1.2).
// Under break-spaces the spaces never hang: they stay in the previous word's
// width and the next word carries BreakBefore. (Breaking between two spaces
// of one run, which break-spaces also allows, is not modelled.)
func (l *layouter) appendPreservedWrapping(text string, st *css.Style, items *[]*InlineItem, origin *dom.Node, asc, lh float64, breakSpaces bool) {
	measure := func(s string) float64 {
		return l.m.Measure(s, st.FontFamily, st.FontSize, st.FontWeight, st.Italic, st.ActiveFontFeatures()...) + letterSpacingWidth(s, st)
	}
	isBlank := func(c byte) bool { return c == ' ' || c == '\t' }
	for li, seg := range strings.Split(text, "\n") {
		if li > 0 {
			*items = append(*items, &InlineItem{LineBreak: true, Style: st, Node: origin})
			l.preCol = 0
		}
		seg = l.expandTabs(seg, st.TabSize)
		i, first := 0, true
		for i < len(seg) {
			// [spaces][word]
			s := i
			for i < len(seg) && isBlank(seg[i]) {
				i++
			}
			spaces := seg[s:i]
			w := i
			for i < len(seg) && !isBlank(seg[i]) {
				i++
			}
			word := seg[w:i]
			if breakSpaces {
				// The spaces after the word belong to it.
				e := i
				for e < len(seg) && isBlank(seg[e]) {
					e++
				}
				word, i = seg[w:e], e
			}
			it := &InlineItem{Style: st, Node: origin, Ascent: asc, LineHeight: lh, decor: l.decor}
			switch {
			case first && word == "" && !breakSpaces:
				continue // a line of only spaces: they all hang (pre-wrap)
			case first:
				it.Text = spaces + word // leading indentation is content
				it.SpaceBefore = l.takeMargin()
			case breakSpaces:
				it.Text = word
				it.BreakBefore = true
			default:
				if word == "" {
					continue // trailing spaces of the line hang
				}
				it.Text = word
				it.SpaceBefore = measure(spaces)
			}
			it.Width = measure(it.Text)
			*items = append(*items, it)
			first = false
		}
	}
	l.wsEmitted = true
	l.wsPending = false
}

// appendCollapsed appends text under white-space collapsing (normal, nowrap,
// and each line of pre-line): runs of white space become one space between
// words, which is a soft wrap opportunity.
func (l *layouter) appendCollapsed(text string, st *css.Style, items *[]*InlineItem, origin *dom.Node, asc, lh float64) {
	space := l.m.Measure(" ", st.FontFamily, st.FontSize, st.FontWeight, st.Italic, st.ActiveFontFeatures()...)
	// Words split on collapsible whitespace ONLY (isSpace) — never on
	// strings.Fields' unicode.IsSpace, which also splits on the no-break
	// space U+00A0. A no-break space is part of its word: it is drawn at its
	// own width and never breaks (a French "428 630,96 €", a "15.2.1.  100"
	// table-of-contents entry, confirmed live on rfc-editor.org where the
	// dropped spaces glued "." to "100" in the PDF export).
	words := strings.FieldsFunc(text, isSpace)
	if len(words) == 0 {
		// A whitespace-only (or empty) text node between inline content carries a
		// single collapsible space to the next word — unless nothing has been
		// emitted yet, in which case leading whitespace collapses to nothing.
		if text != "" {
			l.wsPending = true
		}
		return
	}
	// Leading whitespace of this run is a collapsible space before its first word.
	if isSpace(rune(text[0])) {
		l.wsPending = true
	}
	for i, w := range words {
		sb := 0.0
		if i > 0 {
			sb = space // whitespace between words within a run collapses to one space
		} else if l.wsEmitted && l.wsPending {
			sb = space // a boundary space — but never a leading indent on the first item
		}
		if i == 0 {
			sb += l.takeMargin()
		}
		*items = append(*items, &InlineItem{
			Text:        w,
			Style:       st,
			Node:        origin,
			Width:       l.m.Measure(w, st.FontFamily, st.FontSize, st.FontWeight, st.Italic, st.ActiveFontFeatures()...) + letterSpacingWidth(w, st),
			SpaceBefore: sb,
			Ascent:      asc,
			LineHeight:  lh,
			decor:       l.decor,
		})
		l.wsEmitted = true
		l.wsPending = false
	}
	// Trailing whitespace defers a space to whatever inline content comes next.
	if isSpace(rune(text[len(text)-1])) {
		l.wsPending = true
	}
}

// isSpace reports whether r is ASCII whitespace subject to CSS whitespace
// collapsing (space, tab, newline, carriage return, form feed).
func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f'
}

// expandTabs replaces each tab of a preserved-whitespace segment with the
// spaces that reach the next tab stop, counting columns from the start of
// the line (preCol persists across the segments that share a line — a
// `<span>` in the middle of a `<pre>` line — and resets at each line
// break). A tab left in the text has no glyph: the measurer gave it no
// width while a PDF exporter drew it as the font's .notdef box, so the
// text after it overran its neighbour by one box (confirmed live on
// pkg.go.dev's source listings: "= 100 // RFC" printed as "= 100// RFC"
// behind a tofu box).
//
// tabSize is the element's own CSS `tab-size` (INHERITED; 8 is the CSS
// initial value, not a hardcoded assumption — see css.Style.TabSize's own
// doc comment). Confirmed live (round 91): pkg.go.dev's own
// `pre,textarea.code{tab-size:4}` on its real, tab-indented Go source
// samples — this function previously ignored the property entirely and
// always expanded to 8, doubling the real indentation on every such page.
func (l *layouter) expandTabs(seg string, tabSize int) string {
	if !strings.ContainsRune(seg, '\t') {
		l.preCol += utf8.RuneCountInString(seg)
		return seg
	}
	var b strings.Builder
	for _, r := range seg {
		if r != '\t' {
			b.WriteRune(r)
			l.preCol++
			continue
		}
		if tabSize <= 0 {
			continue // CSS Text 3: tab-size:0 (or an unresolved property) renders no tab at all
		}
		n := tabSize - l.preCol%tabSize
		b.WriteString(strings.Repeat(" ", n))
		l.preCol += n
	}
	return b.String()
}

// lineMetricsFor returns the ascent and line height for a style, honouring an
// explicit line-height (which sets the line box height, centring the font's
// natural height within it).
func (l *layouter) lineMetricsFor(st *css.Style) (ascent, lineHeight float64) {
	asc, fh := l.m.Metrics(st.FontFamily, st.FontSize, st.FontWeight, st.Italic)
	lh, ok := st.LineHeight.Resolve(st.FontSize)
	if !ok {
		return asc, fh
	}
	// Distribute the extra (or negative) leading equally above and below the
	// font's natural box (CSS half-leading), so the baseline stays centred.
	return asc + (lh-fh)/2, lh
}

// baselineShiftFor returns how far DOWN a replaced item's default
// baseline-aligned position (its bottom margin edge on the line's baseline)
// must move to honour st's `vertical-align`. Only VAlignTextBottom currently
// has an effect (see css.Style.VerticalAlign's own doc comment for scope):
// "text-bottom" aligns the item's bottom edge with the BOTTOM OF THE FONT's
// own em-box, i.e. one descent below the baseline — the raw font metrics
// (not lineMetricsFor's half-leading-adjusted ones, which describe the
// USED line box, not the font itself) give exactly that descent as fh-asc.
func (l *layouter) baselineShiftFor(st *css.Style) float64 {
	if st.VerticalAlign != css.VAlignTextBottom {
		return 0
	}
	asc, fh := l.m.Metrics(st.FontFamily, st.FontSize, st.FontWeight, st.Italic)
	return fh - asc
}

// letterSpacingWidth returns how much wider text is than the Measurer's own
// (letter-spacing-unaware) advance reports, for st.LetterSpacing added after
// EVERY character of text — including the last, matching real browsers (see
// css.Style.LetterSpacing's own doc comment for the confirmed real need and
// its documented scope: only this, the line-wrapping width, and paint.
// drawText's own per-glyph loop apply it).
func letterSpacingWidth(text string, st *css.Style) float64 {
	if st.LetterSpacing == 0 {
		return 0
	}
	return float64(utf8.RuneCountInString(text)) * st.LetterSpacing
}

// isReplacedTag reports whether an element is a replaced box laid out at an
// intrinsic size (a raster/SVG <img>, an inline <svg> rasterised upstream, a
// <canvas>, or an <iframe> — the latter two sized from their own
// width/height IDL attributes rather than anything decoded).
func isReplacedTag(tag string) bool {
	return tag == "img" || tag == "svg" || tag == "canvas" || tag == "iframe"
}

// isFormControlTag reports whether an element is a form control laid out as
// its own atomic box (see the contents() branch above) rather than through
// its DOM children.
func isFormControlTag(tag string) bool {
	switch tag {
	case "input", "button", "select", "textarea":
		return true
	}
	return false
}

// formControlSize resolves a form control's used box size: an explicit
// non-auto CSS width/height first (percentages resolved against cw, the
// same containing-block basis an ordinary block uses), else a UA default
// sized to its kind — close enough to a real browser's own defaults for the
// controls a login-shaped form actually uses. A button-like control (an
// <input type=button/submit/reset>, or a <button>) sizes to fit its own
// label text plus padding, the same way a real browser's default
// (intrinsic, content-sized) button does.
func (l *layouter) formControlSize(node *dom.Node, st *css.Style, cw float64) (w, h float64) {
	if !st.Width.Auto {
		w = st.Width.Resolve(cw)
	}
	if !st.Height.Auto {
		h = st.Height.Resolve(cw)
	}
	if w > 0 && h > 0 {
		return w, h
	}
	dw, dh := l.formControlDefaultSize(node, st)
	if w <= 0 {
		w = dw
	}
	if h <= 0 {
		h = dh
	}
	return w, h
}

// formControlPadX/Y are the button-like controls' label padding (matching
// typical UA default button padding closely enough to look intentional).
const formControlPadX, formControlPadY = 12.0, 6.0

// buttonIconGap is the horizontal gap between a button's text label and its
// trailing icon (see buttonIcon), approximating github.com's own real
// margin-left:4px between a nav dropdown's label and its caret. Shared by
// name only (paint has its own identical constant, paintFormControl's
// buttonIconGap) — the two packages don't share layout constants directly,
// so both must be kept in sync by hand if this value ever changes.
const buttonIconGap = 4.0

// formControlDefaultSize is called only for a tag isFormControlTag already
// accepted (input/button/select/textarea), so its outer switch's every real
// case is covered by construction; w/h are named returns assigned by
// whichever case matches and returned once at the bottom, rather than each
// case returning directly, so that one line — not an unreachable trailing
// fallback — is what a coverage tool sees every call flow through.
func (l *layouter) formControlDefaultSize(node *dom.Node, st *css.Style) (w, h float64) {
	textHeight := st.FontSize + 10 // ~ real UA text-input default height at common font sizes
	switch node.Tag {
	case "input":
		switch strings.ToLower(node.Attr["type"]) {
		case "checkbox", "radio":
			w, h = 13, 13
		case "button", "submit", "reset":
			w, h = l.buttonSize(controlLabel(node), st)
		default: // text, email, password, search, tel, url, number, date, …
			w, h = 170, textHeight
		}
	case "button":
		// Unlike <input type=button/submit> (a real UA default label, see
		// controlLabel), a <button> tag with no visible text renders with
		// NO label at all in every major browser — an icon-only button
		// (e.g. pkg.go.dev's search-submit button, an <img>/<svg> child with
		// no text) sizes to its icon's own intrinsic size plus padding, the
		// same box a real browser gives it, rather than the padding-only
		// floor a fabricated empty label would leave (see buttonIcon).
		label := l.buttonLabel(node)
		leading, trailing, lw, lh, tw, th := l.buttonIcons(node)
		switch {
		case label == "" && leading != nil:
			// buttonIcons only ever populates "before" when no visible text
			// preceded it (see its seenText walk) — so an empty label (which
			// requires every text node in the same subtree to be whitespace-
			// only) can NEVER leave trailing populated instead: label=="" and
			// trailing!=nil is not a reachable combination, only this one is.
			w, h = lw+2*formControlPadX, lh+2*formControlPadY
		case label != "" && (leading != nil || trailing != nil):
			// Text label plus a leading and/or trailing icon — github.com's
			// own Primer "<> Code ▾" button has BOTH at once (round 92); its
			// nav dropdown triggers (round 85, "Platform▾") have only a
			// trailing one. Width is the label's own measured width plus a
			// fixed gap (buttonIconGap, shared with paint's own drawing of
			// the same layout) on each side that has an icon, plus that
			// icon's own width; height is the tallest of the text's own
			// line height and either icon's height.
			labelW := l.m.Measure(label, st.FontFamily, st.FontSize, st.FontWeight, st.Italic, st.ActiveFontFeatures()...)
			w = labelW + 2*formControlPadX
			lineH := st.FontSize
			if leading != nil {
				w += lw + buttonIconGap
				if lh > lineH {
					lineH = lh
				}
			}
			if trailing != nil {
				w += tw + buttonIconGap
				if th > lineH {
					lineH = th
				}
			}
			h = lineH + 2*formControlPadY
		default:
			// No icon at all, or an ambiguous icon-only case (both sides
			// present with no text — no confirmed real need): the plain
			// padding-only sizing, same as a labelless, icon-less button.
			w, h = l.buttonSize(label, st)
		}
	case "select":
		// A real <select> sizes itself to its WIDEST option's label, not a
		// flat default — matching the common cross-engine pattern (e.g.
		// WebKit's RenderMenuList::updateOptionsWidth), read from that
		// engine's own source rather than assumed, so the control does not
		// visually resize as a different option becomes selected. The flat
		// text-input default (170) is unrelated to any option's own size —
		// it applies ONLY to a <select> with no options to measure at all,
		// never as a floor that a real, narrower set of options gets
		// clamped up to.
		h = textHeight
		labels := selectOptionLabels(node)
		if len(labels) == 0 {
			w = 170
			break
		}
		for _, label := range labels {
			if lw := l.m.Measure(label, st.FontFamily, st.FontSize, st.FontWeight, st.Italic, st.ActiveFontFeatures()...) + 2*formControlPadX; lw > w {
				w = lw
			}
		}
	case "textarea":
		w, h = 200, 60
	}
	return w, h
}

// buttonSize sizes a button-like control to fit label at st's font, plus
// padding — an intrinsic, content-sized box, matching how a real browser's
// unstyled <button>/submit input sizes itself (unlike a plain text input,
// which gets a fixed UA default width regardless of content).
func (l *layouter) buttonSize(label string, st *css.Style) (float64, float64) {
	tw := l.m.Measure(label, st.FontFamily, st.FontSize, st.FontWeight, st.Italic, st.ActiveFontFeatures()...)
	return tw + 2*formControlPadX, st.FontSize + 2*formControlPadY
}

// controlLabel returns an <input type=button/submit/reset>'s visible label:
// its value attribute if set, else the type-appropriate UA default text.
func controlLabel(n *dom.Node) string {
	if v, ok := n.Attribute("value"); ok && v != "" {
		return v
	}
	switch strings.ToLower(n.Attr["type"]) {
	case "reset":
		return "Reset"
	default: // submit and button both default to "Submit" in every major UA
		return "Submit"
	}
}

// buttonLabel returns a <button>'s rendered label: the concatenation of its
// VISIBLE (non-display:none) descendant text, in document order. A <button>
// is laid out as an atomic box in this engine (see the isFormControlTag
// branch above) rather than as a real container of child boxes, so its
// label has always come from dom.TextContent — but that walk has no notion
// of computed style and includes text under a display:none descendant too.
// That is not hypothetical: GitHub's site-header search trigger nests a
// responsive text label next to a keyboard-shortcut hint ("/"), each shown
// only at a different breakpoint via `display:none`/`display:block` on
// nested spans/kbd — dom.TextContent concatenated both into a single
// "Search/" label at every width, real browsers show only whichever one (if
// either) is not display:none. This mirrors dom.TextContent's own recursive
// walk (see dom/mutate.go), just pruning a display:none element's entire
// subtree instead of recursing into it.
func (l *layouter) buttonLabel(n *dom.Node) string {
	var b strings.Builder
	l.appendVisibleText(n, &b)
	return strings.TrimSpace(b.String())
}

func (l *layouter) appendVisibleText(n *dom.Node, b *strings.Builder) {
	for _, c := range n.Children {
		switch c.Type {
		case dom.Text:
			b.WriteString(c.Text)
		case dom.Element:
			if cs := l.sm[c]; cs != nil && cs.Display == css.DisplayNone {
				continue
			}
			l.appendVisibleText(c, b)
		}
	}
}

// buttonIcons returns a "button"-tag node's own leading and/or trailing
// icon (an img/svg found respectively before/after the button's own visible
// text, in document order) and their used sizes. Searches ALL descendants,
// not just direct children — real markup commonly wraps an icon in a
// non-replaced wrapper element (confirmed live, round 92: github.com's own
// Primer `<button><span data-component="leadingVisual"><svg .../></span>
// <span>Code</span><span data-component="trailingVisual"><svg .../></span>
// </button>` — a WYSIWYG-generated wrapper span this engine has no reason to
// special-case by class name, so the split is purely "before the text" vs
// "after the text", the same signal a real browser's own layout would use
// were it asked the same question). This is the same real "Code" button
// that motivated the two-icon case: github.com's nav dropdown triggers
// (round 85, "Platform▾" — a single TRAILING icon) established the
// label+icon shape; the Code button additionally has a LEADING icon,
// alongside the pkg.go.dev-style icon-ONLY button (no text at all, so
// every icon found counts as "leading" by this same rule, with no trailing
// side — callers needing the icon-only shape read whichever of the two
// returned nodes is non-nil). Fires regardless of whether the button also
// has visible text — see InlineItem.Icon/LeadingIcon's own doc comment for
// how callers use the label they already have to pick a drawing shape. A
// side reports a nil node and zero size when it has no img/svg at all, MORE
// than one on that SAME side (ambiguous — no confirmed real case mixes two
// icons on one side), or its lone candidate's size never resolved (e.g. its
// fetch failed or budget was exceeded); the OTHER side is resolved
// independently and unaffected by that.
func (l *layouter) buttonIcons(node *dom.Node) (leading, trailing *dom.Node, lw, lh, tw, th float64) {
	seenText := false
	var before, after []*dom.Node
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		for _, c := range n.Children {
			if cs := l.sm[c]; cs != nil && cs.Display == css.DisplayNone {
				continue
			}
			switch c.Type {
			case dom.Text:
				if strings.TrimSpace(c.Text) != "" {
					seenText = true
				}
			case dom.Element:
				if isReplacedTag(c.Tag) {
					if seenText {
						after = append(after, c)
					} else {
						before = append(before, c)
					}
					continue // an <img>/<svg> is atomic; never descend into its own children
				}
				walk(c)
			}
		}
	}
	walk(node)
	if len(before) == 1 {
		if w, h := l.imageSize(before[0]); w > 0 && h > 0 {
			leading, lw, lh = before[0], w, h
		}
	}
	if len(after) == 1 {
		if w, h := l.imageSize(after[0]); w > 0 && h > 0 {
			trailing, tw, th = after[0], w, h
		}
	}
	return
}

// imageSize returns a replaced element's natural size: the loaded one, else
// what its width and height attributes say, 0 for a dimension nothing gives.
func (l *layouter) imageSize(el *dom.Node) (float64, float64) {
	if el.Tag == "canvas" {
		// HTML Standard §4.12.5: the natural size is the numeric value of the
		// attributes, whether or not a script has drawn a bitmap yet.
		return l.cssPx(float64(dom.CanvasWidth(el))), l.cssPx(float64(dom.CanvasHeight(el)))
	}
	if l.imgSize != nil {
		if wh, ok := l.imgSize[el]; ok {
			return wh[0], wh[1]
		}
	}
	w, h := attrFloat(el, "width"), attrFloat(el, "height")
	if el.Tag == "iframe" {
		// HTML Standard §4.8.5: an <iframe> with no width/height content
		// attribute defaults to 300x150 CSS pixels — unlike <img>, which has
		// no intrinsic size at all to fall back to when nothing is loaded.
		if w <= 0 {
			w = 300
		}
		if h <= 0 {
			h = 150
		}
	}
	return l.cssPx(w), l.cssPx(h)
}

// resolvedReplacedSize computes a replaced element's (img/svg) DISPLAY size
// from its own CSS width/height/max-width, resolved against cw — the REAL
// available containing width at this exact point in layout. This is
// something the pre-layout image-loading step (images.go) cannot do: it only
// knows the page's viewport width, not any nested container's narrower one,
// so it sizes a percentage width against the viewport and otherwise leaves
// the image at its full loaded resolution. Confirmed live on
// github.com/golang/go's own README: `<img style="max-width:100%">` sits in
// a ~646px-wide article column on a 1024px-wide page — the loader's own
// viewport-relative sizing left the image at its full ~1262px intrinsic
// width, overflowing the article and misaligning everything below it.
// iw,ih is the element's own loaded/intrinsic size; returns it UNCHANGED
// when nothing constrains it, matching prior behaviour exactly for the —
// overwhelmingly common — no-CSS-size case.
//
// Implements CSS 2.1 §10.3.2's own numbered rules for an inline replaced
// element's used width, read verbatim rather than assumed symmetric: rule 2
// covers width:auto with an explicit height ("used width = used height *
// intrinsic ratio") — the case this function got wrong before this fix,
// always returning the UNSCALED intrinsic width paired with the explicit
// height instead of deriving width from the ratio (found via issue #226,
// reported against a real A0 poster export through go-pdfkit/html2pdf).
// §10.6.2's mirror-image rule (height:auto, explicit width → derive height
// from width via the ratio) was already correct — that's the pre-existing
// "found missing (round 90)" fix below, for tailwindcss.com's gallery
// `<img>`s setting BOTH `w-full` AND `h-40` independently, which needs BOTH
// dimensions to win outright with no ratio involved at all once both are
// explicit — this function must tell "width explicit, height explicit"
// (return both, no ratio) apart from "width auto, height explicit" (derive
// width), which the pre-fix code conflated into a single check on height
// alone. A percentage height is NOT resolved (deliberately, matching
// `max-width`'s own containing-block requirement above) — no containing-block
// HEIGHT is available/meaningful at this call site, unlike width's own `cw`
// parameter — and `max-height` has no confirmed real caller yet either.
//
// The ratio is that of the style's aspect-ratio when it gives one, else the
// natural one (replacedRatio). An element with a zero natural dimension
// (`<canvas width="0">`) and no aspect-ratio has no ratio: an auto dimension is then the natural one, whatever the other is.
func resolvedReplacedSize(st *css.Style, iw, ih, cw float64) (float64, float64) {
	if st == nil {
		return iw, ih
	}
	rw, rh, ratio := replacedRatio(st, iw, ih)
	heightExplicit := explicitPxHeight(st)
	w := iw
	switch {
	case !st.Width.Auto && (!st.Width.IsPercent || cw > 0):
		w = max(st.Width.Resolve(cw), 0) // `width: 0` is a width too
	case st.Width.Auto && heightExplicit && ratio:
		// §10.3.2 rule 2: width auto, height not auto, ratio present.
		w = st.Height.Px * rw / rh
	}
	if !st.MaxWidth.Auto && (!st.MaxWidth.IsPercent || cw > 0) {
		w = min(w, max(st.MaxWidth.Resolve(cw), 0))
	}
	if heightExplicit {
		return w, st.Height.Px
	}
	if !ratio || w == rw && ih == rh {
		return w, ih // no ratio, or the natural size as it is
	}
	return scaledToWidth(w, rw, rh)
}

// attrFloat reads a size attribute: 0 when there is none, or when it is not a
// size. ParseFloat takes "Inf" and "NaN", which would spread to every box
// around the element, so what no 32-bit integer can hold is not a size either.
func attrFloat(el *dom.Node, name string) float64 {
	v, ok := el.Attribute(name)
	if !ok {
		return 0
	}
	v = strings.TrimSuffix(strings.TrimSpace(v), "px")
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || !(math.Abs(f) <= math.MaxInt32) {
		return 0
	}
	return f
}

// layoutInline breaks items into lines and positions them, honouring text-align
// and any floats intruding into each line's vertical band. cx/cw are the content
// origin x and width; y is the top of the first line. Returns lines and the
// bottom y after the last line.
func (l *layouter) layoutInline(items []*InlineItem, st *css.Style, cx, cw, y float64, nowrap bool) ([]*LineBox, float64) {
	fbAsc, fbH := l.lineMetricsFor(st)
	if nowrap {
		lines := WrapItems(items, math.MaxFloat32)
		if st.TextOverflowEllipsis && st.OverflowX.Clips() {
			for _, line := range lines {
				l.truncateLineWithEllipsis(line, st, cw)
			}
		}
		return lines, placeSimpleLines(lines, cx, cw, y, st, fbH, fbAsc)
	}

	// text-wrap:balance re-breaks a short, float-free run at the narrowest
	// width that still uses the SAME number of lines as an ordinary greedy
	// wrap (see balanceWidth's own doc comment) — scoped to no floats at all
	// anywhere in the document yet, since a per-line float-narrowed width
	// (the general case just below) has no single "cw" this fast path could
	// binary-search against. Confirmed live (round 93): tailwindcss.com's own
	// hero `<h1 class="text-balance">` heading, never inside a floated
	// column in this corpus.
	if st.TextWrapBalance && len(l.floats.lefts) == 0 && len(l.floats.rights) == 0 {
		if n := len(WrapItems(items, cw)); n > 1 && n <= 10 {
			lines := WrapItems(items, balanceWidth(items, cw, n))
			if len(lines) == n { // defensive: binary search must preserve n
				return lines, placeSimpleLines(lines, cx, cw, y, st, fbH, fbAsc)
			}
		}
	}

	var lines []*LineBox
	cursor := y
	rest := items
	guardH := math.Max(fbH, 1)
	for len(rest) > 0 {
		left, right := l.floats.available(cursor, cursor+guardH, cx, cx+cw)
		avail := right - left // available() guarantees right >= left
		line, consumed := wrapOneLine(rest, avail)
		if consumed == 0 {
			if ny := l.floats.nextEdge(cursor, cx, cx+cw); ny > cursor {
				cursor = ny
				continue
			}
			if head, tail, ok := l.splitOverlongWord(rest, avail); ok {
				// rest[0] is guaranteed to be the non-fitting item here: a
				// leading LineBreak would already have made wrapOneLine
				// return consumed==1 above, never 0.
				rest = append([]*InlineItem{head, tail}, rest[1:]...)
				continue
			}
			line, consumed = forceOne(rest)
		}
		rest = rest[consumed:]
		lineH, baseline, used := lineMetrics(line, fbH, fbAsc)
		placeLine(line, alignOffsetIn(st.TextAlign, left, right, used), cursor, baseline)
		line.X, line.Y, line.W, line.H = left, cursor, right-left, lineH
		lines = append(lines, line)
		cursor += lineH
		// A `<br>` with nothing after it (brokeAtEnd, rest now empty) does NOT
		// open a further, visibly-empty line of its own — confirmed live
		// (round 97): go.dev/blog's own `<span class="author">…<br></span>`
		// markup ends every post title with a trailing break, and real Chrome
		// gives it no extra height at all. Each EARLIER break in a run still
		// gets its own real empty line exactly as before (wrapOneLine already
		// returned an empty `line` for it, appended above on ITS OWN loop
		// iteration) — only the break that is genuinely the LAST thing in the
		// whole run, with no further content to end up on a following line,
		// is suppressed here.
	}
	// A truly empty inline box (no items) yields no lines and stays zero-height;
	// any items always produce at least one line above.
	return lines, cursor
}

// fitEpsilon is how far past its line a run of text may reach and still count as
// fitting: a sixty-fourth of a pixel, the precision of the layout units (LayoutUnit)
// a browser measures in. A box sized to its content (an inline-block, a float, a
// table cell: shrink-to-fit, CSS Sizing 3 §5) is given the max-content width of
// its text, which is a sum of glyph advances plus the box's edges taken off again;
// the line then measures the same text a second time, and the two sums differ by
// the last bit of a float64. Without a tolerance a word that fills its box exactly
// does not fit it, and is broken inside (overflow-wrap, as gaia's `chapter` in
// `code{display:inline-block}`: "chapte" and "r") or sent to a line of its own.
const fitEpsilon = 1.0 / 64

// wrapOneLine greedily fills one line from items within maxW, stopping at a
// forced break. Returns the line and how many items it consumed (incl. a
// consumed LineBreak). A leading item — or an unbreakable glued run (see
// glueRun in linebreak.go) — wider than maxW is not taken (consumed==0) so the
// caller can try to drop past a float first; if that doesn't help either, the
// caller's forceOne places just the run's first item, splitting the run only
// as an overflow-of-last-resort, never as an ordinary wrap point.
func wrapOneLine(items []*InlineItem, maxW float64) (line *LineBox, consumed int) {
	line = &LineBox{}
	w := 0.0
	i := 0
	for i < len(items) {
		it := items[i]
		if it.LineBreak {
			i++
			return line, i
		}
		// An inline element's own leading/trailing border+padding is part of
		// what the item occupies on the line (see InlineItem.padLead), so it
		// counts toward the break decision exactly like the word's own width —
		// glueRun folds every item's own padLead/Width/padTrail into runW.
		j, runW := glueRun(items, i)
		add := runW
		if len(line.Items) > 0 {
			add += it.SpaceBefore
		}
		if len(line.Items) > 0 && w+add > maxW+fitEpsilon {
			return line, i
		}
		if len(line.Items) == 0 && runW > maxW+fitEpsilon {
			return line, i
		}
		line.Items = append(line.Items, items[i:j]...)
		w += add
		i = j
	}
	return line, i
}

// forceOne places exactly the first non-break item (overflowing) on a line.
func forceOne(items []*InlineItem) (*LineBox, int) {
	line := &LineBox{}
	i := 0
	for i < len(items) && items[i].LineBreak {
		i++
	}
	if i < len(items) {
		line.Items = append(line.Items, items[i])
		i++
		// Items white-space forbids breaking between (NoWrapBefore) stay
		// together: a nowrap run overflows the line as a whole, as in a
		// browser, rather than being torn apart one word per line.
		for i < len(items) && !items[i].LineBreak && items[i].NoWrapBefore {
			line.Items = append(line.Items, items[i])
			i++
		}
	}
	return line, i
}

// splitOverlongWord attempts to split items[0] — always a non-break item that
// does not fit maxW even alone, the same one forceOne would otherwise place
// whole; layoutInline only ever calls this right before falling through to
// forceOne, after wrapOneLine has already returned consumed==0, which only
// happens once it has confirmed items[0] itself is not a LineBreak and does
// not fit (see wrapOneLine's own "len(line.Items) == 0 && runW > maxW"
// check) — into a prefix that fits within maxW and a suffix that continues
// as its own item, when that item's own style requests it
// (css.Style.BreaksOverlongWords — word-break:break-all, or overflow-wrap/
// word-wrap:break-word/anywhere).
//
// It returns ok=false — leaving the caller to fall through to forceOne's
// ordinary overflow — when items[0] is not a splittable text item at all (an
// image, a form control, a nested box), when it is part of a glued run of
// more than one item (see glueRun's own doc comment: splitting WITHIN a run
// like `152,3<sup>†</sup>` has no confirmed real-world trigger, unlike a
// single long "word" — the evidenced case this models), when its style does
// not request this, or when it has fewer than two runes (nothing to split
// off).
//
// The returned head keeps at least one rune even when maxW is smaller than
// that rune's own width, guaranteeing forward progress: the caller's loop
// would otherwise retry the same unsplit item forever. head keeps the
// original item's own leading edge (SpaceBefore, and any padLead from an
// enclosing decorated inline ancestor's own left border/padding — see
// InlineItem.padLead); tail is a fresh continuation with no leading space of
// its own (SpaceBefore 0, matching glueRun's convention that zero means "no
// break opportunity before this item") and takes the original item's
// TRAILING edge (padTrail) instead, since the synthetic split point itself is
// not a real decorated-ancestor boundary and reserves no edge space at all.
// Both share the original item's decor chain, style, node and vertical
// metrics unchanged — only Text/Width/padLead/padTrail differ between them.
func (l *layouter) splitOverlongWord(items []*InlineItem, maxW float64) (head, tail *InlineItem, ok bool) {
	it := items[0]
	if it.Text == "" || it.Style == nil || !it.Style.BreaksOverlongWords() {
		return nil, nil, false
	}
	if j, _ := glueRun(items, 0); j != 1 {
		return nil, nil, false
	}
	runes := []rune(it.Text)
	if len(runes) < 2 {
		return nil, nil, false
	}
	st := it.Style
	measure := func(s string) float64 {
		return l.m.Measure(s, st.FontFamily, st.FontSize, st.FontWeight, st.Italic, st.ActiveFontFeatures()...) + letterSpacingWidth(s, st)
	}
	n := len(runes)
	for n > 1 && measure(string(runes[:n])) > maxW+fitEpsilon {
		n--
	}
	headText, tailText := string(runes[:n]), string(runes[n:])
	head = &InlineItem{
		Text: headText, Style: st, Node: it.Node,
		Width: measure(headText), SpaceBefore: it.SpaceBefore,
		Ascent: it.Ascent, LineHeight: it.LineHeight, BaselineShift: it.BaselineShift,
		decor: it.decor, padLead: it.padLead,
	}
	tail = &InlineItem{
		Text: tailText, Style: st, Node: it.Node,
		Width: measure(tailText), SpaceBefore: 0,
		Ascent: it.Ascent, LineHeight: it.LineHeight, BaselineShift: it.BaselineShift,
		decor: it.decor, padTrail: it.padTrail,
	}
	return head, tail, true
}

// truncateLineWithEllipsis replaces line's items with a single text item
// ending in "…", trimmed to fit cw, when the line's total width overflows it
// — the real-world effect of `text-overflow:ellipsis` combined with
// `white-space:nowrap` and a clipping `overflow-x` (see
// css.Style.TextOverflowEllipsis's own doc comment for why `overflow:hidden`
// alone already clips the raw text with no code here at all: this only
// swaps that clip for a "…"-terminated one). Scoped to a line made entirely
// of plain text items — one holding an image, forced break or nested box
// (Text == "") is left untouched, plain overflow, the documented narrower
// scope. resolveInlineEdges re-derives the new single item's decor bookkeeping
// exactly as it would for any other one-item line, rather than hand-deriving
// it here.
func (l *layouter) truncateLineWithEllipsis(line *LineBox, st *css.Style, cw float64) {
	items := line.Items
	if len(items) == 0 {
		return
	}
	total := 0.0
	for i, it := range items {
		if it.Text == "" {
			return
		}
		if i > 0 {
			total += it.SpaceBefore
		}
		total += it.Width
	}
	if total <= cw {
		return
	}
	var b strings.Builder
	for i, it := range items {
		if i > 0 && it.SpaceBefore > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(it.Text)
	}
	runes := []rune(b.String())
	measure := func(s string) float64 {
		return l.m.Measure(s, st.FontFamily, st.FontSize, st.FontWeight, st.Italic, st.ActiveFontFeatures()...)
	}
	for len(runes) > 0 && measure(string(runes)+"…") > cw {
		runes = runes[:len(runes)-1]
	}
	truncated := string(runes) + "…"
	first := items[0]
	line.Items = []*InlineItem{{
		Text:       truncated,
		Style:      first.Style,
		Node:       first.Node,
		Width:      measure(truncated),
		Ascent:     first.Ascent,
		LineHeight: first.LineHeight,
		decor:      first.decor,
	}}
	resolveInlineEdges(line.Items)
}

// placeSimpleLines positions a pre-wrapped sequence of lines that all share
// the SAME available width cw at a fixed cx (no floats narrowing any of
// them individually) — the shape both layoutInline's `nowrap` case and its
// `text-wrap:balance` fast path produce. Returns the cursor y just past the
// last line.
func placeSimpleLines(lines []*LineBox, cx, cw, y float64, st *css.Style, fbH, fbAsc float64) float64 {
	cursor := y
	for _, line := range lines {
		lineH, baseline, used := lineMetrics(line, fbH, fbAsc)
		placeLine(line, cx+alignOffset(st.TextAlign, cw, used), cursor, baseline)
		line.X, line.Y, line.W, line.H = cx, cursor, cw, lineH
		cursor += lineH
	}
	return cursor
}

// lineMetrics computes a line box's height, common baseline offset and used
// inline width. All items share one baseline at the tallest ascent; the line
// box must then be tall enough to hold BOTH the tallest ascent above the
// baseline AND the deepest descent below it. Taking these two maxima
// independently (rather than max(item.LineHeight)) is what keeps a line with
// mixed font sizes / line-heights from letting a tall inline's glyphs spill
// into the next line: each item spans [baseline-ascent, baseline+(lineHeight-
// ascent)], so the line height baseline+maxBelow bounds every item exactly and
// successive lines never overlap.
func lineMetrics(line *LineBox, fbH, fbAsc float64) (lineH, baseline, used float64) {
	if len(line.Items) == 0 {
		return fbH, fbAsc, 0
	}
	var maxBelow float64
	for i, it := range line.Items {
		// A shifted item (BaselineShift, see the field's own doc comment)
		// needs less room ABOVE the shared baseline and more room BELOW it
		// than its own Ascent/LineHeight alone would suggest, exactly the
		// amount it moved by — folding the shift in here keeps the line box
		// tall enough that placeLine's shifted position never spills into
		// the next line, the same guarantee this function already gives an
		// ordinary (unshifted) tall inline.
		if asc := it.Ascent - it.BaselineShift; asc > baseline {
			baseline = asc
		}
		if below := it.LineHeight - it.Ascent + it.BaselineShift; below > maxBelow {
			maxBelow = below
		}
		if i > 0 {
			used += it.SpaceBefore
		}
		used += it.padLead + it.Width + it.padTrail
	}
	return baseline + maxBelow, baseline, used
}

func alignOffset(a css.TextAlign, cw, used float64) float64 {
	switch a {
	case css.AlignCenter, css.AlignCenterBlocks:
		if cw > used {
			return (cw - used) / 2
		}
	case css.AlignRight:
		if cw > used {
			return cw - used
		}
	}
	return 0
}

// alignOffsetIn returns the absolute x where a line of width used starts within
// [left,right] for a given alignment.
func alignOffsetIn(a css.TextAlign, left, right, used float64) float64 {
	switch a {
	case css.AlignCenter, css.AlignCenterBlocks:
		if right-left > used {
			return left + (right-left-used)/2
		}
	case css.AlignRight:
		if right-left > used {
			return right - used
		}
	}
	return left
}
