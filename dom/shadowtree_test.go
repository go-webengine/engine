// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import (
	"slices"
	"strings"
	"testing"
)

// shadowed returns a new element with an empty shadow root.
func shadowed(tag string) (*Node, *ShadowRoot) {
	host := NewElement(tag)
	host.Shadow = &ShadowRoot{Host: host}
	return host, host.Shadow
}

// shadowHTML serialises the content of a shadow root.
func shadowHTML(sr *ShadowRoot) string {
	return InnerHTML(&Node{Type: Element, Children: sr.Children})
}

func assertShadow(t *testing.T, sr *ShadowRoot, want string) {
	t.Helper()
	if got := shadowHTML(sr); got != want {
		t.Errorf("shadow tree = %q, want %q", got, want)
	}
	for _, c := range sr.Children {
		assertHeldBy(t, c, sr.Host)
		if c.Parent != nil {
			t.Errorf("<%s> at the top of a shadow tree has a parent", c.Tag)
		}
	}
}

// assertHeldBy checks that n and all its descendants name host as the host of
// their shadow tree.
func assertHeldBy(t *testing.T, n, host *Node) {
	t.Helper()
	if n.ShadowHost != host {
		t.Errorf("%s: wrong shadow host", OuterHTML(n))
	}
	for _, c := range n.Children {
		assertHeldBy(t, c, host)
	}
}

func fragmentOf(children ...*Node) *Node {
	f := &Node{Type: Element, Tag: "#fragment"}
	for _, c := range children {
		AppendChild(f, c)
	}
	return f
}

func TestShadowRootInsertBefore(t *testing.T) {
	_, sr := shadowed("my-widget")
	a, b, c := NewElement("a"), NewElement("b"), NewElement("i")
	sr.AppendChild(a)
	sr.AppendChild(b)
	sr.InsertBefore(c, b)
	assertShadow(t, sr, "<a></a><i></i><b></b>")

	sr.InsertBefore(b, a)
	assertShadow(t, sr, "<b></b><a></a><i></i>")

	sr.InsertBefore(a, a)
	assertShadow(t, sr, "<b></b><a></a><i></i>")

	sr.InsertBefore(b, NewElement("p"))
	assertShadow(t, sr, "<a></a><i></i><b></b>")

	sr.InsertBefore(nil, a)
	sr.AppendChild(nil)
	assertShadow(t, sr, "<a></a><i></i><b></b>")

	// A node that is its own reference but not in the tree is appended.
	u := NewElement("u")
	sr.InsertBefore(u, u)
	assertShadow(t, sr, "<a></a><i></i><b></b><u></u>")
}

func TestShadowRootInsertsAFragmentsChildrenInOrder(t *testing.T) {
	_, sr := shadowed("my-widget")
	last := NewElement("p")
	sr.AppendChild(last)
	f := fragmentOf(NewElement("a"), NewText("x"), NewElement("b"))
	sr.InsertBefore(f, last)
	assertShadow(t, sr, "<a></a>x<b></b><p></p>")
	if len(f.Children) != 0 {
		t.Errorf("the fragment keeps %d children", len(f.Children))
	}
}

func TestShadowRootDoesNotDisturbAnEarlierSlice(t *testing.T) {
	_, sr := shadowed("my-widget")
	a, b := NewElement("a"), NewElement("b")
	sr.AppendChild(a)
	sr.AppendChild(b)
	before := sr.Children
	sr.InsertBefore(NewElement("i"), a)
	sr.RemoveChild(a)
	if !slices.Equal(before, []*Node{a, b}) {
		t.Error("a slice taken before the changes was written to")
	}
}

func TestShadowRootRemoveChild(t *testing.T) {
	_, sr := shadowed("my-widget")
	a, b, inner := NewElement("a"), NewElement("b"), NewElement("i")
	AppendChild(a, inner)
	sr.AppendChild(a)
	sr.AppendChild(b)
	sr.RemoveChild(inner)
	sr.RemoveChild(NewElement("p"))
	assertShadow(t, sr, "<a><i></i></a><b></b>")
	sr.RemoveChild(a)
	assertShadow(t, sr, "<b></b>")
	assertHeldBy(t, a, nil)
}

func TestShadowRootSetInnerHTML(t *testing.T) {
	_, sr := shadowed("my-widget")
	old := NewElement("p")
	AppendChild(old, NewElement("b"))
	sr.AppendChild(old)
	if err := sr.SetInnerHTML("<a><i>x</i></a>y"); err != nil {
		t.Fatal(err)
	}
	assertShadow(t, sr, "<a><i>x</i></a>y")
	assertHeldBy(t, old, nil)

	if err := sr.SetInnerHTML(strings.Repeat("<div>", 600)); err == nil {
		t.Error("markup nested 600 deep was accepted")
	}
	assertShadow(t, sr, "<a><i>x</i></a>y")

	if err := sr.SetInnerHTML(""); err != nil {
		t.Fatal(err)
	}
	assertShadow(t, sr, "")
}

