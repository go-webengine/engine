// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import (
	"sort"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// NewElement creates a detached element node with the given (lowercased) tag and
// an empty attribute map. It is used by the JS binding's document.createElement.
//
// A "template" tag gets its own Content fragment set up immediately (see
// Node.Content's doc comment) — the other place a <template> can originate,
// convertChildren, does the same for one parsed from real HTML source.
func NewElement(tag string) *Node {
	tag = strings.ToLower(tag)
	n := &Node{Type: Element, Tag: tag, Attr: map[string]string{}}
	if tag == "template" {
		n.Content = NewContent(n)
	}
	return n
}

// NewContent creates the empty Content node of the <template> tmpl, linked back
// to it. The caller stores it in tmpl.Content.
func NewContent(tmpl *Node) *Node {
	return &Node{Type: Element, Tag: "#fragment", Attr: map[string]string{}, ContentOf: tmpl}
}

// NewText creates a detached text node with the given character data.
func NewText(text string) *Node {
	return &Node{Type: Text, Text: text}
}

// NewComment creates a detached comment node with the given data.
func NewComment(data string) *Node {
	return &Node{Type: Comment, Text: data}
}

// isFragment reports whether n is a DocumentFragment — represented as a
// plain Element node with the synthetic tag "#fragment" (see
// document.createDocumentFragment's own JS binding). Per spec a
// DocumentFragment is never itself inserted into a tree: appending or
// inserting one moves its OWN children into the target position instead,
// leaving the (now empty) fragment behind, still detached and reusable.
func isFragment(n *Node) bool {
	return n.Type == Element && n.Tag == "#fragment"
}

// AppendChild appends child to parent's child list, first detaching child from
// any current parent. Nil operands and self-appends are no-ops, and so is a child
// that contains parent (see HasAncestor).
//
// A DocumentFragment child is unwrapped per spec (see isFragment's own doc
// comment) rather than inserted as itself — confirmed live on caniuse.com's
// own "Browser scores" widget: its real, populated content ended up nested
// inside a literal, unstyled `<#fragment>` element instead of becoming a
// direct child of its real container, breaking the CSS relationship
// (`> `-combinator rules, `display:flex`'s own "only direct children are
// flex items" rule) the widget's own styling depended on to lay out its
// "Current version"/"Dev version" toggle correctly.
func AppendChild(parent, child *Node) {
	if parent == nil || child == nil || parent == child {
		return
	}
	if isFragment(child) {
		for _, gc := range append([]*Node{}, child.Children...) {
			AppendChild(parent, gc)
		}
		return
	}
	if HasAncestor(parent, child) {
		return
	}
	detach(child)
	child.Parent = parent
	joinTree(child, parent.ShadowHost)
	parent.Children = append(parent.Children, child)
}

// RemoveChild removes child from parent's child list, clearing its Parent. It is
// a no-op if child is not a direct child of parent.
func RemoveChild(parent, child *Node) {
	if parent == nil || child == nil {
		return
	}
	if child.Parent == parent {
		joinTree(child, nil)
	}
	for i, c := range parent.Children {
		if c == child {
			parent.Children = append(parent.Children[:i:i], parent.Children[i+1:]...)
			child.Parent = nil
			return
		}
	}
}

// InsertBefore inserts newChild immediately before ref among parent's children,
// detaching newChild from any current parent first. If ref is nil or not a child
// of parent, newChild is appended. A newChild that contains parent is refused
// (see HasAncestor).
//
// A DocumentFragment newChild is unwrapped per spec, same as AppendChild's own
// identical case (see isFragment's own doc comment): each of its children is
// inserted in turn immediately before ref, preserving their relative order.
func InsertBefore(parent, newChild, ref *Node) {
	if parent == nil || newChild == nil || parent == newChild {
		return
	}
	if isFragment(newChild) {
		for _, gc := range append([]*Node{}, newChild.Children...) {
			InsertBefore(parent, gc, ref)
		}
		return
	}
	if HasAncestor(parent, newChild) {
		return
	}
	detach(newChild)
	newChild.Parent = parent
	joinTree(newChild, parent.ShadowHost)
	if ref != nil {
		for i, c := range parent.Children {
			if c == ref {
				tail := append([]*Node{newChild}, parent.Children[i:]...)
				parent.Children = append(parent.Children[:i:i], tail...)
				return
			}
		}
	}
	parent.Children = append(parent.Children, newChild)
}

// detach removes n from its current parent, or from the shadow root that holds
// it at its top level, if any.
func detach(n *Node) {
	if n.Parent != nil {
		RemoveChild(n.Parent, n)
	}
	if sr := HoldingShadowRoot(n); sr != nil {
		sr.RemoveChild(n)
	}
}

// joinTree records that n and its descendants now belong to the shadow tree of
// host, or to no shadow tree when host is nil. Every node of a tree carries the
// same ShadowHost, so a subtree that already has the right one is left alone,
// which keeps the ordinary light-DOM insertion free of any walk.
func joinTree(n, host *Node) {
	if n.ShadowHost != host {
		markShadowHost(n, host)
	}
}

