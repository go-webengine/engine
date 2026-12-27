// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

// This file generalizes linkmap.go's anchor-only hit-map to any element, so a
// host can turn a click at pixel (x, y) into a specific button/input/etc, not
// only a link. Kept in its own file for the same reason linkmap.go is: the
// hit-test feature stays isolated from the core render pipeline.
package engine

import (
	"image"
	"slices"

	"github.com/go-webengine/engine/dom"
	"github.com/go-webengine/engine/layout"
)

// ElementsFromBox walks a laid-out box tree and returns every element's used
// border-box rectangle in full-page image pixels — the same coordinate space
// LinksFromBox's Link.Rect uses. It is a thin wrapper over
// layout.BuildIndex(root), exported at this package's level (like
// LinksFromBox wraps the box-walk for anchors) so a host does not need to
// import the layout package just to hit-test.
func ElementsFromBox(root *layout.Box) map[*dom.Node]layout.Rect {
	return layout.BuildIndex(root)
}

// ElementAt returns the most specific element at pt: the smallest-area
// rectangle in index that contains it, which — since a descendant's box is
// always contained within its ancestors' — is the deepest element under the
// point for ordinary (non-overlapping-sibling) layouts. It does not model
// paint/z-order for OVERLAPPING siblings (e.g. one absolutely positioned
// over another): LinkAt's equally simple first-match has been sufficient for
// that case in practice, and a login-form-shaped page (the driving use case)
// does not stack interactive controls.
//
// Between elements of the same area, the one that comes last in tree order is
// returned: a child that fills its parent, or a later sibling placed exactly
// over an earlier one. Boxes of the same kind and level are painted in that
// order (CSS 2.1 Appendix E, https://www.w3.org/TR/CSS21/zindex.html); a
// positioned box is painted over a later one that is not, which this does not
// model.
//
// The box of a ::before or ::after stands for the element that generates it:
// generated content is not a node of the document, so no script expects it as
// the target of an event. ok is false when pt hits no element.
func ElementAt(index map[*dom.Node]layout.Rect, pt image.Point) (*dom.Node, bool) {
	var best *dom.Node
	var bestArea float64
	for n, r := range index {
		if !rectContains(r, pt) {
			continue
		}
		if n.Tag == "#pseudo" {
			n = n.Parent
		}
		area := r.W * r.H
		if best == nil || area < bestArea {
			best, bestArea = n, area
		} else if area == bestArea && follows(n, best) {
			best = n
		}
	}
	return best, best != nil
}

// follows reports whether a comes after b in tree order (preorder), a
// descendant coming after its ancestors. The nodes of a shadow tree come after
// its host and before the host's own children, which are shown inside it.
func follows(a, b *dom.Node) bool {
	pa, pb := treePath(a), treePath(b)
	i := 0
	for i < len(pa) && i < len(pb) && pa[i] == pb[i] {
		i++
	}
	if i == 0 || i == len(pa) || i == len(pb) {
		// One is an ancestor of the other, or they share no tree.
		return i > 0 && len(pa) > len(pb)
	}
	return childPosition(pa[i-1], pa[i]) > childPosition(pb[i-1], pb[i])
}

// treePath returns the nodes from the root of the document down to n, going
// through the host of each shadow tree.
func treePath(n *dom.Node) []*dom.Node {
	var path []*dom.Node
	for n != nil {
		path = append(path, n)
		if n.Parent != nil {
			n = n.Parent
		} else {
			n = n.ShadowHost
		}
	}
	slices.Reverse(path)
	return path
}

// childPosition ranks n among what hangs from parent: its children from 0 up,
// and the top nodes of its shadow tree below 0.
func childPosition(parent, n *dom.Node) int {
	if i := slices.Index(parent.Children, n); i >= 0 || parent.Shadow == nil {
		return i
	}
	return slices.Index(parent.Shadow.Children, n) - len(parent.Shadow.Children)
}

// rectContains reports whether pt (full-page image pixel coords) falls
// within r (document/CSS-pixel coords) — the two coordinate spaces coincide
// at the engine's default 1 image-pixel per CSS-pixel scale, matching how
// LinkAt compares image.Point against Link.Rect (also document coords).
func rectContains(r layout.Rect, pt image.Point) bool {
	x, y := float64(pt.X), float64(pt.Y)
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}
