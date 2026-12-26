package layout

import (
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// TestBuildIndexDescendsIntoNestedInlineBox covers the subtree an atomic
// inline-level box keeps OUTSIDE Box.Children: display:inline-flex (and
// inline-block) put their content in InlineItem.NestedBox, so a walk that only
// visits Children never reaches it.
//
// The failure mode is specific and easy to miss: the PIXELS are correct the
// whole time, only the REPORTED geometry is empty. Everything reading
// BuildIndex — getBoundingClientRect, offsetWidth/Height, getComputedStyle's
// width/height, and the anchor registry that resolves a positioned element
// against its anchor's rect — then behaves as though those elements were
// display:none. A pixel gate cannot see this class of defect at all; it was
// found by comparing per-element boxes against a reference browser.
func TestBuildIndexDescendsIntoNestedInlineBox(t *testing.T) {
	root, err := dom.Parse(`<html><body style="margin:0">
		<div id="outer" style="display:inline-flex; width:264px; height:32px">
			<button id="inner" style="width:100px; height:20px"></button>
		</div>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	box, _ := LayoutDocument(root, css.Cascade(root), 800, fakeMeasurer{}, nil)
	if box == nil {
		t.Fatal("no layout box")
	}
	idx := BuildIndex(box)

	inner := findByID(root, "inner")
	if inner == nil {
		t.Fatal("fixture element not found")
	}
	r, ok := idx[inner]
	if !ok {
		r = Rect{}
	}
	if !ok {
		t.Fatal("the element inside display:inline-flex has no index entry at all — " +
			"BuildIndex did not descend into InlineItem.NestedBox, so every consumer " +
			"(getBoundingClientRect / offset* / getComputedStyle / anchor resolution) " +
			"reports it as display:none even though it paints")
	}
	if r.W <= 0 || r.H <= 0 {
		t.Fatalf("the element inside display:inline-flex indexed as %vx%v, want its real size",
			r.W, r.H)
	}
}

// findByID walks the document for an element id, independent of dom's own
// convenience lookups (this test is about a tree walk, so it does not borrow
// another walker).
func findByID(n *dom.Node, id string) *dom.Node {
	if n.Type == dom.Element && n.ID() == id {
		return n
	}
	for _, c := range n.Children {
		if found := findByID(c, id); found != nil {
			return found
		}
	}
	return nil
}