func TestShadowRootSetTextContent(t *testing.T) {
	_, sr := shadowed("my-widget")
	old := NewElement("p")
	sr.AppendChild(old)
	sr.SetTextContent("a<b")
	assertShadow(t, sr, "a&lt;b")
	assertHeldBy(t, old, nil)
	sr.SetTextContent("")
	if len(sr.Children) != 0 {
		t.Errorf("an empty text left %d nodes", len(sr.Children))
	}
}

func TestNodesMoveBetweenTrees(t *testing.T) {
	host, sr := shadowed("my-widget")
	host2, sr2 := shadowed("my-other")
	n := NewElement("p")
	AppendChild(n, NewElement("b"))

	light := NewElement("div")
	AppendChild(light, n)
	sr.AppendChild(n)
	assertShadow(t, sr, "<p><b></b></p>")
	if len(light.Children) != 0 {
		t.Error("the old parent still holds the node")
	}

	sr2.AppendChild(n)
	assertShadow(t, sr, "")
	assertShadow(t, sr2, "<p><b></b></p>")

	// Into an element of the first tree: the node changes hosts with it.
	in := NewElement("div")
	sr.AppendChild(in)
	AppendChild(in, n)
	assertShadow(t, sr2, "")
	assertShadow(t, sr, "<div><p><b></b></p></div>")

	InsertBefore(light, n, nil)
	assertShadow(t, sr, "<div></div>")
	assertHeldBy(t, n, nil)

	// A top moved straight into the light DOM leaves its root.
	AppendChild(light, in)
	assertShadow(t, sr, "")
	assertHeldBy(t, in, nil)
	_, _ = host, host2
}

func TestRemovedNodesLeaveTheShadowTree(t *testing.T) {
	_, sr := shadowed("my-widget")
	box, a, b := NewElement("div"), NewElement("a"), NewElement("b")
	AppendChild(b, NewElement("i"))
	AppendChild(box, a)
	AppendChild(box, b)
	sr.AppendChild(box)
	assertHeldBy(t, box, sr.Host)
	RemoveChild(NewElement("p"), a) // not its parent: nothing happens
	assertHeldBy(t, a, sr.Host)
	RemoveChild(box, a)
	assertHeldBy(t, a, nil)
	clearChildren(box)
	assertHeldBy(t, b, nil)
	assertShadow(t, sr, "<div></div>")
}

func TestInsertionsThatWouldLoopAreRefused(t *testing.T) {
	host, sr := shadowed("my-widget")
	outer := NewElement("div")
	AppendChild(outer, host)
	in := NewElement("p")
	sr.AppendChild(in)

	sr.AppendChild(host)
	sr.InsertBefore(outer, in)
	AppendChild(in, host)
	AppendChild(in, outer)
	InsertBefore(in, outer, nil)
	AppendChild(in, in)
	InsertBefore(host, outer, nil)

	assertShadow(t, sr, "<p></p>")
	if len(in.Children) != 0 {
		t.Errorf("the element in the shadow tree took %d children", len(in.Children))
	}
	if host.Parent != outer || outer.Parent != nil || !slices.Equal(outer.Children, []*Node{host}) {
		t.Error("a refused insertion moved a node")
	}
	if len(host.Children) != 0 {
		t.Error("the host took its own parent")
	}
}

func TestHasAncestor(t *testing.T) {
	host, sr := shadowed("my-widget")
	outer, in, leaf := NewElement("div"), NewElement("p"), NewText("x")
	AppendChild(outer, host)
	AppendChild(in, leaf)
	sr.AppendChild(in)
	for _, c := range []struct {
		name        string
		n, ancestor *Node
		want        bool
	}{
		{"itself", leaf, leaf, true},
		{"parent", leaf, in, true},
		{"the host", leaf, host, true},
		{"above the host", leaf, outer, true},
		{"a top and its host", in, host, true},
		{"a leaf is above nothing else", in, leaf, false},
		{"downwards", outer, in, false},
		{"a stranger", leaf, NewElement("i"), false},
		{"a stranger with a child", leaf, fragmentOf(NewElement("i")), false},
		{"no ancestor", leaf, nil, false},
		{"no node", nil, in, false},
		{"neither", nil, nil, false},
	} {
		if got := HasAncestor(c.n, c.ancestor); got != c.want {
			t.Errorf("%s: HasAncestor = %v, want %v", c.name, got, c.want)
		}
	}
}

