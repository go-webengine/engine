package js

import (
	"github.com/dop251/goja"

	"github.com/go-webengine/engine/dom"
)

// htmlSource returns the string a script assigned to innerHTML or outerHTML.
// Both declare [LegacyNullToEmptyString]: null empties, undefined is a word.
func htmlSource(v goja.Value) string {
	if goja.IsNull(v) {
		return ""
	}
	return v.String()
}

// setOuterHTML replaces n by the nodes src gives, parsed as the content of the
// parent of n. An element without a parent stays as it is, and the root element
// of a document cannot be replaced.
//
// See https://html.spec.whatwg.org/multipage/dynamic-markup-insertion.html#the-outerhtml-property
func (b *binder) setOuterHTML(n *dom.Node, src string) {
	root, parent := dom.HoldingShadowRoot(n), n.Parent
	if root == nil && parent == nil {
		return
	}
	if parent != nil && parent.Type == dom.Document {
		panic(b.domException("NoModificationAllowedError", "the root element of a document cannot be replaced"))
	}
	// A shadow root is not an element: its content is parsed as that of a <body>.
	nodes, err := dom.ParseFragmentIn(parent, src)
	if err != nil {
		b.logf("outerHTML: %v", err)
		return
	}
	if root != nil {
		b.shadowReplace(root, n, nodes)
		return
	}
	for _, c := range nodes {
		dom.InsertBefore(parent, c, n)
	}
	dom.RemoveChild(parent, n)
	b.recordChildListMutation(parent, nodes, []*dom.Node{n})
}

// mustTakeHTML throws when insertAdjacentHTML cannot insert at position, which
// is in lower case: no such position, or a place beside an element that has no
// parent or is the root of a document.
//
// See https://html.spec.whatwg.org/multipage/dynamic-markup-insertion.html#the-insertadjacenthtml()-method
func (b *binder) mustTakeHTML(n *dom.Node, position string) {
	switch position {
	case "afterbegin", "beforeend":
	case "beforebegin", "afterend":
		if dom.HoldingShadowRoot(n) == nil && (n.Parent == nil || n.Parent.Type == dom.Document) {
			panic(b.domException("NoModificationAllowedError", "the element has no parent to insert into"))
		}
	default:
		panic(b.domException("SyntaxError", "'"+position+"' is not a position"))
	}
}
