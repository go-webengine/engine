// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"slices"

	"github.com/dop251/goja"

	"github.com/go-webengine/engine/dom"
)

// A shadow root is no *dom.Node: the nodes at its top have no Parent, and
// layout, cascade and hit-testing rely on that. Scripts nevertheless use it as
// a node, so the binding stands two nodes in for it:
//
//   - shadowNode, one per root for as long as the document lives, is what
//     listeners and mutation observers are registered on. It never has
//     children, so handing the root itself to appendChild moves nothing;
//   - shadowView, built for one read, holds the root's children, so the helpers
//     that read an element or a fragment read a shadow root too.

// shadowTag is the tag of both, the one dom gives document fragments.
const shadowTag = "#fragment"

// shadowNode returns the node that stands for sr as a listener or a target.
func (b *binder) shadowNode(sr *dom.ShadowRoot) *dom.Node {
	if n := b.shadowNodes[sr]; n != nil {
		return n
	}
	if b.shadowNodes == nil {
		b.shadowNodes = map[*dom.ShadowRoot]*dom.Node{}
	}
	n := &dom.Node{Type: dom.Element, Tag: shadowTag, ShadowHost: sr.Host}
	b.shadowNodes[sr] = n
	return n
}

// isShadowNode reports whether n was made by shadowNode.
func isShadowNode(n *dom.Node) bool { return n.Tag == shadowTag && n.ShadowHost != nil }

// shadowView returns a node to read sr's tree through. Its children keep their
// own (nil) Parent, so it must not be written to.
func shadowView(sr *dom.ShadowRoot) *dom.Node {
	return &dom.Node{Type: dom.Element, Tag: shadowTag, Children: sr.Children}
}

// parentNode wraps n's parent, which is the shadow root for a node at its top.
func (b *binder) parentNode(n *dom.Node) goja.Value {
	if sr := dom.HoldingShadowRoot(n); sr != nil {
		return b.wrapShadowRoot(sr)
	}
	return b.wrap(n.Parent)
}

// rootNode wraps the root getRootNode finds: the shadow root for a node of a
// shadow tree, unless composed asks for the root of the tree its host is in.
func (b *binder) rootNode(n *dom.Node, composed bool) goja.Value {
	r := getRootNode(n, composed)
	if !composed {
		if sr := dom.HoldingShadowRoot(r); sr != nil {
			return b.wrapShadowRoot(sr)
		}
	}
	return b.wrap(r)
}

// eventParent returns the node an event visits after cur within one tree: the
// parent, then the shadow root the tree hangs from. The step from a shadow root
// to its host changes the event's target, so dispatch takes it itself.
func (b *binder) eventParent(cur *dom.Node) *dom.Node {
	if cur.Parent != nil || isShadowNode(cur) {
		return cur.Parent
	}
	if sr := dom.HoldingShadowRoot(cur); sr != nil {
		return b.shadowNode(sr)
	}
	return nil
}

// treeHost returns the host of the shadow tree n is in, or nil.
func treeHost(n *dom.Node) *dom.Node {
	if sr := dom.HoldingShadowRoot(getRootNode(n, false)); sr != nil {
		return sr.Host
	}
	return nil
}

// shadowInsert inserts child before ref (at the end when ref is nil).
func (b *binder) shadowInsert(sr *dom.ShadowRoot, child, ref *dom.Node) {
	b.mustTake(sr, child)
	sr.InsertBefore(child, ref)
	b.recordChildListMutation(b.shadowNode(sr), []*dom.Node{child}, nil)
}

// shadowRemove takes child out of sr.
func (b *binder) shadowRemove(sr *dom.ShadowRoot, child *dom.Node) {
	sr.RemoveChild(child)
	b.recordChildListMutation(b.shadowNode(sr), nil, []*dom.Node{child})
}

