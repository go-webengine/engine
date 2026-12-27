// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import (
	"reflect"
	"testing"

	"github.com/go-webengine/engine/dom"
)

// TestAnonymousBlock checks that an anonymous box is styled as a plain <div>
// child would be: what the parent passes down, and nothing of its own box.
func TestAnonymousBlock(t *testing.T) {
	root, err := dom.Parse(`<html><body><section style="color:#123456;font-size:30px;line-height:2;white-space:pre;` +
		`visibility:hidden;orphans:4;background:#f00;opacity:.5;padding:3px;border:1px solid;width:50px;` +
		`position:relative;top:4px;overflow:hidden;transform:translate(1px,2px);box-shadow:0 0 2px #000;` +
		`filter:blur(1px);break-before:page;display:flex"><div></div></section></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	var section, div *dom.Node
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		switch n.Tag {
		case "section":
			section = n
		case "div":
			div = n
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	sm := Cascade(root)
	parent := *sm[section]
	got := sm[section].AnonymousBlock()
	if !reflect.DeepEqual(got, sm[div]) {
		t.Errorf("anonymous block style = %+v\nwant that of a plain div: %+v", *got, *sm[div])
	}
	if got.FontSize != 30 || got.Display != DisplayBlock || got.HasOpacity {
		t.Errorf("font-size %v, display %v, opacity set %v", got.FontSize, got.Display, got.HasOpacity)
	}
	if !reflect.DeepEqual(parent, *sm[section]) {
		t.Error("the parent's style changed")
	}
}

// TestReplacedContent checks that what fills a replaced element's box is
// styled as a plain child would be, plus the properties that say how it is
// drawn.
func TestReplacedContent(t *testing.T) {
	root, err := dom.Parse(`<html><body><section style="color:#123456;font-size:30px;visibility:hidden;` +
		`image-rendering:pixelated;object-fit:cover;appearance:none;background:#f00;opacity:.5;padding:3px;` +
		`border:1px solid;border-radius:4px;position:relative;top:4px;transform:translate(1px,2px);` +
		`filter:blur(1px);display:flex"><div></div></section></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	sm := Cascade(root)
	section := sm[dom.Find(root, "section")]
	before := *section
	want := *sm[dom.Find(root, "div")]
	if section.ObjectFit == want.ObjectFit || !section.AppearanceNone {
		t.Fatalf("object-fit %v, appearance:none %v: not set by the page", section.ObjectFit, section.AppearanceNone)
	}
	want.Display, want.ObjectFit, want.AppearanceNone = DisplayInline, section.ObjectFit, true
	if got := section.ReplacedContent(); !reflect.DeepEqual(*got, want) {
		t.Errorf("replaced content style = %+v\nwant %+v", *got, want)
	}
	if !reflect.DeepEqual(before, *section) {
		t.Error("the element's style changed")
	}
}
