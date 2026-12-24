// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"testing"

	"github.com/dop251/goja"
	"github.com/go-webengine/engine/dom"
)

// This file closes the mutation-sweep gaps canvas.go's existing tests left
// open: several of canvas.go's "||" guards were only ever exercised with
// BOTH operands true at once (e.g. a dirty rect with width=height=0), which
// lets a mutant that kills just one operand hide behind the other. Each test
// below isolates a single operand instead.
//
// canvas.go:65 (canvasDim's `!ok` guard) returns the same DEFAULT VALUE with
// or without the guard: dom.Node.Attribute (dom/dom.go:164) returns
// ("", false) on a miss, and with the `!ok` branch skipped, execution falls
// through to strconv.Atoi(strings.TrimSpace("")) a few lines later, which
// always errors — so canvas.go:69's own `err != nil` guard returns the same
// default either way. But the guard has an observable COST: skipping it
// still runs strconv.Atoi, which allocates a *strconv.NumError the guarded
// path never reaches (confirmed empirically via testing.AllocsPerRun: 0
// allocs guarded, 1 allocated via the bare strconv.Atoi(TrimSpace(""))
// call). testing.AllocsPerRun below asserts that cost directly, per
// mutsweep's own stated requirement for a guard whose only effect is an
// allocation count.

func TestCanvasWidthWithNoAttributeAllocatesNothing(t *testing.T) {
	n := &dom.Node{}
	allocs := testing.AllocsPerRun(1000, func() {
		_ = canvasWidth(n)
	})
	if allocs != 0 {
		t.Fatalf("canvasWidth with no attribute allocated %v per call, want 0 (the no-attribute guard must short-circuit before strconv.Atoi)", allocs)
	}
}

// --- canvasDim: err != nil || i < 0 (canvas.go:69) ---

func TestCanvasWidthWithNonNumericAttributeFallsBackToDefault(t *testing.T) {
	_, logs, res := runJS(t, `<html><body><canvas id="c" width="abc"></canvas><script>
		console.log('w=' + document.getElementById('c').width);
	</script></body></html>`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "w=300")
}

func TestCanvasWidthWithNegativeAttributeFallsBackToDefault(t *testing.T) {
	_, logs, res := runJS(t, `<html><body><canvas id="c" width="-5"></canvas><script>
		console.log('w=' + document.getElementById('c').width);
	</script></body></html>`)
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "w=300")
}

// --- newCanvas2D's ensure(): w <= 0 || h <= 0 (canvas.go:109) ---

func TestCanvasFillRectOnZeroWidthCanvasIsNoOp(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 0; c.height = 5;
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'red';
		ctx.fillRect(0, 0, 5, 5);
		console.log('ok');
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	if n.CanvasPixels != nil {
		t.Fatalf("CanvasPixels should stay nil for a zero-width canvas, got len %d", len(n.CanvasPixels))
	}
}

func TestCanvasFillRectOnZeroHeightCanvasIsNoOp(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 5; c.height = 0;
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'red';
		ctx.fillRect(0, 0, 5, 5);
		console.log('ok');
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	if n.CanvasPixels != nil {
		t.Fatalf("CanvasPixels should stay nil for a zero-height canvas, got len %d", len(n.CanvasPixels))
	}
}

// The two tests above both go through the width/height IDL property setter
// (c.width = 0), which setCanvasDim (canvas.go:79-86) always nils
// n.CanvasPixels for BEFORE ensure() ever runs — so "guard present: return
// nil, buffer untouched" and "guard deleted: len(nil)=0 == w*h*4=0, make()
// skipped" both leave CanvasPixels nil either way. That coincidence hides
// the guard from both tests. setAttribute("width", ...) is a different,
// genuine HTML API (js/dom.go:320-321 -> setAttr, js/dom.go:962) that only
// writes the content attribute and fires MutationObserver bookkeeping
// (js/mutationobserver.go:204) — it is NOT wired to setCanvasDim, so it
// leaves an EXISTING, already-allocated CanvasPixels buffer untouched and
// stale. That stale buffer is what distinguishes the guard from its mutant.

func TestCanvasFillRectAfterSetAttributeZeroWidthLeavesStaleBufferAlone(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 4; c.height = 4;
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'red';
		ctx.fillRect(0, 0, 4, 4);
		c.setAttribute('width', '0');
		ctx.fillRect(0, 0, 4, 4);
		console.log('ok');
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	if len(n.CanvasPixels) != 4*4*4 {
		t.Fatalf("CanvasPixels len = %d, want 64 (stale pre-resize buffer left untouched by a no-op ensure())", len(n.CanvasPixels))
	}
}