// shadowReplace puts nodes where old is in sr. One of them may be old itself.
func (b *binder) shadowReplace(sr *dom.ShadowRoot, old *dom.Node, nodes []*dom.Node) {
	// The first node after old that stays where it is.
	ref := nextSibling(old)
	for ref != nil && slices.Contains(nodes, ref) {
		ref = nextSibling(ref)
	}
	for _, c := range nodes {
		b.shadowInsert(sr, c, ref)
	}
	if !slices.Contains(nodes, old) {
		b.shadowRemove(sr, old)
	}
}

// coerceNodes is coerceNode for every argument of a call that inserts them into
// sr. It throws before anything moves when one of them cannot go there.
func (b *binder) coerceNodes(sr *dom.ShadowRoot, args []goja.Value) []*dom.Node {
	out := make([]*dom.Node, 0, len(args))
	for _, a := range args {
		n := b.coerceNode(a)
		b.mustTake(sr, n)
		out = append(out, n)
	}
	return out
}

// mustTake throws when n holds sr's host, which would then be inside itself.
func (b *binder) mustTake(sr *dom.ShadowRoot, n *dom.Node) {
	if dom.HasAncestor(sr.Host, n) {
		panic(b.domException("HierarchyRequestError", "the new child contains the shadow root's host"))
	}
}

