// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import (
	"strings"
	"testing"

	"github.com/go-webengine/engine/dom"
)

// matchingIDs lists the ids of the elements under nodes, in tree order, that
// selector matches.
func matchingIDs(t *testing.T, nodes []*dom.Node, selector string) string {
	t.Helper()
	list := ParseSelectorList(selector)
	if len(list) != 1 {
		t.Fatalf("%q gives %d selectors, want 1", selector, len(list))
	}
	var ids []string
	var walk func(nodes []*dom.Node)
	walk = func(nodes []*dom.Node) {
		for _, n := range nodes {
			if n.Type == dom.Element && list[0].Matches(n) {
				ids = append(ids, n.ID())
			}
			walk(n.Children)
		}
	}
	walk(nodes)
	return strings.Join(ids, " ")
}

// The top-level nodes of a shadow root are siblings: they have the root as
// their parent in the DOM standard, though not a Parent in this tree.
func TestSiblingSelectorsAtTheTopOfAShadowRoot(t *testing.T) {
	const content = `x<a id=a></a>x<b id=b></b><b id=c><u id=e></u><u id=f></u></b>x`
	shadowed, err := dom.Parse(`<my-elem><template shadowrootmode="open">` + content + `</template></my-elem>`)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := dom.Parse(`<my-elem>` + content + `</my-elem>`)
	if err != nil {
		t.Fatal(err)
	}
	inShadow := dom.Find(shadowed, "my-elem").Shadow.Children
	inPage := dom.Find(plain, "my-elem").Children
	for _, c := range []struct{ selector, want string }{
		{"a + b", "b"},
		{"b + b", "c"},
		{"b + a", ""},
		{"a ~ b", "b c"},
		{"a ~ u", ""},
		{"a > b", ""},
		{":first-child", "a e"},
		{":last-child", "c f"},
		{":only-child", ""},
		{":first-of-type", "a b e"},
		{":last-of-type", "a c f"},
		{":only-of-type", "a"},
		{":nth-child(1)", "a e"},
		{":nth-child(2)", "b f"},
		{":nth-child(3)", "c"},
		{":nth-last-child(1)", "c f"},
		{":nth-last-child(2)", "b e"},
		{":nth-last-child(3)", "a"},
		{":nth-of-type(2)", "c f"},
		{":nth-last-of-type(2)", "b e"},
		{"a:has(+ b)", "a"},
		{"b:has(+ b)", "b"},
		{"a:has(~ #c)", "a"},
		{"b:has(~ a)", ""},
	} {
		if got := matchingIDs(t, inShadow, c.selector); got != c.want {
			t.Errorf("%s in a shadow root matches %q, want %q", c.selector, got, c.want)
		}
		if got := matchingIDs(t, inPage, c.selector); got != c.want {
			t.Errorf("%s in the page matches %q, want %q", c.selector, got, c.want)
		}
	}
}

// ":root" is the root of the document, which a shadow tree never holds.
func TestRootSelectorInAShadowTree(t *testing.T) {
	root, sm := parseAndCascade(t, `<html><body><my-elem><template shadowrootmode="open">`+
		`<style>:root{color:red} :root, :host{--w:7px} b{width:var(--w)}</style><b>x</b>`+
		`</template></my-elem></body></html>`)
	host := dom.Find(root, "my-elem")
	b := host.Shadow.Children[1]
	if got := sm[b].Color; got == (Color{255, 0, 0, 255}) {
		t.Errorf("a top-level element of a shadow root matches :root")
	}
	if got := sm[b].Width.Px; got != 7 {
		t.Errorf("a property set on :host has the width %v in the shadow tree, want 7", got)
	}
	if got := matchingIDs(t, []*dom.Node{dom.Find(root, "html")}, ":root"); got != "" {
		t.Errorf(":root matches elements with the ids %q", got)
	}
	if !ParseSelectorList(":root")[0].Matches(dom.Find(root, "html")) {
		t.Error(":root does not match the root of the document")
	}
}

// A counter reset on a sibling replaces the one a previous sibling created,
// instead of nesting in it (css-lists-3 §4.4.2).
func TestCounterResetAmongTheTopNodesOfAShadowRoot(t *testing.T) {
	root, sm := parseAndCascade(t, `<my-elem><template shadowrootmode="open">`+
		`<b></b><b></b><b><i></i></b><style>b, i{counter-reset:n 1} :is(b, i)::before{content:counters(n, ".")}</style>`+
		`</template></my-elem>`)
	top := dom.Find(root, "my-elem").Shadow.Children
	for i, want := range []string{"1", "1", "1"} {
		if got := sm[top[i]].Before.Content; got != want {
			t.Errorf("top-level element %d has the counters %q, want %q", i, got, want)
		}
	}
	if got := sm[top[2].Children[0]].Before.Content; got != "1.1" {
		t.Errorf("a nested element has the counters %q, want %q", got, "1.1")
	}
}

// A counter of the host is inherited, not replaced: the top-level elements of
// the shadow root are inside its scope.
func TestCounterOfAHostReachesItsShadowRoot(t *testing.T) {
	root, sm := parseAndCascade(t, `<my-elem style="counter-reset:n 5"><template shadowrootmode="open">`+
		`<b></b><b></b><style>b{counter-reset:n 1} b::before{content:counters(n, ".")}</style>`+
		`</template></my-elem>`)
	top := dom.Find(root, "my-elem").Shadow.Children
	for i := range 2 {
		if got := sm[top[i]].Before.Content; got != "5.1" {
			t.Errorf("top-level element %d has the counters %q, want %q", i, got, "5.1")
		}
	}
}

// An element in no tree is alone: it is the first and the last child. So is one
// whose host has lost its shadow root since.
func TestSiblingSelectorsOnADetachedElement(t *testing.T) {
	for name, n := range map[string]*dom.Node{
		"a detached element":                {Type: dom.Element, Tag: "b"},
		"an element of a host with no root": {Type: dom.Element, Tag: "b", ShadowHost: &dom.Node{Type: dom.Element, Tag: "my-elem"}},
	} {
		for selector, want := range map[string]bool{
			":first-child": true, ":last-child": true, ":first-of-type": true, ":last-of-type": true,
			":nth-child(2)": false, ":nth-last-child(2)": false, "b + b": false, ":has(+ b)": false,
		} {
			if got := ParseSelectorList(selector)[0].Matches(n); got != want {
				t.Errorf("%s matches %s: %v, want %v", selector, name, got, want)
			}
		}
	}
}

// BenchmarkSiblingSelectors matches selectors that look at siblings against
// the elements of an ordinary list, which is in no shadow tree.
func BenchmarkSiblingSelectors(b *testing.B) {
	root, err := dom.Parse("<ul>" + strings.Repeat("<li></li>", 8) + "</ul>")
	if err != nil {
		b.Fatal(err)
	}
	items := dom.Find(root, "ul").Children
	for _, selector := range []string{"li + li", ":first-child", ":last-of-type"} {
		s := ParseSelectorList(selector)[0]
		b.Run(selector, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				for _, n := range items {
					s.Matches(n)
				}
			}
		})
	}
}
