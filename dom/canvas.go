// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import (
	"strconv"
	"strings"
)

// CanvasWidth and CanvasHeight are the numeric values of a <canvas>'s width
// and height content attributes: the attribute if it parses as a non-negative
// integer, else the HTML Standard's own 300x150 default (§4.12.5). Layout
// takes the element's natural size from them. The script side sizes the bitmap
// and answers the IDL getters with its own copy of this reading, in package
// js, where a test holds the two equal.
func CanvasWidth(n *Node) int  { return canvasDim(n, "width", 300) }
func CanvasHeight(n *Node) int { return canvasDim(n, "height", 150) }

// canvasDim applies the HTML Standard's rules for parsing non-negative
// integers (§2.3.4.2): leading ASCII whitespace, an optional sign, digits,
// and anything after them ignored, so "4px" is 4. A value past 2^31-1, the
// largest an IDL unsigned long reflects, counts as invalid.
func canvasDim(n *Node, name string, def int) int {
	v, ok := n.Attribute(name)
	if !ok {
		return def
	}
	v = strings.TrimLeft(v, " \t\n\f\r")
	end := 0
	for end < len(v) && (v[end] >= '0' && v[end] <= '9' || end == 0 && (v[0] == '-' || v[0] == '+')) {
		end++
	}
	i, err := strconv.ParseInt(v[:end], 10, 32)
	if err != nil || i < 0 {
		return def
	}
	return int(i)
}
