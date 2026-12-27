package js

import (
	"slices"
	"strings"

	"github.com/dop251/goja"
	"github.com/go-webengine/engine/dom"
)

// defineDocumentNode gives d, the object that stands for doc, the members a
// document has as a node and as a parent: what it is, what its children are,
// and the methods that change them.
// Reference: https://dom.spec.whatwg.org/#interface-node and #interface-parentnode.
func (b *binder) defineDocumentNode(d *goja.Object, doc *dom.Node) {
	null := func() goja.Value { return goja.Null() }
	ignore := func(goja.Value) {}
	b.accessor(d, "nodeType", func() goja.Value { return b.vm.ToValue(9) }, nil)
	b.accessor(d, "nodeName", func() goja.Value { return b.vm.ToValue("#document") }, nil)
	b.accessor(d, "nodeValue", null, ignore)
	b.accessor(d, "textContent", null, ignore)
	for _, name := range []string{"parentNode", "parentElement", "ownerDocument", "nextSibling", "previousSibling"} {
		b.accessor(d, name, null, nil)
	}
	b.accessor(d, "isConnected", func() goja.Value { return b.vm.ToValue(true) }, nil)

	b.accessor(d, "childNodes", func() goja.Value { return b.wrapList(doc.Children) }, nil)
	b.accessor(d, "children", func() goja.Value { return b.wrapList(elementChildren(doc)) }, nil)
	b.accessor(d, "childElementCount", func() goja.Value { return b.vm.ToValue(len(elementChildren(doc))) }, nil)
	b.accessor(d, "firstChild", func() goja.Value { return b.wrap(firstChild(doc)) }, nil)
	b.accessor(d, "lastChild", func() goja.Value { return b.wrap(lastChild(doc)) }, nil)
	b.accessor(d, "firstElementChild", func() goja.Value { return b.wrap(firstElementChild(doc)) }, nil)
	b.accessor(d, "lastElementChild", func() goja.Value { return b.wrap(lastElementChild(doc)) }, nil)

	d.Set("hasChildNodes", func(goja.FunctionCall) goja.Value { return b.vm.ToValue(len(doc.Children) > 0) })
	d.Set("getRootNode", func(goja.FunctionCall) goja.Value { return d })
	d.Set("contains", func(call goja.FunctionCall) goja.Value {
		return b.vm.ToValue(contains(doc, b.node(call.Argument(0))))
	})
	d.Set("compareDocumentPosition", func(call goja.FunctionCall) goja.Value {
		return b.vm.ToValue(compareDocumentPosition(doc, b.node(call.Argument(0))))
	})
	d.Set("isEqualNode", func(call goja.FunctionCall) goja.Value {
		return b.vm.ToValue(isEqualNode(doc, b.node(call.Argument(0)), 0))
	})
	d.Set("cloneNode", func(call goja.FunctionCall) goja.Value {
		copied := cloneNode(doc, call.Argument(0).ToBoolean())
		copied.Quirks = doc.Quirks
		o := b.vm.NewObject()
		b.cache[copied] = o
		b.defineScriptedDocument(o)
		return o
	})
	b.defineDocumentChanges(d, doc)
}

