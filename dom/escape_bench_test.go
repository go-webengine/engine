// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import (
	"strings"
	"testing"
)

func BenchmarkInnerHTML(b *testing.B) {
	for _, c := range []struct{ name, text string }{
		{"plain", strings.Repeat("Some words of an ordinary paragraph. ", 20)},
		{"accents", strings.Repeat("Été, où déjà la forêt s'éclaircit. ", 20)},
		{"references", strings.Repeat("a < b && c > d ", 40)},
	} {
		b.Run(c.name, func(b *testing.B) {
			root := NewElement("div")
			for i := 0; i < 100; i++ {
				p := NewElement("p")
				p.Attr["class"] = "note"
				AppendChild(p, NewText(c.text))
				AppendChild(root, p)
			}
			b.SetBytes(int64(len(InnerHTML(root))))
			b.ReportAllocs()
			for b.Loop() {
				InnerHTML(root)
			}
		})
	}
}