// ensure()'s own allocation, isolated from the CanvasPixels-buffer tests
// above: painter.NewPixelPainter (go-widgets/painter@v0.16.0, pixel.go:69)
// always heap-allocates a *PixelPainter struct, unconditionally, whenever
// it's reached — even when len(n.CanvasPixels) already equals w*h*4 and the
// make() just above it is skipped. So a canvas already sized to w=0 (no
// resize, no stale buffer involved at all) makes the guard's own cost the
// ONLY thing a guard-vs-no-guard comparison can differ on: guard present,
// ensure() returns nil before ever calling NewPixelPainter (0 allocs);
// guard removed, it falls through to the unconditional
// `return painter.NewPixelPainter(...)` (1 struct alloc). Calling fillRect
// directly as a goja.Callable (bypassing full HTML/JS-page parsing) keeps
// the measurement to just this one call's own cost.

func TestNewCanvas2DFillRectOnZeroWidthCanvasAllocatesNothing(t *testing.T) {
	b := &binder{vm: goja.New()}
	n := &dom.Node{Type: dom.Element, Tag: "canvas", Attr: map[string]string{"width": "0", "height": "5"}}
	ctx := b.newCanvas2D(n)
	fillRect, ok := goja.AssertFunction(ctx.Get("fillRect"))
	if !ok {
		t.Fatal("fillRect is not callable")
	}
	undef := goja.Undefined()
	args := []goja.Value{b.vm.ToValue(0), b.vm.ToValue(0), b.vm.ToValue(5), b.vm.ToValue(5)}
	allocs := testing.AllocsPerRun(1000, func() {
		if _, err := fillRect(undef, args...); err != nil {
			t.Fatalf("fillRect: %v", err)
		}
	})
	if allocs != 0 {
		t.Fatalf("fillRect on a zero-width canvas allocated %v per call, want 0 (ensure()'s w<=0||h<=0 guard at canvas.go:109 must return nil before painter.NewPixelPainter allocates)", allocs)
	}
}

// --- putCanvasImageData: x1 <= x0 || y1 <= y0 on the SOURCE dirty rect
// (canvas.go:246) ---

func TestCanvasPutImageDataZeroDirtyWidthIsNoOp(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		for (var i = 0; i < img.data.length; i += 4) {
			img.data[i] = 99; img.data[i+3] = 255;
		}
		ctx.putImageData(img, 0, 0, 0, 0, 0, 2);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i, p := range n.CanvasPixels {
		if p != 0 {
			t.Fatalf("CanvasPixels[%d] = %d, want untouched 0 (zero dirty width)", i, p)
		}
	}
}

func TestCanvasPutImageDataZeroDirtyHeightIsNoOp(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		for (var i = 0; i < img.data.length; i += 4) {
			img.data[i] = 99; img.data[i+3] = 255;
		}
		ctx.putImageData(img, 0, 0, 0, 0, 2, 0);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i, p := range n.CanvasPixels {
		if p != 0 {
			t.Fatalf("CanvasPixels[%d] = %d, want untouched 0 (zero dirty height)", i, p)
		}
	}
}

// A NEGATIVE dirty width/height (not just zero) is a distinct case: x1 < x0
// strictly, rather than x1 == x0. Removing the guard here still can't panic
// (cx0/cx1 are a monotonic clampInt transform of x0/x1, so canvas.go:259's
// own intact "<=" guard still catches the reordering downstream) — but it
// DOES skip straight to the allocation at canvas.go:253-256, which would
// freshly allocate and zero n.CanvasPixels on a canvas that was never drawn
// to before. The existing zero-width/zero-height tests above can't see this:
// a zeroed allocation looks identical to "stayed nil" when you only check
// that every byte is 0. Assert the pointer itself stays nil instead.

