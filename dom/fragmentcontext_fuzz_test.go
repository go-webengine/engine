// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import (
	"strings"
	"testing"
)

// A page chooses both the element and the source, so neither may make the
// parser panic, nor leave the result attached to the parser's own nodes.
func FuzzParseFragmentIn(f *testing.F) {
	for _, in := range []string{
		"table", "table tbody tr", "table colgroup", "select", "template", "html", "head", "frameset",
		"textarea", "script", "form div", "svg", "svg g", "svg foreignobject", "svg template", "svg select",
		"math annotation-xml", "math mi", "svg td", "#fragment", "é x",
	} {
		f.Add(in, `<tr><td>1</table><svg><path/></svg></form><select><option>a</select></template></html>`)
		f.Add(in, `</p><frameset><frame></frameset><!doctype html><body a=b>&amp;<![CDATA[x]]>`)
	}
	f.Fuzz(func(t *testing.T, in, src string) {
		tags := strings.Fields(in)
		if len(tags) == 0 || len(tags) > 8 {
			return
		}
		nodes, err := ParseFragmentIn(nested(tags...), src)
		if err != nil {
			return
		}
		for _, n := range nodes {
			if n.Parent != nil {
				t.Errorf("%q: %q: a top node has a parent", in, src)
			}
		}
	})
}