// defineDocumentChanges gives d the methods that change the children of doc.
// Each checks everything before it changes anything.
func (b *binder) defineDocumentChanges(d *goja.Object, doc *dom.Node) {
	d.Set("appendChild", func(call goja.FunctionCall) goja.Value {
		nodes := flatten(b, b.mustNode(call.Argument(0)))
		b.mustSuitDocument(doc, nodes, nil)
		b.placeInDocument(doc, nodes, nil, nil)
		return call.Argument(0)
	})
	d.Set("insertBefore", func(call goja.FunctionCall) goja.Value {
		n := b.mustNode(call.Argument(0))
		if len(call.Arguments) < 2 {
			panic(b.vm.NewTypeError("insertBefore takes two arguments"))
		}
		following := []*dom.Node(nil)
		if at := call.Argument(1); !goja.IsNull(at) && !goja.IsUndefined(at) {
			following = doc.Children[b.documentChild(doc, at):]
		}
		nodes := flatten(b, n)
		b.mustSuitDocument(doc, nodes, nil)
		b.placeInDocument(doc, nodes, firstOutside(following, nodes), nil)
		return call.Argument(0)
	})
	d.Set("removeChild", func(call goja.FunctionCall) goja.Value {
		i := b.documentChild(doc, call.Argument(0))
		b.placeInDocument(doc, nil, nil, []*dom.Node{doc.Children[i]})
		return call.Argument(0)
	})
	d.Set("replaceChild", func(call goja.FunctionCall) goja.Value {
		n := b.mustNode(call.Argument(0))
		i := b.documentChild(doc, call.Argument(1))
		nodes, old := flatten(b, n), []*dom.Node{doc.Children[i]}
		b.mustSuitDocument(doc, nodes, old)
		b.placeInDocument(doc, nodes, firstOutside(doc.Children[i+1:], nodes), old)
		return call.Argument(1)
	})
	d.Set("append", func(call goja.FunctionCall) goja.Value {
		nodes := b.nodesForDocument(doc, call.Arguments)
		b.placeInDocument(doc, nodes, nil, nil)
		return goja.Undefined()
	})
	d.Set("prepend", func(call goja.FunctionCall) goja.Value {
		nodes := b.nodesForDocument(doc, call.Arguments)
		b.placeInDocument(doc, nodes, firstOutside(doc.Children, nodes), nil)
		return goja.Undefined()
	})
	d.Set("replaceChildren", func(call goja.FunctionCall) goja.Value {
		nodes, old := flatten(b, b.coerceAll(call.Arguments)...), slices.Clone(doc.Children)
		b.mustSuitDocument(doc, nodes, old)
		b.placeInDocument(doc, nodes, nil, old)
		return goja.Undefined()
	})
}

// defineScriptedDocument completes d, the object of a document made by a
// script: a node and a parent like the page's document, with the members that
// find nodes in it and make new ones. An object without a document yet gets an
// empty one.
func (b *binder) defineScriptedDocument(d *goja.Object) {
	doc := b.node(d)
	if doc == nil {
		doc = &dom.Node{Type: dom.Document}
		b.cache[doc] = d
	}
	b.defineDocumentNode(d, doc)

	b.accessor(d, "documentElement", func() goja.Value { return b.wrap(firstElementChild(doc)) }, nil)
	for _, name := range []string{"head", "body"} {
		b.accessor(d, name, func() goja.Value { return b.wrap(partOfHTML(doc, name)) }, nil)
	}

	d.Set("getElementById", func(call goja.FunctionCall) goja.Value {
		return b.wrap(byID(doc, call.Argument(0).String()))
	})
	d.Set("querySelector", func(call goja.FunctionCall) goja.Value {
		return b.wrap(firstChild(&dom.Node{Children: b.query(doc, call.Argument(0).String(), true)}))
	})
	d.Set("querySelectorAll", func(call goja.FunctionCall) goja.Value {
		return b.wrapList(b.query(doc, call.Argument(0).String(), false))
	})
	d.Set("getElementsByTagName", func(call goja.FunctionCall) goja.Value {
		return b.wrapList(byTag(doc, strings.ToLower(call.Argument(0).String())))
	})
	d.Set("getElementsByClassName", func(call goja.FunctionCall) goja.Value {
		return b.wrapList(byClass(doc, strings.Fields(call.Argument(0).String())))
	})

	d.Set("createElement", func(call goja.FunctionCall) goja.Value {
		return b.wrap(dom.NewElement(call.Argument(0).String()))
	})
	d.Set("createElementNS", func(call goja.FunctionCall) goja.Value {
		return b.wrap(dom.NewElement(call.Argument(1).String()))
	})
	d.Set("createTextNode", func(call goja.FunctionCall) goja.Value {
		return b.wrap(dom.NewText(call.Argument(0).String()))
	})
	d.Set("createComment", func(call goja.FunctionCall) goja.Value {
		return b.wrap(dom.NewComment(call.Argument(0).String()))
	})
	d.Set("createDocumentFragment", func(goja.FunctionCall) goja.Value {
		return b.wrap(dom.NewElement("#fragment"))
	})
	d.Set("importNode", func(call goja.FunctionCall) goja.Value {
		return b.wrap(cloneNode(b.node(call.Argument(0)), call.Argument(1).ToBoolean()))
	})
	_ = d.SetPrototype(b.protos["Document"])
}

// partOfHTML returns the first child of doc's html root with the given tag.
func partOfHTML(doc *dom.Node, tag string) *dom.Node {
	for _, root := range elementChildren(doc) {
		for _, n := range elementChildren(root) {
			if root.Tag == "html" && n.Tag == tag {
				return n
			}
		}
	}
	return nil
}

