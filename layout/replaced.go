// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package layout

import (
	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// replacedSize returns the natural size of a replaced element, and whether
// node is one that is laid out as such. An image that is not loaded and gives
// no size in its attributes is not (ok is false); a <canvas> always is, even
// one with a zero width or height: its children are fallback content, which
// is never rendered.
func (l *layouter) replacedSize(node *dom.Node) (w, h float64, ok bool) {
	if node == nil || node.Type != dom.Element || !isReplacedTag(node.Tag) {
		return 0, 0, false
	}
	w, h = l.imageSize(node)
	return w, h, node.Tag == "canvas" || w > 0 && h > 0
}

// cssPx is a length in CSS px, as an HTML attribute gives it, in the px this
// layout works in. A layouter with no scale works in CSS px.
func (l *layouter) cssPx(v float64) float64 {
	if l.scale > 0 {
		return v * l.scale
	}
	return v
}

// autoReplacedWidth is the used content width of a replaced element of natural
// size iw x ih whose width is auto, before min-width and max-width (CSS 2.1
// §10.3.2): the one its ratio gives for a definite height, else the natural one.
// A percentage height is definite when the containing block's is (§10.5), so the
// caller has l.cbH set for the box it sizes.
func (l *layouter) autoReplacedWidth(st *css.Style, iw, ih float64) float64 {
	h, ok := usedHeight(st, st.Border.Widths(), 0, 0, l.cbH, l.cbHDefinite)
	rw, rh, ratio := replacedRatio(st, iw, ih)
	if !ok || !ratio {
		return iw
	}
	return h * rw / rh
}

// replacedRatio is the ratio, rw to rh, that ties the width and height of a
// replaced element of natural size iw x ih: the aspect-ratio of its style, else
// its natural one, if it has one (CSS Sizing 4, aspect-ratio).
func replacedRatio(st *css.Style, iw, ih float64) (rw, rh float64, ok bool) {
	if st == nil || iw <= 0 || ih <= 0 {
		return styleRatio(st, iw, ih) // no ratio of its own
	}
	if st.AspectRatio > 0 {
		return st.AspectRatio, 1, true
	}
	return iw, ih, true
}

// styleRatio is replacedRatio for an element with no natural ratio: the
// aspect-ratio of its style, if it has a style and that has one.
func styleRatio(st *css.Style, iw, ih float64) (rw, rh float64, ok bool) {
	if st == nil || !(st.AspectRatio > 0) {
		return iw, ih, false
	}
	return st.AspectRatio, 1, true
}

// scaledToWidth is the size iw x ih scaled to the width w, its ratio kept. The
// size it already has is returned as it is, not as ih * w / iw rounds it.
func scaledToWidth(w, iw, ih float64) (float64, float64) {
	if w == iw {
		return iw, ih
	}
	return w, ih * w / iw
}

// isolatedWidth is the content width to lay node out at with layoutIsolated,
// in a containing block of width cw. fill is the width its container gives a
// box that is not replaced. A replaced element does not fill: it has its own
// width, whether from the style, its ratio or its natural size (issue #226).
func (l *layouter) isolatedWidth(node *dom.Node, st *css.Style, cw, fill float64) float64 {
	iw, ih, ok := l.replacedSize(node)
	if !ok {
		return fill
	}
	edges := horizontalEdges(st)
	w := l.autoReplacedWidth(st, iw, ih)
	if !st.Width.Auto {
		w = st.Width.Resolve(cw)
		if st.BoxSizing == css.BorderBox {
			w -= edges
		}
	}
	return clampWidth(max(w, 0), st, cw, edges)
}

// blockReplacedStyle returns the style to resolve the width of a block-level
// box with. The auto width of a replaced element is not the container's: it is
// the one an inline replaced element would have (CSS 2.1 §10.3.4), and it is
// then a definite width for the margins and for min-width/max-width.
func (l *layouter) blockReplacedStyle(node *dom.Node, st *css.Style) *css.Style {
	if !st.Width.Auto {
		return st
	}
	iw, ih, ok := l.replacedSize(node)
	if !ok {
		return st
	}
	w := l.autoReplacedWidth(st, iw, ih)
	if st.BoxSizing == css.BorderBox {
		w += horizontalEdges(st)
	}
	c := *st
	c.Width = css.Length{Px: w}
	return &c
}

// replacedHeight is the used content height of a replaced element of natural
// size iw x ih drawn w wide: its own height when that is definite, else the one
// its natural ratio gives, else the natural one.
func (l *layouter) replacedHeight(iw, ih, w float64) float64 {
	switch {
	case l.ownHDefinite:
		// place resolved it already, box-sizing and aspect-ratio included
		// (usedHeight), so the picture has the height of its box.
		return l.ownH
	case iw > 0 && ih > 0 && w != iw:
		return ih * w / iw
	}
	return ih
}

// replacedContribution is the max-content and min-content width of a replaced
// element's border box: it has no line to break. ok is false for a node that
// replacedSize does not size. A percentage has nothing to be a percentage of
// here (l.cbH is not yet that of node's containing block): a size is then auto,
// and a bound does not apply.
func (l *layouter) replacedContribution(node *dom.Node, st *css.Style) (w float64, ok bool) {
	if _, _, ok := l.replacedSize(node); ok {
		c := *st
		for _, p := range []*css.Length{&c.Width, &c.MinWidth, &c.MaxWidth, &c.Height} {
			if p.IsPercent {
				*p = css.Length{Auto: true}
			}
		}
		return l.isolatedWidth(node, &c, 0, 0) + horizontalEdges(st), true
	}
	return 0, false
}

func horizontalEdges(st *css.Style) float64 {
	bw := st.Border.Widths()
	return bw.Left + bw.Right + st.Padding.Left + st.Padding.Right
}

func explicitPxHeight(st *css.Style) bool {
	return !st.Height.Auto && !st.Height.IsPercent && st.Height.Px >= 0
}