// defineShadowRoot gives o the members a shadow root has as a Node, a
// ParentNode and a NonElementParentNode, plus innerHTML and event listeners.
func (b *binder) defineShadowRoot(o *goja.Object, sr *dom.ShadowRoot) {
	self := b.shadowNode(sr)
	view := func() *dom.Node { return shadowView(sr) }

	b.accessor(o, "nodeType", func() goja.Value { return b.vm.ToValue(11) }, nil)
	b.accessor(o, "nodeName", func() goja.Value { return b.vm.ToValue("#document-fragment") }, nil)
	b.accessor(o, "parentNode", func() goja.Value { return goja.Null() }, nil)
	b.accessor(o, "parentElement", func() goja.Value { return goja.Null() }, nil)
	b.accessor(o, "ownerDocument", func() goja.Value { return b.documentValue() }, nil)
	b.accessor(o, "isConnected", func() goja.Value { return b.vm.ToValue(rooted(self, b.root)) }, nil)

	b.accessor(o, "childNodes", func() goja.Value { return b.wrapList(sr.Children) }, nil)
	b.accessor(o, "children", func() goja.Value { return b.wrapList(elementChildren(view())) }, nil)
	b.accessor(o, "childElementCount", func() goja.Value {
		return b.vm.ToValue(len(elementChildren(view())))
	}, nil)
	b.accessor(o, "firstChild", func() goja.Value { return b.wrap(firstChild(view())) }, nil)
	b.accessor(o, "lastChild", func() goja.Value { return b.wrap(lastChild(view())) }, nil)
	b.accessor(o, "firstElementChild", func() goja.Value { return b.wrap(firstElementChild(view())) }, nil)
	b.accessor(o, "lastElementChild", func() goja.Value { return b.wrap(lastElementChild(view())) }, nil)

	b.accessor(o, "textContent",
		func() goja.Value { return b.vm.ToValue(dom.TextContent(view())) },
		func(v goja.Value) {
			old := sr.Children
			text := ""
			if !goja.IsNull(v) && !goja.IsUndefined(v) {
				text = v.String()
			}
			sr.SetTextContent(text)
			b.recordChildListMutation(self, sr.Children, old)
		})
	b.accessor(o, "innerHTML",
		func() goja.Value { return b.vm.ToValue(dom.InnerHTML(view())) },
		func(v goja.Value) {
			old := sr.Children
			src := ""
			if !goja.IsNull(v) {
				src = v.String()
			}
			if err := sr.SetInnerHTML(src); err != nil {
				b.logf("innerHTML: %v", err)
				return
			}
			b.recordChildListMutation(self, sr.Children, old)
		})

	o.Set("appendChild", func(call goja.FunctionCall) goja.Value {
		child := b.node(call.Argument(0))
		if child == nil {
			return goja.Null()
		}
		b.shadowInsert(sr, child, nil)
		return call.Argument(0)
	})
	o.Set("insertBefore", func(call goja.FunctionCall) goja.Value {
		child := b.node(call.Argument(0))
		if child == nil {
			return goja.Null()
		}
		b.shadowInsert(sr, child, b.node(call.Argument(1)))
		return call.Argument(0)
	})
	o.Set("removeChild", func(call goja.FunctionCall) goja.Value {
		child := b.node(call.Argument(0))
		if child == nil || dom.HoldingShadowRoot(child) != sr {
			return goja.Null()
		}
		b.shadowRemove(sr, child)
		return call.Argument(0)
	})
	o.Set("replaceChild", func(call goja.FunctionCall) goja.Value {
		child, old := b.node(call.Argument(0)), b.node(call.Argument(1))
		if child == nil || old == nil || dom.HoldingShadowRoot(old) != sr {
			return goja.Null()
		}
		b.shadowReplace(sr, old, []*dom.Node{child})
		return call.Argument(1)
	})
	o.Set("append", func(call goja.FunctionCall) goja.Value {
		for _, c := range b.coerceNodes(sr, call.Arguments) {
			b.shadowInsert(sr, c, nil)
		}
		return goja.Undefined()
	})
	o.Set("prepend", func(call goja.FunctionCall) goja.Value {
		nodes := b.coerceNodes(sr, call.Arguments)
		for i := len(nodes) - 1; i >= 0; i-- {
			b.shadowInsert(sr, nodes[i], firstChild(view()))
		}
		return goja.Undefined()
	})
	o.Set("replaceChildren", func(call goja.FunctionCall) goja.Value {
		nodes := b.coerceNodes(sr, call.Arguments)
		old := sr.Children
		sr.SetTextContent("")
		b.recordChildListMutation(self, nil, old)
		for _, c := range nodes {
			b.shadowInsert(sr, c, nil)
		}
		return goja.Undefined()
	})

	o.Set("hasChildNodes", func(goja.FunctionCall) goja.Value {
		return b.vm.ToValue(len(sr.Children) > 0)
	})
	o.Set("contains", func(call goja.FunctionCall) goja.Value {
		n := b.node(call.Argument(0))
		return b.vm.ToValue(n != nil && dom.HoldingShadowRoot(getRootNode(n, false)) == sr)
	})
	o.Set("compareDocumentPosition", func(call goja.FunctionCall) goja.Value {
		return b.vm.ToValue(compareDocumentPosition(self, b.node(call.Argument(0))))
	})
	o.Set("getRootNode", func(call goja.FunctionCall) goja.Value {
		opts, _ := call.Argument(0).(*goja.Object)
		return b.rootNode(self, optBool(opts, "composed"))
	})
	o.Set("getElementById", func(call goja.FunctionCall) goja.Value {
		return b.wrap(byID(view(), call.Argument(0).String()))
	})
	o.Set("querySelector", func(call goja.FunctionCall) goja.Value {
		if got := b.query(view(), call.Argument(0).String(), true); len(got) > 0 {
			return b.wrap(got[0])
		}
		return goja.Null()
	})
	o.Set("querySelectorAll", func(call goja.FunctionCall) goja.Value {
		return b.wrapList(b.query(view(), call.Argument(0).String(), false))
	})

	o.Set("addEventListener", func(call goja.FunctionCall) goja.Value {
		opts, _ := call.Argument(2).(*goja.Object)
		b.addListener(self, call.Argument(0).String(), call.Argument(1), optBool(opts, "once"))
		return goja.Undefined()
	})
	o.Set("removeEventListener", func(call goja.FunctionCall) goja.Value {
		b.removeListener(self, call.Argument(0).String(), call.Argument(1))
		return goja.Undefined()
	})
	o.Set("dispatchEvent", func(call goja.FunctionCall) goja.Value {
		b.dispatch(self, eventType(call.Argument(0)), call.Argument(0))
		return b.vm.ToValue(true)
	})
}
