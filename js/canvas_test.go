// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"testing"

	"github.com/go-webengine/engine/dom"
)

func canvasPage(script string) string {
	return `<html><body><canvas id="c"></canvas><script>` + script + `</script></body></html>`
}

func TestCanvasGetContextReturnsSameObjectEachCall(t *testing.T) {
	_, logs, _ := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		var a = c.getContext('2d');
		var b = c.getContext('2d');
		console.log('same=' + (a === b));
	`))
	mustHave(t, logs, "same=true")
}

// TestCanvasGetContextUnsupportedTypeReturnsNull is the real, confirmed
// trigger (stripe.com's own WebGL feature-detection, FIDELITY.md round 39):
// an unsupported context type must come back null, never throw, so a page's
// own feature-detection falls through gracefully instead of crashing the
// whole script.
func TestCanvasGetContextUnsupportedTypeReturnsNull(t *testing.T) {
	_, logs, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		console.log('webgl=' + (c.getContext('webgl') === null));
		console.log('bogus=' + (c.getContext('nonsense') === null));
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "webgl=true", "bogus=true")
}

func TestCanvasWidthHeightDefaultsAndReflection(t *testing.T) {
	root, logs, _ := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		console.log('default=' + c.width + 'x' + c.height);
		c.width = 64;
		c.height = 32;
		console.log('set=' + c.width + 'x' + c.height);
	`))
	mustHave(t, logs, "default=300x150", "set=64x32")
	n := byID(root, "c")
	if v, _ := n.Attribute("width"); v != "64" {
		t.Errorf(`width attribute = %q, want "64"`, v)
	}
	if v, _ := n.Attribute("height"); v != "32" {
		t.Errorf(`height attribute = %q, want "32"`, v)
	}
}

// TestCanvasFillRectWritesOpaquePixels checks the drawing pipeline end to
// end at the pixel level: fillStyle, fillRect, and the resulting
// dom.Node.CanvasPixels buffer this engine's paint package reads at
// composite time (canvas.go's refreshCanvasImages).
func TestCanvasFillRectWritesOpaquePixels(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 4; c.height = 4;
		var ctx = c.getContext('2d');
		ctx.fillStyle = '#ff0000';
		ctx.fillRect(0, 0, 4, 4);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	if n.CanvasW != 4 || n.CanvasH != 4 {
		t.Fatalf("CanvasW/H = %dx%d, want 4x4", n.CanvasW, n.CanvasH)
	}
	if len(n.CanvasPixels) != 4*4*4 {
		t.Fatalf("CanvasPixels len = %d, want %d", len(n.CanvasPixels), 4*4*4)
	}
	// Every pixel should be opaque red: R=255 G=0 B=0 A=255.
	for i := 0; i < len(n.CanvasPixels); i += 4 {
		r, g, b, a := n.CanvasPixels[i], n.CanvasPixels[i+1], n.CanvasPixels[i+2], n.CanvasPixels[i+3]
		if r != 255 || g != 0 || b != 0 || a != 255 {
			t.Fatalf("pixel %d = (%d,%d,%d,%d), want (255,0,0,255)", i/4, r, g, b, a)
		}
	}
}

// TestCanvasClearRectZeroesPixels is TestCanvasFillRectWritesOpaquePixels's
// own control: clearRect must zero every channel including alpha, which a
// composite-over fill with a transparent colour would NOT do (see
// clearCanvasRect's own doc comment for why this can't just call FillRect).
func TestCanvasClearRectZeroesPixels(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'blue';
		ctx.fillRect(0, 0, 2, 2);
		ctx.clearRect(0, 0, 2, 2);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i, p := range n.CanvasPixels {
		if p != 0 {
			t.Fatalf("byte %d = %d, want 0 (clearRect should zero everything)", i, p)
		}
	}
}

// TestCanvasArcFillDrawsACircle exercises the real confirmed call shape
// (stripe.com's own Three.js canvas-texture generator): beginPath/arc/fill.
// A circle inscribed in an 8x8 canvas should paint its centre but leave the
// corners untouched.
func TestCanvasArcFillDrawsACircle(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 8; c.height = 8;
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'red';
		ctx.beginPath();
		ctx.arc(4, 4, 3.5, 0, 2 * Math.PI);
		ctx.fill();
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	at := func(x, y int) byte { return n.CanvasPixels[(y*n.CanvasW+x)*4+3] } // alpha
	if at(4, 4) == 0 {
		t.Error("centre pixel should be painted (alpha > 0)")
	}
	if at(0, 0) != 0 {
		t.Error("corner pixel should be untouched (alpha == 0)")
	}
}

