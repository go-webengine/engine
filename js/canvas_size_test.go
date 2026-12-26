// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"testing"

	"github.com/go-webengine/engine/dom"
)

// TestCanvasBitmapAndLayoutAgree: a canvas's bitmap is sized here and its box
// from dom.CanvasWidth and dom.CanvasHeight. A page whose attribute the two
// read differently would have its drawing stretched, so they must give the same
// number for every attribute, valid or not.
func TestCanvasBitmapAndLayoutAgree(t *testing.T) {
	values := []string{
		"0", "4", "9", "1234567890", "4px", "4.9", "4 5", " \t\n\f\r4", "\v4", "+4", "-0", "007",
		"50%", "1e3", "0x10", "1_000", "2147483647", "2147483648",
		"99999999999999999999999", "-4", "", " ", "+", "-", "+-4", "- 4", "px4",
		"\u00a04", "\u0664", "4\u0664", "Inf", "NaN",
	}
	check := func(name string, n *dom.Node) {
		if got, want := canvasWidth(n), dom.CanvasWidth(n); got != want {
			t.Errorf("%s: the bitmap is %d wide, the box %d", name, got, want)
		}
		if got, want := canvasHeight(n), dom.CanvasHeight(n); got != want {
			t.Errorf("%s: the bitmap is %d high, the box %d", name, got, want)
		}
	}
	check("no attribute", &dom.Node{})
	for _, w := range values {
		for _, h := range values {
			check("width="+w+" height="+h, &dom.Node{Attr: map[string]string{"width": w, "height": h}})
		}
	}
}