// HasAncestor reports whether ancestor is n itself or one of its ancestors,
// going from a shadow tree to the element that hosts it and from the content of
// a <template> to that template: the DOM standard's "host-including inclusive
// ancestor". Inserting such a node into n would close a loop, which the standard
// forbids and which every walk of the tree relies on never happening. A node
// that holds nothing is nobody else's ancestor, so inserting a leaf costs no
// walk however deep n is. A template always holds its content.
func HasAncestor(n, ancestor *Node) bool {
	if ancestor != nil && ancestor.Content != nil {
		return climbsTo(n, ancestor)
	}
	if ancestor == nil || len(ancestor.Children) == 0 && ancestor.Shadow == nil {
		return n != nil && n == ancestor
	}
	return climbsTo(n, ancestor)
}

// climbsTo is HasAncestor's walk up from n.
func climbsTo(n, ancestor *Node) bool {
	for n != nil && n != ancestor {
		switch {
		case n.Parent != nil:
			n = n.Parent
		case n.ShadowHost != nil:
			n = n.ShadowHost
		default:
			n = n.ContentOf
		}
	}
	return n != nil
}

// InTreeOf reports whether n is root itself or in root's tree, the shadow trees
// of its elements included. Unlike HasAncestor it does not go from the content
// of a <template> to that template: the content is a tree of its own.
func InTreeOf(n, root *Node) bool {
	for n != nil && n != root {
		if n.Parent != nil {
			n = n.Parent
		} else {
			n = n.ShadowHost
		}
	}
	return n != nil
}

// TextContent returns the concatenation of every descendant text node's data,
// in document order (the DOM textContent getter).
func TextContent(n *Node) string {
	var sb strings.Builder
	var walk func(*Node)
	walk = func(x *Node) {
		if x.Type == Text {
			sb.WriteString(x.Text)
		}
		for _, c := range x.Children {
			walk(c)
		}
	}
	walk(n)
	return sb.String()
}

// SetTextContent replaces all of n's children with a single text node (or none,
// for empty text), matching the DOM textContent setter.
func SetTextContent(n *Node, text string) {
	clearChildren(n)
	if text != "" {
		AppendChild(n, NewText(text))
	}
}

// clearChildren detaches and drops all of n's children.
func clearChildren(n *Node) {
	for _, c := range n.Children {
		c.Parent = nil
		joinTree(c, nil)
	}
	n.Children = nil
}

// htmlContainer returns the node whose Children innerHTML/outerHTML
// serialization and the innerHTML setter actually operate on: n.Content for
// a <template> (see Node.Content's doc comment — its real children live
// there, never in n.Children directly), n itself otherwise.
func htmlContainer(n *Node) *Node {
	if n.Tag == "template" && n.Content != nil {
		return n.Content
	}
	return n
}

// SetInnerHTML parses htmlSrc as an HTML fragment and replaces n's children with
// the result (the DOM innerHTML setter) — n's Content fragment for a <template>,
// n itself otherwise (see htmlContainer). On a parse error the children are left
// unchanged and the error is returned.
func SetInnerHTML(n *Node, htmlSrc string) error {
	nodes, err := ParseFragment(htmlSrc)
	if err != nil {
		return err
	}
	target := htmlContainer(n)
	clearChildren(target)
	for _, c := range nodes {
		AppendChild(target, c)
	}
	return nil
}

// InnerHTML serializes n's children back to HTML (the DOM innerHTML getter) —
// n's Content fragment's children for a <template>, n's own otherwise (see
// htmlContainer). Attribute order is normalised (sorted) so the output is
// deterministic.
func InnerHTML(n *Node) string {
	var sb strings.Builder
	for _, c := range htmlContainer(n).Children {
		serialize(&sb, c)
	}
	return sb.String()
}

// OuterHTML serializes n itself (element and its subtree) back to HTML.
func OuterHTML(n *Node) string {
	var sb strings.Builder
	serialize(&sb, n)
	return sb.String()
}

// voidElements are HTML elements with no closing tag / no children.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

// serialize writes an HTML serialization of n into sb.
func serialize(sb *strings.Builder, n *Node) {
	switch n.Type {
	case Text:
		sb.WriteString(html.EscapeString(n.Text))
	case Comment:
		sb.WriteString("<!--")
		sb.WriteString(n.Text)
		sb.WriteString("-->")
	case Element:
		sb.WriteByte('<')
		sb.WriteString(n.Tag)
		keys := make([]string, 0, len(n.Attr))
		for k := range n.Attr {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			sb.WriteByte(' ')
			sb.WriteString(k)
			sb.WriteString(`="`)
			sb.WriteString(html.EscapeString(n.Attr[k]))
			sb.WriteByte('"')
		}
		sb.WriteByte('>')
		if voidElements[n.Tag] {
			return
		}
		for _, c := range htmlContainer(n).Children {
			serialize(sb, c)
		}
		sb.WriteString("</")
		sb.WriteString(n.Tag)
		sb.WriteByte('>')
	}
}

// ParseFragment parses an HTML fragment (as if it were the innerHTML of a
// <body>) into a list of detached owned nodes.
func ParseFragment(htmlSrc string) ([]*Node, error) {
	ctx := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	parsed, err := html.ParseFragment(strings.NewReader(htmlSrc), ctx)
	if err != nil {
		return nil, err
	}
	container := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	for _, p := range parsed {
		container.AppendChild(p)
	}
	holder := &Node{Type: Element, Tag: "body", Attr: map[string]string{}}
	budget := maxParsedNodes
	convertChildren(container, holder, &budget)
	for _, c := range holder.Children {
		c.Parent = nil
	}
	return holder.Children, nil
}
