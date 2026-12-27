// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// ParseFragmentIn parses an HTML fragment as the content of the element context
// into a list of detached owned nodes. The same source gives another tree
// depending on that element: <tr> is a row in a <tbody> and is dropped in a
// <div>, <b> is text in a <textarea>, <path/> is a whole element in an <svg>.
// Without a context, or with one that is not an element (a document, a
// fragment), the source is parsed as the content of a <body>.
//
// See https://html.spec.whatwg.org/multipage/parsing.html#parsing-html-fragments
func ParseFragmentIn(context *Node, htmlSrc string) ([]*Node, error) {
	ctx := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	escapable := false
	if context != nil && context.Type == Element && !strings.HasPrefix(context.Tag, "#") {
		ctx, escapable = parserContext(context)
	}
	parsed, err := html.ParseFragment(strings.NewReader(htmlSrc), ctx)
	if err != nil {
		return nil, err
	}
	container := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	for _, p := range parsed {
		if escapable {
			p.Data = html.UnescapeString(p.Data)
		}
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

// parserContext returns what the parser needs to know of the element n: its
// name, its namespace, its encoding (for an annotation of a formula), and
// whether a form holds it. escapable reports that the parser will return the
// source as raw text, whose character references are still to be replaced.
func parserContext(n *Node) (ctx *html.Node, escapable bool) {
	name, namespace := n.Tag, foreignNamespace(n)
	switch {
	case namespace == "svg" && strings.EqualFold(name, "foreignObject"):
		// The parser knows it by this spelling only.
		name = "foreignObject"
	case namespace == "" && (name == "textarea" || name == "title"):
		// The parser would stop at </textarea>, which ends nothing here: the
		// element is not one the source has opened.
		name, escapable = "plaintext", true
	case namespace == "" && (name == "head" || name == "select"):
		// The parser would drop what follows the first text or <div> of a head,
		// and the <input> of a select. Browsers keep them.
		name = "body"
	case namespace != "" && name != "annotation-xml" && !holdsHTML(n):
		// The parser would take the <template> or the <tr> of a drawing for the
		// HTML element of that name.
		name = namespace
	}
	ctx = &html.Node{Type: html.ElementNode, Data: name, DataAtom: atom.Lookup([]byte(name)), Namespace: namespace}
	if encoding, ok := n.Attr["encoding"]; ok {
		ctx.Attr = []html.Attribute{{Key: "encoding", Val: encoding}}
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Tag == "form" {
			form := &html.Node{Type: html.ElementNode, Data: "form", DataAtom: atom.Form}
			form.AppendChild(ctx)
			break
		}
	}
	return ctx, escapable
}

// foreignNamespace returns "svg" or "math" for an element of a drawing or of a
// formula, "" for an HTML one. Nodes do not record their namespace, so it is
// read from the ancestors: an element made by a script and not inserted yet
// counts as HTML, unless it is the <svg> or the <math> itself.
func foreignNamespace(n *Node) string {
	if n.Tag == "svg" || n.Tag == "math" {
		return n.Tag
	}
	for p := n.Parent; p != nil && !holdsHTML(p); p = p.Parent {
		if p.Tag == "svg" || p.Tag == "math" {
			return p.Tag
		}
	}
	return ""
}

// holdsHTML reports whether the content of n is HTML even inside a drawing or a
// formula.
//
// See https://html.spec.whatwg.org/multipage/parsing.html#html-integration-point
func holdsHTML(n *Node) bool {
	switch strings.ToLower(n.Tag) {
	case "foreignobject", "desc", "title", "mi", "mo", "mn", "ms", "mtext":
		return true
	case "annotation-xml":
		encoding := n.Attr["encoding"]
		return strings.EqualFold(encoding, "text/html") || strings.EqualFold(encoding, "application/xhtml+xml")
	}
	return false
}
