// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

//go:build !webengine_nojs

package engine

import (
	"image"
	"testing"
)

// TestShadowTreeBuiltByScriptIsLaidOut: a shadow root a script attaches takes
// the place of its host's own children (CSS Shadow §4.1, the flat tree), so
// attaching one, even empty, and filling one both call for a new layout. None
// of the scripts below touches the light DOM, whose markup reads the same
// before and after.
//
// Each page ends with a box tall enough to stay visible, because a pass that
// leaves nothing to see is dropped (renderedEmpty); and the element looked for
// is narrower than its host, so that it is the smaller of the two under the
// point.
func TestShadowTreeBuiltByScriptIsLaidOut(t *testing.T) {
	const head = `<!DOCTYPE html><html><head><style>body{margin:0}</style></head><body>`
	const after = `<div id="after" style="width:100px;height:100px"></div>`
	for _, c := range []struct{ name, body, want string }{
		{
			"filled",
			`<div id="host"></div>` + after + `<script>
			var inner = document.createElement("div");
			inner.id = "inner"; inner.setAttribute("style", "width:100px;height:40px");
			document.getElementById("host").attachShadow({mode: "open"}).appendChild(inner);
			</script>`,
			"inner",
		},
		{
			"empty root hides the host's own children",
			`<div id="host"><div id="light" style="width:100px;height:40px"></div></div>` + after +
				`<script>document.getElementById("host").attachShadow({mode: "open"});</script>`,
			"after",
		},
		{
			"declared root changed later",
			`<div id="host"><template shadowrootmode="open"><div></div></template></div>` + after + `<script>
			var more = document.createElement("div");
			more.id = "more"; more.setAttribute("style", "width:100px;height:40px");
			document.getElementById("host").shadowRoot.appendChild(more);
			</script>`,
			"more",
		},
		{
			"slot written as markup shows the host's own children",
			`<div id="host"><div id="light" style="width:100px;height:40px"></div></div>` + after +
				`<script>document.getElementById("host").attachShadow({mode: "open"}).innerHTML = "<slot></slot>";</script>`,
			"light",
		},
		{
			"slot appended by a custom element's constructor",
			`<x-box id="host" style="display:block"><div id="light" style="width:100px;height:40px"></div></x-box>` + after + `<script>
			customElements.define("x-box", class extends HTMLElement {
				constructor() {
					super();
					this.attachShadow({mode: "open"}).append(document.createElement("slot"));
				}
			});
			</script>`,
			"light",
		},
		{
			"markup replaced later",
			`<div id="host"><template shadowrootmode="open"><div></div></template></div>` + after + `<script>
			document.getElementById("host").shadowRoot.innerHTML =
				'<div id="written" style="width:100px;height:40px"></div>';
			</script>`,
			"written",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			live := openFixture(t, New(), head+c.body+`</body></html>`, image.Rect(0, 0, 300, 300))
			n, ok := live.ElementAt(image.Pt(10, 10))
			if !ok {
				t.Fatalf("nothing at (10,10), want #%s", c.want)
			}
			if n.ID() != c.want {
				t.Errorf("#%s at (10,10), want #%s", n.ID(), c.want)
			}
		})
	}
}