func TestCanvasPutImageDataNegativeDirtySizeDoesNotAllocate(t *testing.T) {
	for _, tc := range []struct{ name, dirtySize string }{
		{"width", "-1, 2"},
		{"height", "2, -1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _, res := runJS(t, canvasPage(`
				var c = document.getElementById('c');
				c.width = 2; c.height = 2;
				var ctx = c.getContext('2d');
				var img = ctx.createImageData(2, 2);
				for (var i = 0; i < img.data.length; i += 4) {
					img.data[i] = 99; img.data[i+3] = 255;
				}
				ctx.putImageData(img, 0, 0, 0, 0, `+tc.dirtySize+`);
			`))
			if res.ScriptsFailed != 0 {
				t.Fatalf("script failed: %+v", res)
			}
			n := byID(root, "c")
			if n.CanvasPixels != nil {
				t.Fatalf("CanvasPixels should stay nil for a negative dirty %s, got len %d", tc.name, len(n.CanvasPixels))
			}
		})
	}
}

// --- putCanvasImageData: w <= 0 || h <= 0 on the DESTINATION canvas
// (canvas.go:250) ---

func TestCanvasPutImageDataOnZeroWidthCanvasIsNoOp(t *testing.T) {
	_, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 0; c.height = 2;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		ctx.putImageData(img, 0, 0);
		console.log('ok');
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
}

func TestCanvasPutImageDataOnZeroHeightCanvasIsNoOp(t *testing.T) {
	_, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 0;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		ctx.putImageData(img, 0, 0);
		console.log('ok');
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
}

// --- putCanvasImageData: cx1 <= cx0 || cy1 <= cy0 on the DESTINATION offset
// (canvas.go:259) ---

func TestCanvasPutImageDataOffCanvasOnXAxisIsNoOp(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		for (var i = 0; i < img.data.length; i += 4) {
			img.data[i] = 7; img.data[i+3] = 255;
		}
		ctx.putImageData(img, 100, 0);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i, p := range n.CanvasPixels {
		if p != 0 {
			t.Fatalf("CanvasPixels[%d] = %d, want untouched 0 (offset wholly off-canvas on x)", i, p)
		}
	}
}

func TestCanvasPutImageDataOffCanvasOnYAxisIsNoOp(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		for (var i = 0; i < img.data.length; i += 4) {
			img.data[i] = 7; img.data[i+3] = 255;
		}
		ctx.putImageData(img, 0, 100);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i, p := range n.CanvasPixels {
		if p != 0 {
			t.Fatalf("CanvasPixels[%d] = %d, want untouched 0 (offset wholly off-canvas on y)", i, p)
		}
	}
}

// --- clearCanvasRect: x1 <= x0 || y1 <= y0 (canvas.go:290) ---

func TestCanvasClearRectWithZeroWidthIsNoOp(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'blue';
		ctx.fillRect(0, 0, 2, 2);
		ctx.clearRect(0, 0, 0, 2);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i := 3; i < len(n.CanvasPixels); i += 4 {
		if n.CanvasPixels[i] != 255 {
			t.Fatalf("alpha at pixel %d = %d, want 255 (zero-width clearRect must be a no-op)", i/4, n.CanvasPixels[i])
		}
	}
}

func TestCanvasClearRectWithZeroHeightIsNoOp(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'blue';
		ctx.fillRect(0, 0, 2, 2);
		ctx.clearRect(0, 0, 2, 0);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i := 3; i < len(n.CanvasPixels); i += 4 {
		if n.CanvasPixels[i] != 255 {
			t.Fatalf("alpha at pixel %d = %d, want 255 (zero-height clearRect must be a no-op)", i/4, n.CanvasPixels[i])
		}
	}
}

// A NEGATIVE width (not just zero) is a distinct, genuinely dangerous case:
// x1 ends up STRICTLY less than x0 (e.g. clearRect(10,0,-5,2) on a 100-wide
// canvas clamps x0 to 10 but x1 to 5), unlike the zero-width case above where
// x1 == x0. Without the guard, clear() is handed a slice with its high bound
// BELOW its low bound (row*stride+20 : row*stride+40 reversed to ...+40 :
// ...+20), which panics ("slice bounds out of range") rather than merely
// being a no-op. The zero-width/zero-height tests above can't catch this:
// for them x1 == x0 produces a valid, empty (zero-length) slice either way.

func TestCanvasClearRectWithNegativeWidthDoesNotPanic(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 100; c.height = 2;
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'blue';
		ctx.fillRect(0, 0, 100, 2);
		ctx.clearRect(10, 0, -5, 2);
		console.log('ok');
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed (should be a clean no-op, not a panic): %+v", res)
	}
	n := byID(root, "c")
	for i := 3; i < len(n.CanvasPixels); i += 4 {
		if n.CanvasPixels[i] != 255 {
			t.Fatalf("alpha at pixel %d = %d, want 255 (negative-width clearRect must be a no-op)", i/4, n.CanvasPixels[i])
		}
	}
}

// --- clampInt: i < lo (canvas.go:301) ---

func TestClampIntBelowLoClampsToLo(t *testing.T) {
	if got := clampInt(-5, 0, 10); got != 0 {
		t.Fatalf("clampInt(-5, 0, 10) = %d, want 0", got)
	}
}

// --- arcToBezier: r <= 0 (canvas.go:318) ---

func TestCanvasArcWithNonPositiveRadiusDrawsNothing(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 10; c.height = 10;
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'red';
		ctx.beginPath();
		ctx.arc(5, 5, 0, 0, Math.PI / 2);
		ctx.fill();
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i, p := range n.CanvasPixels {
		if p != 0 {
			t.Fatalf("CanvasPixels[%d] = %d, want untouched 0 (non-positive radius must draw nothing)", i, p)
		}
	}
}

// r=0 above is provably equivalent to the guard being removed: every term
// multiplies r in, so at r=0 MoveTo/CubicTo all collapse to the same single
// point (cx,cy) regardless of the guard, and a degenerate single-point path
// fills zero area either way. A NEGATIVE radius is not: r*cos/r*sin stay
// finite but non-zero, producing a real (mirrored) arc with actual area that
// DOES get filled once the guard is skipped — a genuinely different,
// observable result the r=0 test cannot expose.

func TestCanvasArcWithNegativeRadiusDrawsNothing(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 20; c.height = 20;
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'red';
		ctx.beginPath();
		ctx.arc(10, 10, -5, 0, Math.PI / 2);
		ctx.fill();
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i, p := range n.CanvasPixels {
		if p != 0 {
			t.Fatalf("CanvasPixels[%d] = %d, want untouched 0 (negative radius must draw nothing)", i, p)
		}
	}
}