// The content of a <template> hangs from no Parent and no ShadowHost, but a
// template holding itself through it would still make every walk endless.
func TestHasAncestorOfTemplateContent(t *testing.T) {
	outer, tmpl, in, leaf := NewElement("div"), NewElement("template"), NewElement("p"), NewText("x")
	AppendChild(outer, tmpl)
	AppendChild(tmpl.Content, in)
	AppendChild(in, leaf)
	nested, deep := NewElement("template"), NewElement("b")
	AppendChild(in, nested)
	AppendChild(nested.Content, deep)
	host, sr := shadowed("my-widget")
	AppendChild(in, host)
	shaded := NewElement("i")
	sr.AppendChild(shaded)
	empty := NewElement("template")
	for _, c := range []struct {
		name        string
		n, ancestor *Node
		want        bool
	}{
		{"the content and its template", tmpl.Content, tmpl, true},
		{"the content of an empty template", empty.Content, empty, true},
		{"a node in the content and the template", leaf, tmpl, true},
		{"a node in the content and what holds the template", leaf, outer, true},
		{"through two templates", deep, tmpl, true},
		{"through a shadow tree in the content", shaded, tmpl, true},
		{"downwards", tmpl, in, false},
		{"the template and its content", tmpl, tmpl.Content, false},
		{"another template", leaf, empty, false},
		{"a nested template that does not hold the node", leaf, nested, false},
	} {
		if got := HasAncestor(c.n, c.ancestor); got != c.want {
			t.Errorf("%s: HasAncestor = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestInTreeOf(t *testing.T) {
	root, tmpl, in := NewElement("div"), NewElement("template"), NewElement("p")
	host, sr := shadowed("my-widget")
	shaded := NewElement("i")
	AppendChild(root, tmpl)
	AppendChild(root, host)
	AppendChild(tmpl.Content, in)
	sr.AppendChild(shaded)
	for _, c := range []struct {
		name    string
		n, root *Node
		want    bool
	}{
		{"itself", root, root, true},
		{"a child", tmpl, root, true},
		{"a node in a shadow tree", shaded, root, true},
		{"the content of a template", tmpl.Content, root, false},
		{"a node in the content", in, root, false},
		{"a node in the content, from the content", in, tmpl.Content, true},
		{"downwards", root, tmpl, false},
		{"no root", in, nil, false},
		{"no node", nil, root, false},
	} {
		if got := InTreeOf(c.n, c.root); got != c.want {
			t.Errorf("%s: InTreeOf = %v, want %v", c.name, got, c.want)
		}
	}
}

// Parsed templates and created ones alike refuse to go into their own content.
// The tree is checked link by link: serializing one that has a loop would
// overflow the stack, which no test can recover from.
func TestTemplateStaysOutOfItsOwnContent(t *testing.T) {
	parsed := NewElement("div")
	if err := SetInnerHTML(parsed, "<template><p></p></template>"); err != nil {
		t.Fatal(err)
	}
	created := NewElement("template")
	AppendChild(created.Content, NewElement("p"))
	AppendChild(NewElement("div"), created)
	for name, tmpl := range map[string]*Node{"parsed": parsed.Children[0], "created": created} {
		t.Run(name, func(t *testing.T) {
			holder, p := tmpl.Parent, tmpl.Content.Children[0]
			AppendChild(tmpl.Content, tmpl)
			AppendChild(p, tmpl)
			InsertBefore(tmpl.Content, tmpl, p)
			AppendChild(p, holder)
			if tmpl.Parent != holder || !slices.Equal(holder.Children, []*Node{tmpl}) || holder.Parent != nil {
				t.Error("a refused insertion moved a node")
			}
			if !slices.Equal(tmpl.Content.Children, []*Node{p}) || len(p.Children) != 0 {
				t.Error("the template is in its own content")
			}
		})
	}
}

// Building a deep tree one node at a time inserts a leaf under an ever deeper
// parent: walking up each time would make that quadratic. The Parent link set by
// hand below is one that only such a walk can see, since the leaf does not list
// the node as its child.
func TestHasAncestorDoesNotWalkForALeaf(t *testing.T) {
	leaf, n := NewElement("p"), NewElement("b")
	n.Parent = leaf
	if HasAncestor(n, leaf) {
		t.Error("walked up from the node to look for one that has no children")
	}
	AppendChild(leaf, NewText("x"))
	if !HasAncestor(n, leaf) {
		t.Error("did not walk up for a node that has children")
	}
}

func TestHoldingShadowRoot(t *testing.T) {
	host, sr := shadowed("my-widget")
	top, inner := NewElement("p"), NewElement("b")
	AppendChild(top, inner)
	sr.AppendChild(top)
	if got := HoldingShadowRoot(top); got != sr {
		t.Errorf("a top is held by %v", got)
	}
	for name, n := range map[string]*Node{"nil": nil, "inner": inner, "host": host} {
		if HoldingShadowRoot(n) != nil {
			t.Errorf("%s: held by a shadow root", name)
		}
	}
}