// TestCanvasFillStyleRoundTrips checks the getter returns exactly what the
// setter was given, and that an unparseable value leaves the previous style
// in place rather than silently going black or throwing.
func TestCanvasFillStyleRoundTrips(t *testing.T) {
	_, logs, res := runJS(t, canvasPage(`
		var ctx = document.getElementById('c').getContext('2d');
		console.log('initial=' + ctx.fillStyle);
		ctx.fillStyle = '#ff0000';
		console.log('after=' + ctx.fillStyle);
		ctx.fillStyle = 'not-a-colour';
		console.log('unchanged=' + ctx.fillStyle);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "initial=#000000", "after=#ff0000", "unchanged=#ff0000")
}

// TestCanvasCreateImageDataShapeAndZeroInit checks the ImageData constructor
// form go-widgets/webcanvas's own blit path calls: width/height reflect what
// was asked for, and the backing buffer starts fully zeroed (transparent
// black), per the Canvas 2D §4.12.5.4 ImageData algorithm.
func TestCanvasCreateImageDataShapeAndZeroInit(t *testing.T) {
	_, logs, res := runJS(t, canvasPage(`
		var ctx = document.getElementById('c').getContext('2d');
		var img = ctx.createImageData(3, 2);
		console.log('shape=' + img.width + 'x' + img.height);
		console.log('len=' + img.data.length);
		var allZero = true;
		for (var i = 0; i < img.data.length; i++) {
			if (img.data[i] !== 0) allZero = false;
		}
		console.log('allZero=' + allZero);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "shape=3x2", "len=24", "allZero=true")
}

// TestCanvasPutImageDataFullFrame checks the whole-frame call shape
// (go-widgets/webcanvas's canvasTarget.Put with no dirty-rect arguments):
// every byte of the ImageData lands at the matching canvas pixel.
func TestCanvasPutImageDataFullFrame(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		for (var i = 0; i < img.data.length; i += 4) {
			img.data[i] = 10; img.data[i+1] = 20; img.data[i+2] = 30; img.data[i+3] = 255;
		}
		ctx.putImageData(img, 0, 0);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	if len(n.CanvasPixels) != 2*2*4 {
		t.Fatalf("CanvasPixels len = %d, want %d", len(n.CanvasPixels), 2*2*4)
	}
	for i := 0; i < len(n.CanvasPixels); i += 4 {
		r, g, b, a := n.CanvasPixels[i], n.CanvasPixels[i+1], n.CanvasPixels[i+2], n.CanvasPixels[i+3]
		if r != 10 || g != 20 || b != 30 || a != 255 {
			t.Fatalf("pixel %d = (%d,%d,%d,%d), want (10,20,30,255)", i/4, r, g, b, a)
		}
	}
}

// TestCanvasPutImageDataDirtyRect checks the 7-argument form (dirtyX, dirtyY,
// dirtyWidth, dirtyHeight): only the dirty sub-rect of the source, offset
// into the canvas at (dx,dy), is copied — pixels outside it stay untouched.
func TestCanvasPutImageDataDirtyRect(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 4; c.height = 4;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(4, 4);
		for (var i = 0; i < img.data.length; i += 4) {
			img.data[i] = 99; img.data[i+3] = 255;
		}
		// Only copy the single pixel at source (1,1) to canvas (1,1).
		ctx.putImageData(img, 0, 0, 1, 1, 1, 1);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	at := func(x, y int) (byte, byte) {
		i := (y*n.CanvasW + x) * 4
		return n.CanvasPixels[i], n.CanvasPixels[i+3]
	}
	if r, a := at(1, 1); r != 99 || a != 255 {
		t.Fatalf("pixel (1,1) = (r=%d,a=%d), want (99,255)", r, a)
	}
	if r, a := at(0, 0); r != 0 || a != 0 {
		t.Fatalf("pixel (0,0) = (r=%d,a=%d), want (0,0) untouched", r, a)
	}
}

// TestCanvasPutImageDataClampsAtCanvasEdge checks an offset that would push
// part of the source past the canvas's own bounds: the in-bounds portion is
// still written, and nothing panics or writes out of range.
func TestCanvasPutImageDataClampsAtCanvasEdge(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		for (var i = 0; i < img.data.length; i += 4) {
			img.data[i] = 7; img.data[i+3] = 255;
		}
		ctx.putImageData(img, 1, 1);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	at := func(x, y int) (byte, byte) {
		i := (y*n.CanvasW + x) * 4
		return n.CanvasPixels[i], n.CanvasPixels[i+3]
	}
	if r, a := at(1, 1); r != 7 || a != 255 {
		t.Fatalf("pixel (1,1) = (r=%d,a=%d), want (7,255)", r, a)
	}
	if r, a := at(0, 0); r != 0 || a != 0 {
		t.Fatalf("pixel (0,0) = (r=%d,a=%d), want (0,0) untouched", r, a)
	}
}

// TestCanvasPutImageDataUndefinedArgumentDoesNotPanic is putImageData's own
// defensive type-assertion path: a caller passing something other than a
// real ImageData object must be a silent no-op, never a panic that would
// take down the whole script.
func TestCanvasPutImageDataUndefinedArgumentDoesNotPanic(t *testing.T) {
	_, _, res := runJS(t, canvasPage(`
		var ctx = document.getElementById('c').getContext('2d');
		ctx.putImageData(undefined, 0, 0);
		ctx.putImageData(null, 0, 0);
		ctx.putImageData(42, 0, 0);
		console.log('ok');
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
}

// TestCanvasCreateImageDataNonPositiveSizeThrows checks the constructor's
// own guard: the HTML Standard requires a thrown exception for a
// non-positive width/height, not a crash or a silently empty buffer.
func TestCanvasCreateImageDataNonPositiveSizeThrows(t *testing.T) {
	_, logs, res := runJS(t, canvasPage(`
		var ctx = document.getElementById('c').getContext('2d');
		try {
			ctx.createImageData(0, 5);
			console.log('threw=false');
		} catch (e) {
			console.log('threw=true');
		}
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v logs=%v", res, logs)
	}
	mustHave(t, logs, "threw=true")
}

// TestCanvasCreateImageDataConstructorThrowsYieldsUndefinedData proves
// newUint8ClampedArray's own err != nil guard (crypto.go:334): if the guest
// has shadowed the global Uint8ClampedArray constructor with something that
// throws, wrapping the pixel bytes must fail soft (ImageData.data comes back
// undefined) rather than panicking the whole engine.
func TestCanvasCreateImageDataConstructorThrowsYieldsUndefinedData(t *testing.T) {
	_, logs, res := runJS(t, canvasPage(`
		Uint8ClampedArray = function() { throw new Error('nope'); };
		var c = document.getElementById('c');
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		console.log('data=' + (img.data === undefined));
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	mustHave(t, logs, "data=true")
}

// TestCanvasPutImageDataDegenerateSourceIsNoOp proves putImageData's own
// !ok || srcW <= 0 || srcH <= 0 guard (canvas.go:205): a plain object shaped
// like an ImageData but with a non-positive width/height, or with a "data"
// property that isn't a real TypedArray view, must be a silent no-op —
// createImageData itself refuses non-positive sizes, but putImageData is
// also called directly on hand-built objects (e.g. by other libraries), so
// this guard is its own, separately reachable line.
func TestCanvasPutImageDataDegenerateSourceIsNoOp(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		ctx.putImageData({ width: 0, height: 2, data: new Uint8ClampedArray(16) }, 0, 0);
		ctx.putImageData({ width: 2, height: 2, data: 5 }, 0, 0);
		console.log('ok');
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i, p := range n.CanvasPixels {
		if p != 0 {
			t.Fatalf("CanvasPixels[%d] = %d, want untouched 0", i, p)
		}
	}
}

// TestCanvasPutImageDataEmptyDirtyRectIsNoOp proves putCanvasImageData's own
// x1 <= x0 || y1 <= y0 guard (canvas.go:246): an explicit zero-size dirty
// rect (the 7-argument form with dirtyWidth=dirtyHeight=0) copies nothing,
// as opposed to TestCanvasPutImageDataDirtyRect's own non-empty 1x1 rect.
func TestCanvasPutImageDataEmptyDirtyRectIsNoOp(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		for (var i = 0; i < img.data.length; i += 4) {
			img.data[i] = 99; img.data[i+3] = 255;
		}
		ctx.putImageData(img, 0, 0, 0, 0, 0, 0);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i, p := range n.CanvasPixels {
		if p != 0 {
			t.Fatalf("CanvasPixels[%d] = %d, want untouched 0 (empty dirty rect)", i, p)
		}
	}
}

// TestCanvasPutImageDataOnZeroSizedCanvasIsNoOp proves putCanvasImageData's
// own w <= 0 || h <= 0 guard (canvas.go:250): a canvas explicitly sized to
// zero (legal per the HTML Standard, unlike the default 300x150) makes
// putImageData a no-op rather than allocating/writing into an empty buffer.
func TestCanvasPutImageDataOnZeroSizedCanvasIsNoOp(t *testing.T) {
	_, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 0; c.height = 0;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		ctx.putImageData(img, 0, 0);
		console.log('ok');
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
}

// TestCanvasPutImageDataWhollyOffCanvasIsNoOp proves putCanvasImageData's
// own cx1 <= cx0 || cy1 <= cy0 guard (canvas.go:259): an offset that pushes
// the ENTIRE source past the canvas's own bounds (as opposed to
// TestCanvasPutImageDataClampsAtCanvasEdge's partial overlap) leaves every
// pixel untouched rather than writing a degenerate/empty slice.
func TestCanvasPutImageDataWhollyOffCanvasIsNoOp(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 2; c.height = 2;
		var ctx = c.getContext('2d');
		var img = ctx.createImageData(2, 2);
		for (var i = 0; i < img.data.length; i += 4) {
			img.data[i] = 7; img.data[i+3] = 255;
		}
		ctx.putImageData(img, 100, 100);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	for i, p := range n.CanvasPixels {
		if p != 0 {
			t.Fatalf("CanvasPixels[%d] = %d, want untouched 0", i, p)
		}
	}
}

// TestCanvasResizeClearsPixels is the HTML Standard's own §4.12.5 behaviour:
// setting width/height discards whatever was drawn.
func TestCanvasResizeClearsPixels(t *testing.T) {
	root, _, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		c.width = 4; c.height = 4;
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'red';
		ctx.fillRect(0, 0, 4, 4);
		c.width = 4; // same value, still a resize per spec
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	n := byID(root, "c")
	if n.CanvasPixels != nil {
		t.Fatal("CanvasPixels should be nil after a width/height set, even to the same value")
	}
}

// TestCanvasResizeResetsContext: every way to resize returns the same context
// object to its default state, an empty path and an opaque black fillStyle.
func TestCanvasResizeResetsContext(t *testing.T) {
	for _, c := range []struct{ name, script string }{
		{"width setter", `c.width = 4;`},
		{"height setter", `c.height = 4;`},
		{"setAttribute", `c.setAttribute('width', '4');`},
		{"removeAttribute", `c.removeAttribute('height');`},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, logs, res := runJS(t, canvasPage(`
				var c = document.getElementById('c');
				c.width = 4; c.height = 4;
				var ctx = c.getContext('2d');
				ctx.fillStyle = 'red';
				ctx.rect(0, 0, 4, 4);
				`+c.script+`
				console.log('style=' + ctx.fillStyle + ' same=' + (ctx === c.getContext('2d')));
				ctx.fill();
				ctx.fillRect(1, 0, 1, 1);
			`))
			if res.ScriptsFailed != 0 {
				t.Fatalf("script failed: %+v", res)
			}
			mustHave(t, logs, "style=#000000 same=true")
			px := byID(root, "c").CanvasPixels
			if len(px) < 8 {
				t.Fatalf("bitmap is %d bytes, want at least two pixels", len(px))
			}
			if got := [4]byte(px[0:4]); got != [4]byte{} {
				t.Errorf("pixel (0,0) = %v, want transparent: the path outlived the resize", got)
			}
			if got := [4]byte(px[4:8]); got != [4]byte{0, 0, 0, 255} {
				t.Errorf("pixel (1,0) = %v, want opaque black", got)
			}
		})
	}
}

// TestCanvasOtherAttributeKeepsContext: only width and height reset it.
func TestCanvasOtherAttributeKeepsContext(t *testing.T) {
	root, logs, res := runJS(t, canvasPage(`
		var c = document.getElementById('c');
		var ctx = c.getContext('2d');
		ctx.fillStyle = 'red';
		ctx.fillRect(0, 0, 1, 1);
		c.setAttribute('class', 'x');
		console.log('style=' + ctx.fillStyle);
	`))
	if res.ScriptsFailed != 0 {
		t.Fatalf("script failed: %+v", res)
	}
	mustHave(t, logs, "style=red")
	if byID(root, "c").CanvasPixels == nil {
		t.Error("setting class dropped the bitmap")
	}
}

// TestCanvasDimParsing follows the HTML Standard's rules for parsing
// non-negative integers (§2.3.4.2); 300 is the default an error falls back to.
func TestCanvasDimParsing(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int
	}{
		{"4", 4},
		{"9", 9},
		{"1234567890", 1234567890},
		{"4px", 4},
		{"4.9", 4},
		{"4 5", 4},
		{" \t\n\f\r4", 4},
		{"+4", 4},
		{"-0", 0},
		{"007", 7},
		{"2147483647", 2147483647},
		{"2147483648", 300},
		{"99999999999999999999999", 300},
		{"-4", 300},
		{"", 300},
		{"+", 300},
		{"+-4", 300},
		{"- 4", 300},
		{"px4", 300},
		{"\u00a04", 300}, // a no-break space is not ASCII whitespace
		{"\u0664", 300},  // nor is an Arabic-Indic four an ASCII digit
	} {
		n := &dom.Node{Attr: map[string]string{"width": c.in}}
		if got := canvasWidth(n); got != c.want {
			t.Errorf("width=%q reads as %d, want %d", c.in, got, c.want)
		}
	}
}

// TestCanvasDimSetterConverts: the IDL setters take an unsigned long, and set
// the default for one that is past 2^31-1.
func TestCanvasDimSetterConverts(t *testing.T) {
	for _, c := range []struct{ expr, want string }{
		{"4.9", "4"},
		{"'7'", "7"},
		{"'4px'", "0"}, // not a Number, unlike the attribute's own parsing
		{"NaN", "0"},
		{"Infinity", "0"},
		{"-Infinity", "0"},
		{"-0.5", "0"},
		{"2147483647", "2147483647"},
		{"2147483648", "150"},
		{"-1", "150"},
		{"4294967296 + 5", "5"},
		{"-4294967296 + 5", "5"},
		{"Math.pow(2, 70)", "0"},
	} {
		_, logs, res := runJS(t, canvasPage(`
			var c = document.getElementById('c');
			c.height = `+c.expr+`;
			console.log('h=' + c.height + ' attr=' + c.getAttribute('height') + '.');
		`))
		if res.ScriptsFailed != 0 {
			t.Fatalf("height = %s: script failed: %+v", c.expr, res)
		}
		mustHave(t, logs, "h="+c.want+" attr="+c.want+".")
	}
}

// TestCanvasAttributeResizeClearsPixels: the width and height attributes
// resize the bitmap like the IDL setters do. The first case keeps the pixel
// count, so a buffer kept by mistake has the right length and the wrong shape.
func TestCanvasAttributeResizeClearsPixels(t *testing.T) {
	for _, c := range []struct {
		name, script string
		w, h         int
	}{
		{"setAttribute swaps the sides", `c.setAttribute('width', '2'); c.setAttribute('height', '8');`, 2, 8},
		{"setAttribute to the same value", `c.setAttribute('width', '8');`, 8, 2},
		// 150 is the default height, so the size, and the buffer's, stay the same.
		{"removeAttribute", `c.height = 150; ctx.fillRect(0, 0, 8, 2); c.removeAttribute('height');`, 8, 150},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, _, res := runJS(t, canvasPage(`
				var c = document.getElementById('c');
				c.width = 8; c.height = 2;
				var ctx = c.getContext('2d');
				ctx.fillStyle = 'red';
				ctx.fillRect(0, 0, 8, 2);
				`+c.script+`
				ctx.fillRect(1, 1, 1, 1);
			`))
			if res.ScriptsFailed != 0 {
				t.Fatalf("script failed: %+v", res)
			}
			n := byID(root, "c")
			if n.CanvasW != c.w || n.CanvasH != c.h || len(n.CanvasPixels) != c.w*c.h*4 {
				t.Fatalf("bitmap is %dx%d in %d bytes, want %dx%d", n.CanvasW, n.CanvasH, len(n.CanvasPixels), c.w, c.h)
			}
			for i := 0; i < c.w*c.h; i++ {
				want := byte(0)
				if i == c.w+1 {
					want = 255
				}
				if a := n.CanvasPixels[i*4+3]; a != want {
					t.Errorf("alpha at (%d,%d) = %d, want %d", i%c.w, i/c.w, a, want)
				}
			}
		})
	}
}
