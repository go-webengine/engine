package engine

import (
	"image/color"
	"testing"
)

// Backdrops that must stay visible once a negative z-index box is filed under
// its stacking context (go-webengine/engine#493 review).
func TestNegativeZIndexBackdropStaysVisible(t *testing.T) {
	red := color.RGBA{255, 0, 0, 255}
	const before = `.b::before{content:"";position:absolute;inset:0;background:#f00;z-index:-1}`
	button := func(css string) string {
		return `<style>body{margin:0;min-height:400px}.b{padding:20px 60px;color:#fff;` + css + `}` + before +
			`</style><section style="background:#0f0;padding:40px"><a class="b">Go</a></section>`
	}
	const back = `<div style="position:absolute;top:0;left:0;width:400px;height:400px;background:#f00;z-index:-1"></div>`
	wrapped := func(css string) string {
		return `<style>body{margin:0;min-height:400px}</style><section style="background:#0f0;height:300px"><div style="height:200px;` +
			css + `">` + back + `</div></section>`
	}
	for _, tc := range []struct {
		name, html string
		x, y       int
	}{
		{"inline-block", button("display:inline-block;position:relative;z-index:0"), 50, 50},
		{"inline-flex", button("display:inline-flex;position:relative;z-index:0"), 50, 50},
		{"inline", button("position:relative;z-index:0"), 50, 50},
		{"clipping body", `<style>body{overflow:hidden;height:50px;margin:0}</style>` +
			`<div style="position:fixed;inset:0;background:#f00;z-index:-1"></div>`, 50, 200},
		{"clipping body around a context", `<style>body{overflow:hidden;height:50px;margin:0}</style>` +
			`<main style="isolation:isolate"><div style="position:fixed;inset:0;background:#f00;z-index:-1"></div></main>`, 50, 200},
		{"clipping context", `<style>body{margin:0;min-height:400px}</style>` +
			`<div style="opacity:.999;overflow:hidden;width:50px;height:50px">` + back + `</div>`, 150, 80},
		{"translate zero", wrapped("transform:translate(0,0)"), 50, 50},
		{"translateZ", wrapped("transform:translateZ(0)"), 50, 50},
		{"isolation", wrapped("isolation:isolate"), 50, 50},
		{"will-change", wrapped("will-change:transform"), 50, 50},
		{"flex item", `<style>body{margin:0;min-height:400px}</style><section style="background:#0f0;display:flex">` +
			`<div style="z-index:0;width:200px;height:200px">` + back + `</div></section>`, 50, 50},
		{"rotate", wrapped("transform:rotate(1deg)"), 300, 300},
		{"scale", wrapped("transform:scale(0.9)"), 300, 300},
		{"rotated outer", `<style>body{margin:0;min-height:400px}</style><div style="transform:rotate(1deg);width:100px;height:100px">` +
			`<div style="position:relative;z-index:0">` + back + `</div></div>`, 300, 300},
		{"clip above context", `<style>body{margin:0;min-height:400px}</style><div style="overflow:hidden;width:50px;height:50px">` +
			`<div style="opacity:.999">` + back + `</div></div>`, 150, 80},
		{"opacity around inline-block", `<style>body{margin:0;min-height:400px}.b{display:inline-block;position:relative;` +
			`z-index:0;padding:20px 60px}` + before + `</style><section style="background:#0f0;padding:40px">` +
			`<div style="opacity:.999;height:20px"><a class="b">Go</a></div></section>`, 50, 80},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := New()
			e.DisableJS = true
			if got := paintHTML(t, e, tc.html).RGBAAt(tc.x, tc.y); got != red {
				t.Errorf("pixel = %v, want the red backdrop", got)
			}

		})
	}
}
