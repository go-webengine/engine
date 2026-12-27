// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package engine

import (
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
	"github.com/go-webengine/engine/layout"
	"github.com/go-webengine/engine/paint"
)

// Text placed directly in a grid belongs to an anonymous box, which the style
// map of a later pass does not know. Restyling the page must still reach it.
func TestReskinReachesLooseText(t *testing.T) {
	for _, display := range []string{"display:grid", "column-count:2"} {
		t.Run(display, func(t *testing.T) {
			root, err := dom.Parse(`<style>div{` + display + `;color:rgb(1,2,3)} .dark div{color:rgb(200,201,202)}</style>
				<body><div>loose text</div></body>`)
			if err != nil {
				t.Fatal(err)
			}
			sm := css.CascadeVW(root, 400, nil)
			box, _ := layout.LayoutDocument(root, sm, 400, paint.NewFonts(), nil)

			dom.Find(root, "body").Attr = map[string]string{"class": "dark"}
			reskin(box, css.CascadeVW(root, 400, nil))

			want := css.Color{R: 200, G: 201, B: 202, A: 255}
			items := 0
			var walk func(b *layout.Box)
			walk = func(b *layout.Box) {
				if b.Node != nil && b.Node.Tag == layout.AnonymousTag && b.Style.Color != want {
					t.Errorf("anonymous box colour = %v, want %v", b.Style.Color, want)
				}
				for _, line := range b.Lines {
					for _, it := range line.Items {
						items++
						if it.Style.Color != want {
							t.Errorf("colour of %q = %v, want %v", it.Text, it.Style.Color, want)
						}
					}
				}
				for _, c := range b.Children {
					walk(c)
				}
			}
			walk(box)
			if items == 0 {
				t.Fatal("no text laid out")
			}
		})
	}
}