// mustNode returns the node v stands for, and throws a TypeError without one.
func (b *binder) mustNode(v goja.Value) *dom.Node {
	n := b.node(v)
	if n == nil {
		panic(b.vm.NewTypeError("the argument is not a Node"))
	}
	return n
}

// documentChild returns the index in doc of the child v stands for, and throws
// a NotFoundError for a node that is elsewhere.
func (b *binder) documentChild(doc *dom.Node, v goja.Value) int {
	i := slices.Index(doc.Children, b.mustNode(v))
	if i < 0 {
		panic(b.domException("NotFoundError", "the node is not a child of this document"))
	}
	return i
}

// coerceAll turns the arguments of append and its like into nodes.
func (b *binder) coerceAll(args []goja.Value) []*dom.Node {
	nodes := make([]*dom.Node, len(args))
	for i, a := range args {
		nodes[i] = b.coerceNode(a)
	}
	return nodes
}

// nodesForDocument returns the nodes append and prepend insert, once doc can
// take them. Several arguments go through a fragment first, which takes those
// that are children of doc out of it: they do not count twice.
func (b *binder) nodesForDocument(doc *dom.Node, args []goja.Value) []*dom.Node {
	nodes := flatten(b, b.coerceAll(args)...)
	var leaving []*dom.Node
	if len(args) > 1 {
		leaving = nodes
	}
	b.mustSuitDocument(doc, nodes, leaving)
	return nodes
}

// flatten replaces the fragments among nodes by their children. A node given
// twice stands at its last place, as when they are inserted one by one. It
// throws a HierarchyRequestError for a node that is no one's child: a document
// or a shadow root.
func flatten(b *binder, nodes ...*dom.Node) []*dom.Node {
	var flat []*dom.Node
	for _, n := range nodes {
		if n.Type == dom.Document || isShadowNode(n) {
			panic(b.domException("HierarchyRequestError", "a document or a shadow root cannot be inserted"))
		}
		if n.Type == dom.Element && n.Tag == "#fragment" {
			flat = append(flat, n.Children...)
		} else {
			flat = append(flat, n)
		}
	}
	last := make(map[*dom.Node]int, len(flat))
	for i, n := range flat {
		last[n] = i
	}
	kept := make([]*dom.Node, 0, len(last))
	for i, n := range flat {
		if last[n] == i {
			kept = append(kept, n)
		}
	}
	return kept
}

// mustSuitDocument throws a HierarchyRequestError unless doc can hold nodes
// once the children in leaving are gone: no document, no text, no node that
// holds doc itself, and one element at most.
// Reference: https://dom.spec.whatwg.org/#concept-node-ensure-pre-insertion-validity
func (b *binder) mustSuitDocument(doc *dom.Node, nodes, leaving []*dom.Node) {
	elements := 0
	for _, n := range nodes {
		if n.Type == dom.Document || dom.HasAncestor(doc, n) {
			panic(b.domException("HierarchyRequestError", "a document cannot hold a document or its own ancestor"))
		}
		if n.Type == dom.Text {
			panic(b.domException("HierarchyRequestError", "a document cannot hold text"))
		}
		if n.Type == dom.Element {
			elements++
		}
	}
	for _, n := range elementChildren(doc) {
		if !slices.Contains(leaving, n) {
			elements++
		}
	}
	if elements > 1 {
		panic(b.domException("HierarchyRequestError", "a document cannot hold more than one element"))
	}
}

// firstOutside returns the first node of list that is not one of nodes: where
// to insert nodes when some of them stand in list and are about to leave it.
func firstOutside(list, nodes []*dom.Node) *dom.Node {
	moving := make(map[*dom.Node]bool, len(nodes))
	for _, n := range nodes {
		moving[n] = true
	}
	for _, n := range list {
		if !moving[n] {
			return n
		}
	}
	return nil
}

// placeInDocument takes old out of doc and puts nodes before ref, or last
// without one, as one change for the observers.
func (b *binder) placeInDocument(doc *dom.Node, nodes []*dom.Node, ref *dom.Node, old []*dom.Node) {
	for _, n := range old {
		dom.RemoveChild(doc, n)
	}
	for _, n := range nodes {
		dom.InsertBefore(doc, n, ref)
	}
	b.recordChildListMutation(doc, nodes, old)
}
