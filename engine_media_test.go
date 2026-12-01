// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package engine

import "testing"

// TestMediaOrientationReachesCascade pins the plumbing from a render's
// viewport to css.Media.
//
// css.Media used to carry a width only: `@media (orientation: …)` and the
// height features had nothing to compare against, which was survivable while
// an unanswerable feature was "optimistically true" (every branch of an
// orientation pair applied — wrong, but not invisible). Since css/media.go
// makes an unanswerable feature FALSE, as Media Queries 4 §3 requires, the
// same missing height would have made every orientation- and height-gated
// rule silently drop instead. So the render's vpH has to reach the cascade,
// and this test is what keeps it there: at 1180x840 the landscape branch must
// apply and the portrait one must not, and vice versa at 840x1180.
func TestMediaOrientationReachesCascade(t *testing.T) {
	page := `<!DOCTYPE html><html><head><style>html,body{margin:0}` +
		`#o{width:40px;height:20px}` +
		`@media (orientation: landscape){#o{background:#0000ff}}` +
		`@media (orientation: portrait){#o{background:#ff0000}}` +
		`@media (min-height:1000px){#o{height:40px}}` +
		`</style></head><body><div id="o"></div></body></html>`

	land, _ := renderScaled(t, 1, false, page, 1180, 840)
	assertPixel(t, land, 5, 5, 0x00, 0x00, 0xff, "1180x840 is landscape")
	assertPixel(t, land, 5, 25, 0xff, 0xff, 0xff, "1180x840 is below min-height:1000px")

	port, _ := renderScaled(t, 1, false, page, 840, 1180)
	assertPixel(t, port, 5, 5, 0xff, 0x00, 0x00, "840x1180 is portrait")
	assertPixel(t, port, 5, 25, 0xff, 0x00, 0x00, "840x1180 satisfies min-height:1000px")
}
