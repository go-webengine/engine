// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import (
	"strconv"
	"strings"
	"testing"
)

// shape writes the tree under n: an element as tag(children), a text quoted.
func shape(nodes []*Node) string {
	var parts []string
	for _, n := range nodes {
		if n.Type == Text {
			parts = append(parts, strconv.Quote(n.Text))
			continue
		}
		s := n.Tag
		if kids := htmlContainer(n).Children; len(kids) > 0 {
			s += "(" + shape(kids) + ")"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

// nested makes one element per tag, each the child of the one before it, and
// returns the last.
func nested(tags ...string) *Node {
	var n *Node
	for _, tag := range tags {
		c := NewElement(tag)
		if n != nil {
			AppendChild(n, c)
		}
		n = c
	}
	return n
}

// The same source gives another tree depending on the element whose innerHTML
// is set.
func TestSetInnerHTMLParsesInItsElement(t *testing.T) {
	for _, tc := range []struct{ in, src, want string }{
		{"div", `<tr><td>1</td></tr>`, `"1"`},
		{"div", `<b>x</b>`, `b("x")`},
		{"my-widget", `<p>x`, `p("x")`},
		// Parts of a table.
		{"table", `<tr><td>1</td></tr>`, `tbody(tr(td("1")))`},
		{"table tbody", `<tr><td>1</td><td>2</td></tr>`, `tr(td("1") td("2"))`},
		{"table thead", `<tr><th>1</th></tr>`, `tr(th("1"))`},
		{"table tfoot", `<tr><td>1</td></tr>`, `tr(td("1"))`},
		{"table tbody tr", `<td>1</td><td>2</td>`, `td("1") td("2")`},
		{"table tbody tr td", `<td>1</td><b>2</b>`, `"1" b("2")`},
		{"table colgroup", `<col><col>`, `col col`},
		{"table caption", `<b>x</b>`, `b("x")`},
		{"tbody", `<tr><td>1</td></tr>`, `tr(td("1"))`},
		{"template", `<tr><td>1</td></tr>`, `tr(td("1"))`},
		{"html", `<title>t</title><p>x`, `head(title("t")) body(p("x"))`},
		{"select", `<option>a<option>b`, `option("a") option("b")`},
		{"select", `<input>x`, `input "x"`},
		// The head takes what the body takes.
		{"head", `<title>a</title>tail`, `title("a") "tail"`},
		{"head", `<style>a</style><div>x</div><style>b</style>`, `style("a") div("x") style("b")`},
		{"head", `<style>a</style><meta><x-y></x-y><link>`, `style("a") meta x-y link`},
		// Elements that hold text only.
		{"textarea", `a <b>c</b> &amp; d`, `"a <b>c</b> & d"`},
		{"textarea", `a</textarea><b>c</b>`, `"a</textarea><b>c</b>"`},
		{"title", `a <b>c</b> &lt;d`, `"a <b>c</b> <d"`},
		{"title", `a</title><b>c</b>`, `"a</title><b>c</b>"`},
		{"style", `a > b::before{content:"<i>&amp;"}`, `"a > b::before{content:\"<i>&amp;\"}"`},
		{"script", `if (a<b) x("<i>&lt;")`, `"if (a<b) x(\"<i>&lt;\")"`},
		{"xmp", `<b>&amp;`, `"<b>&amp;"`},
		{"iframe", `<b>&amp;`, `"<b>&amp;"`},
		{"noembed", `<b>&amp;`, `"<b>&amp;"`},
		{"noframes", `<b>&amp;`, `"<b>&amp;"`},
		{"noscript", `<b>&amp;`, `"<b>&amp;"`},
		{"plaintext", `<b>&amp;`, `"<b>&amp;"`},
		// A form does not hold another one.
		{"form", `<form><b>x</b></form>`, `b("x")`},
		{"form div", `<form><b>x</b></form>`, `b("x")`},
		{"div", `<form><b>x</b></form>`, `form(b("x"))`},
		// Drawings and formulas: <x/> is a whole element there.
		{"svg", `<path/><rect/>`, `path rect`},
		{"svg g", `<path/><rect/>`, `path rect`},
		{"svg svg", `<path/><rect/>`, `path rect`},
		{"div svg g", `<path/><rect/>`, `path rect`},
		{"svg style", `<a/>&gt;`, `a ">"`},
		{"svg title", `<b>x</b>`, `b("x")`},
		{"math", `<mi/><mo/>`, `mi mo`},
		{"math mrow", `<mi/><mo/>`, `mi mo`},
		{"div", `<path/><rect/>`, `path(rect)`},
		// Names that mean something in HTML mean nothing there.
		{"svg template", `<path/><rect/>`, `path rect`},
		{"svg template", ``, ``},
		{"svg select", `<path/><rect/>`, `path rect`},
		{"svg table", `<path/>x<rect/>`, `path "x" rect`},
		{"svg tr", `<path/>x<rect/>`, `path "x" rect`},
		{"svg head", `<path/>x<rect/>`, `path "x" rect`},
		{"svg frameset", `<path/>x<rect/>`, `path "x" rect`},
		{"svg textarea", `<path/>&gt;`, `path ">"`},
		{"math template", `<mi/><mo/>`, `mi mo`},
		{"math annotation-xml", `<svg/><mo/>`, `svg mo`},
		// HTML again inside them.
		{"svg foreignObject", `<div/><p>x`, `div(p("x"))`},
		{"svg foreignObject", `<path/><rect/>`, `path(rect)`},
		{"svg foreignObject template", `<tr><td>1</td></tr>`, `tr(td("1"))`},
		{"svg foreignObject div", `<path/><rect/>`, `path(rect)`},
		{"svg foreignObject style", `<a/>&gt;`, `"<a/>&gt;"`},
		{"svg desc", `<path/><rect/>`, `path(rect)`},
		{"svg title", `<path/><rect/>`, `path(rect)`},
		{"svg title", `&amp;lt;`, `"&lt;"`},
		{"math mi", `<path/><rect/>`, `path(rect)`},
		{"svg desc div", `<path/><rect/>`, `path(rect)`},
		{"svg title div", `<path/><rect/>`, `path(rect)`},
		{"svg foreignObject svg g", `<path/><rect/>`, `path rect`},
		{"math mi b", `<path/><rect/>`, `path(rect)`},
		{"math mo b", `<path/><rect/>`, `path(rect)`},
		{"math mn b", `<path/><rect/>`, `path(rect)`},
		{"math ms b", `<path/><rect/>`, `path(rect)`},
		{"math mtext b", `<path/><rect/>`, `path(rect)`},
	} {
		n := nested(strings.Fields(tc.in)...)
		if err := SetInnerHTML(n, tc.src); err != nil {
			t.Errorf("%s: %s: %v", tc.in, tc.src, err)
			continue
		}
		if got := shape(htmlContainer(n).Children); got != tc.want {
			t.Errorf("%s: %s\n got %s\nwant %s", tc.in, tc.src, got, tc.want)
		}
	}
}

// An annotation of a formula holds HTML when its encoding says so.
func TestSetInnerHTMLInAnnotation(t *testing.T) {
	for _, tc := range []struct{ encoding, want, inside string }{
		{"text/html", `path(rect)`, `path(rect)`},
		{"Application/XHTML+xml", `path(rect)`, `path(rect)`},
		{"image/svg+xml", `path rect`, `path rect`},
		{"", `path rect`, `path rect`},
	} {
		a := nested("math", "annotation-xml")
		a.Attr["encoding"] = tc.encoding
		in := NewElement("b")
		AppendChild(a, in)
		if err := SetInnerHTML(in, `<path/><rect/>`); err != nil {
			t.Fatal(err)
		}
		if got := shape(in.Children); got != tc.inside {
			t.Errorf("inside %q: got %s, want %s", tc.encoding, got, tc.inside)
		}
		if err := SetInnerHTML(a, `<path/><rect/>`); err != nil {
			t.Fatal(err)
		}
		if got := shape(a.Children); got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.encoding, got, tc.want)
		}
	}
}

// The context of a shadow root is its host.
func TestShadowSetInnerHTMLParsesInItsHost(t *testing.T) {
	form := NewElement("form")
	host, sr := shadowed("my-widget")
	AppendChild(form, host)
	if err := sr.SetInnerHTML(`<form><b>x</b></form><tr><td>1`); err != nil {
		t.Fatal(err)
	}
	if got, want := shape(sr.Children), `b("x") "1"`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// Without an element, and in a fragment, the source is parsed as in a body.
func TestParseFragmentWithoutElement(t *testing.T) {
	const src, want = `<tr><td>1</td></tr><path/><rect/>`, `"1" path(rect)`
	fragment := &Node{Type: Element, Tag: "#fragment", Attr: map[string]string{}}
	for name, in := range map[string]*Node{"nil": nil, "fragment": fragment, "document": {Type: Document}} {
		nodes, err := ParseFragmentIn(in, src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := shape(nodes); got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
	nodes, err := ParseFragment(src)
	if err != nil {
		t.Fatal(err)
	}
	if got := shape(nodes); got != want {
		t.Errorf("ParseFragment: got %s, want %s", got, want)
	}
	for _, n := range nodes {
		if n.Parent != nil {
			t.Errorf("%s has a parent", n.Tag)
		}
	}
}

// A source the parser refuses leaves the children as they were, whatever the
// element.
func TestSetInnerHTMLRefusedKeepsChildren(t *testing.T) {
	deep := strings.Repeat("<div>", 600)
	for _, tag := range []string{"div", "td", "template"} {
		n := NewElement(tag)
		if err := SetInnerHTML(n, `<b>x</b>`); err != nil {
			t.Fatal(err)
		}
		if err := SetInnerHTML(n, deep); err == nil {
			t.Errorf("%s: 600 levels were accepted", tag)
		}
		if got := shape(htmlContainer(n).Children); got != `b("x")` {
			t.Errorf("%s: got %s", tag, got)
		}
	}
}
