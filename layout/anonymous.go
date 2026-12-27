// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package layout

import (
	"strings"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// AnonymousTag is the Tag of the synthetic element that stands for an
// anonymous block. Like "#pseudo" it is no HTML tag; unlike it, what it holds
// is the page's own content, not generated content. Its Parent is the element
// the block is generated in.
const AnonymousTag = "#anonymous"

// wrapLooseText returns node's rendered children for a container that lays
// its children out one box each, with every run of loose text wrapped in an
// anonymous block, so that the text gets a box of its own.
//
// In a grid container a run is a sequence of text alone, and an element
// always ends it (CSS Grid 1 §6). In a multi-column container, which is an
// ordinary block container, inline says that inline-level elements belong to
// the run too (CSS 2.1 §9.2.1.1). An element that generates no box does not
// end a run, nor does an out-of-flow one in a line of text. A run of white
// space alone is dropped.
func (l *layouter) wrapLooseText(node *dom.Node, st *css.Style, inline bool) []*dom.Node {
	var out, run []*dom.Node
	visible := false // whether run holds anything but white space
	flush := func() {
		if visible {
			out = append(out, l.anonymousNode(node, st, run))
		}
		run, visible = nil, false
	}
	for _, c := range l.renderedChildren(node) {
		if c.Type == dom.Text {
			run = append(run, c)
			visible = visible || strings.Trim(c.Text, " \t\n\r\f") != ""
			continue
		}
		cs := l.sm[c]
		hidden := cs == nil || cs.Display == css.DisplayNone // a comment has no style
		switch {
		case hidden, inline && cs.Position.OutOfFlow():
		case inline && !isBlockLevel(cs.Display) && cs.Float == css.FloatNone:
			run, visible = append(run, c), true
			continue
		default:
			flush()
		}
		out = append(out, c)
	}
	flush()
	return out
}

// anonymousNode returns the synthetic element that stands for the anonymous
// block around run, some consecutive children of host, whose style is st. It
// is built once per run and kept by the run's first node: a container inside an
// inline block is laid out when that is measured and again when it is placed,
// and the style map must not gain an entry each time. The children keep host as
// their Parent.
func (l *layouter) anonymousNode(host *dom.Node, st *css.Style, run []*dom.Node) *dom.Node {
	if n, ok := l.anonNodes[run[0]]; ok {
		return n
	}
	n := &dom.Node{Type: dom.Element, Tag: AnonymousTag, Parent: host, Children: run}
	l.sm[n] = st.AnonymousBlock()
	if l.anonNodes == nil {
		l.anonNodes = map[*dom.Node]*dom.Node{}
	}
	l.anonNodes[run[0]] = n
	return n
}

// splitLines returns the pieces box may be divided into between two columns:
// one box per line for an anonymous block of several lines, else box itself.
// An anonymous block has no margin, border, padding or background, so its
// lines are all there is to divide.
func splitLines(box *Box) []*Box {
	if box.Node.Tag != AnonymousTag || len(box.Lines) == 0 || len(box.Children) != 0 {
		return []*Box{box}
	}
	out := make([]*Box, len(box.Lines))
	for i, line := range box.Lines {
		piece := *box
		piece.Y, piece.H = line.Y, line.H
		piece.ContentY, piece.ContentH = line.Y, line.H
		piece.Lines = []*LineBox{line}
		out[i] = &piece
	}
	return out
}
