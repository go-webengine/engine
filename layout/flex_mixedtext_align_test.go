// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package layout

import "testing"

// TestFlexMixedTextAndImageHonorsAlignItems is the confirmed real-world
// regression reported against engine v0.17.0 by go-slides (a Marp-like deck
// tool embedding this engine): a `display:flex` header holding an `<img>`
// followed by a bare text node (no wrapping element — the "bare text" case
// their report names explicitly) always sat the text glued to the image's
// bottom edge, with every align-items value (flex-start/center/flex-end/
// stretch) silently ignored.
//
// Root cause: flexItems only ever collects ELEMENT children (see its own doc
// comment), so a bare text node never becomes a real flex item for flexRow's
// cross-axis machinery (crossOffset et al, which already honours align-items
// correctly — see TestFlexAlignSelf). flex()'s own hasDirectText branch
// instead falls all the way back to plain inline-formatting-context layout
// for ANY container mixing bare text with elements, which positions items by
// ordinary CSS 2.1 vertical-align:baseline — and a replaced element's (the
// <img>'s) baseline synthesizes to its own BOTTOM edge (no descent), so a
// shorter text item next to it always ended up near the image's bottom
// regardless of align-items, which that fallback path never even read.
func TestFlexMixedTextAndImageHonorsAlignItems(t *testing.T) {
	cases := []struct {
		ai   string
		want float64 // text item's Y within an 80px-tall line
	}{
		{"flex-start", 0},
		{"center", 30},   // (80-20)/2
		{"flex-end", 60}, // 80-20
		{"stretch", 0},   // no cross size to grow into; cross-start-flush
	}
	for _, c := range cases {
		root, sm, sizes := imgSizeHTML(t, `<html><body style="margin:0">`+
			`<div style="display:flex;align-items:`+c.ai+`">`+
			`<img style="height:80px;width:40px">T`+
			`</div></body></html>`, 40, 80)
		box, _ := LayoutDocument(root, sm, 400, fakeMeasurer{}, sizes)
		outer := findBox(box, "div")
		if len(outer.Lines) != 1 || len(outer.Lines[0].Items) != 2 {
			t.Fatalf("align-items:%s: lines/items = %v, want one line of 2 items", c.ai, outer.Lines)
		}
		textItem := outer.Lines[0].Items[1]
		assertF(t, "align-items:"+c.ai+" text.Y", textItem.Y, c.want)
		// The container's own height must track the tallest item (the
		// image), never gaining phantom baseline-descent room no item
		// actually occupies.
		assertF(t, "align-items:"+c.ai+" outer.H", outer.H, 80)
	}
}

// TestFlexMixedTextAndImageDefaultAlignItems covers the SAME shape with no
// align-items declared at all (the real go-slides/Marp theme's own header
// rule: `header{display:flex}`, no align-items) — the initial value is
// stretch, which this fallback treats as cross-start-flush (see the case
// above), not the pre-fix baseline-glued-to-bottom behaviour.
func TestFlexMixedTextAndImageDefaultAlignItems(t *testing.T) {
	root, sm, sizes := imgSizeHTML(t, `<html><body style="margin:0">`+
		`<div style="display:flex">`+
		`<img style="height:80px;width:40px">T`+
		`</div></body></html>`, 40, 80)
	box, _ := LayoutDocument(root, sm, 400, fakeMeasurer{}, sizes)
	outer := findBox(box, "div")
	textItem := outer.Lines[0].Items[1]
	assertF(t, "default align-items text.Y", textItem.Y, 0)
	assertF(t, "default align-items outer.H", outer.H, 80)
}

// TestFlexMixedTextAndNestedBoxItemFollowsAlignItems covers
// alignInlineFlexItems' own NestedBox branch: an item in the bare-text flex
// fallback line (see TestFlexMixedTextAndImageHonorsAlignItems above) can
// itself be an atomic inline-level element that carries a SECOND, independent
// box tree off the InlineItem (an inline-flex or inline-block — the same
// NestedBox mechanism TestInlineFlexNestedBoxFollowsOuterTranslation in
// inlineflex_test.go covers for an outer flex/grid translation). When
// align-items repositions such an item within the fallback's single line, the
// NestedBox's own stored position must be translated along with it — the
// general "a secondary box nothing walks" defect class round 45 fixed for
// NestedBox elsewhere — or its content paints at the pre-alignment Y while
// the item's own scalar Y moved.
func TestFlexMixedTextAndNestedBoxItemFollowsAlignItems(t *testing.T) {
	root, sm, sizes := imgSizeHTML(t, `<html><body style="margin:0">`+
		`<div style="display:flex;align-items:center">`+
		`<img style="height:80px;width:40px">T`+
		`<b style="display:inline-flex">AB</b>`+
		`</div></body></html>`, 40, 80)
	box, _ := LayoutDocument(root, sm, 400, fakeMeasurer{}, sizes)
	outer := findBox(box, "div")
	if len(outer.Lines) != 1 || len(outer.Lines[0].Items) != 3 {
		t.Fatalf("lines/items = %v, want one line of 3 items", outer.Lines)
	}
	nestedItem := outer.Lines[0].Items[2]
	if nestedItem.NestedBox == nil {
		t.Fatal("expected the inline-flex <b> to carry a NestedBox")
	}
	// align-items:center on an 80px line puts a short item's cross-start edge
	// at (80-itsLineHeight)/2 — same formula TestFlexMixedTextAndImageHonorsAlignItems
	// already confirms for the bare-text item. The NestedBox must land at the
	// SAME Y as the item it hangs off, not wherever layoutInline first placed
	// it before alignment ran.
	assertF(t, "NestedBox.Y", nestedItem.NestedBox.Y, nestedItem.Y)
}

// TestFlexElementWrappedTextAndImageAlignItems is a regression guard for the
// ADJACENT, textually similar but distinct shape this same report's own
// real-world repro actually uses (audition-meso-ipparis's deck.md: an <img>
// followed by a markdown-bold run, which compiles to a real `<strong>`
// element, not bare text): flexItems collects both as real flex items, so
// flexRow's own cross-axis code already handled this correctly before this
// round's fix (hasDirectText is false — there is no DIRECT bare text child of
// the flex container). This guards that the fix above did not change that
// already-correct path.
func TestFlexElementWrappedTextAndImageAlignItems(t *testing.T) {
	root, sm, sizes := imgSizeHTML(t, `<html><body style="margin:0">`+
		`<div style="display:flex;align-items:center">`+
		`<img style="height:80px;width:40px">`+
		`<div style="height:20px">T</div>`+
		`</div></body></html>`, 40, 80)
	box, _ := LayoutDocument(root, sm, 400, fakeMeasurer{}, sizes)
	outer := findBox(box, "div")
	if len(outer.Children) != 2 {
		t.Fatalf("children = %d, want 2", len(outer.Children))
	}
	assertF(t, "element-wrapped text.Y", outer.Children[1].Y, 30) // (80-20)/2
	assertF(t, "element-wrapped outer.H", outer.H, 80)
}
