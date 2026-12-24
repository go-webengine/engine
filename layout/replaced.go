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

// blockReplacedStyle returns the style to resolve the width of a block-level
// box with. The auto width of a replaced element is not the container's: it is
// the one an inline replaced element would have (CSS 2.1 §10.3.4), and it is
// then a definite width for the margins and for min-width/max-width.
func (l *layouter) blockReplacedStyle(node *dom.Node, st *css.Style, cw float64) *css.Style {
	if !st.Width.Auto {
		return st
	}
	w, h, ok := l.replacedSize(node)
	if !ok {
		return st
	}
	w, _ = resolvedReplacedSize(st, w, h, cw)
	if st.BoxSizing == css.BorderBox {
		w += horizontalEdges(st)
	}
	c := *st
	c.Width = css.Length{Px: w}
	return &c
}

// replacedHeight is the used content height of a replaced element of natural
// size iw x ih drawn w wide: its own px height, else the one its ratio gives,
// else the natural one.
func (l *layouter) replacedHeight(st *css.Style, iw, ih, w float64) float64 {
	switch {
	case explicitPxHeight(st):
		// place resolved it already, box-sizing and min/max-height included.
		return l.ownH
	case iw > 0 && ih > 0 && w != iw:
		return ih * w / iw
	}
	return ih
}

// replacedContribution is the max-content and min-content width of a replaced
// element's border box: it has no line to break. A percentage width has
// nothing to be a percentage of here, and leaves the natural one.
func (l *layouter) replacedContribution(node *dom.Node, st *css.Style) float64 {
	edges := horizontalEdges(st)
	w, h, ok := l.replacedSize(node)
	if !ok {
		return w + edges
	}
	w, _ = resolvedReplacedSize(st, w, h, 0)
	if st.BoxSizing == css.BorderBox && !st.Width.Auto && !st.Width.IsPercent {
		return max(w, edges)
	}
	return w + edges
}

func horizontalEdges(st *css.Style) float64 {
	bw := st.Border.Widths()
	return bw.Left + bw.Right + st.Padding.Left + st.Padding.Right
}

func explicitPxHeight(st *css.Style) bool {
	return !st.Height.Auto && !st.Height.IsPercent && st.Height.Px >= 0
}
