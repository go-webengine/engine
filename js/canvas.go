// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"math"
	"strconv"
	"strings"

	"github.com/dop251/goja"
	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
	"github.com/go-widgets/painter"
)

// defineCanvas adds <canvas>'s own surface — getContext and the width/
// height IDL accessors — to an element wrapper defineElement already built.
// Scoped to a confirmed real need, found live on stripe.com: Three.js
// generates small offscreen 2D canvases as WebGL textures via exactly
// beginPath/moveTo/lineTo/arc/rect/fill/fillRect/fillStyle/clearRect, and
// several WebGL-support feature-detection paths call
// canvas.getContext("webgl") first and must get null back — not a thrown
// TypeError — to fall through gracefully. createImageData/putImageData
// were added once go-widgets/webcanvas's own pixel-blit path (its real
// caller, playground.wasmcontainers.github.io) surfaced the confirmed
// trigger. Still deliberately NOT here, no confirmed trigger yet:
// stroke()/strokeStyle, gradients/patterns, drawImage, getImageData,
// toDataURL, save/restore, transforms (translate/scale/rotate), and text.
func (b *binder) defineCanvas(o *goja.Object, n *dom.Node) {
	b.accessor(o, "width",
		func() goja.Value { return b.vm.ToValue(canvasWidth(n)) },
		func(v goja.Value) { b.setCanvasDim(n, "width", v, 300) })
	b.accessor(o, "height",
		func() goja.Value { return b.vm.ToValue(canvasHeight(n)) },
		func(v goja.Value) { b.setCanvasDim(n, "height", v, 150) })

	o.Set("getContext", func(call goja.FunctionCall) goja.Value {
		if call.Argument(0).String() != "2d" {
			// Every OTHER context type (webgl, webgl2, bitmaprenderer, …) is
			// a real, named "not supported" outcome per the HTML Standard's
			// own getContext algorithm — null, never a thrown error.
			return goja.Null()
		}
		if ctx, ok := b.canvasCtx[n]; ok {
			return ctx
		}
		ctx := b.newCanvas2D(n)
		if b.canvasCtx == nil {
			b.canvasCtx = map[*dom.Node]*goja.Object{}
		}
		b.canvasCtx[n] = ctx
		return ctx
	})
}

// canvasWidth/canvasHeight are the IDL width/height getters: the width/
// height content attribute if it parses as a non-negative integer, else the
// HTML Standard's own 300x150 default (§4.12.5). Layout sizes the box with
// dom.CanvasWidth and dom.CanvasHeight, which apply the same rule;
// TestCanvasBitmapAndLayoutAgree holds the two together.
func canvasWidth(n *dom.Node) int  { return canvasDim(n, "width", 300) }
func canvasHeight(n *dom.Node) int { return canvasDim(n, "height", 150) }

// canvasDim applies the HTML Standard's rules for parsing non-negative
// integers (§2.3.4.2): leading ASCII whitespace, an optional sign, digits,
// and anything after them ignored, so "4px" is 4. A value past 2^31-1, the
// largest an IDL unsigned long reflects, counts as invalid.
func canvasDim(n *dom.Node, name string, def int) int {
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

// maxCanvasPixels bounds one canvas bitmap or ImageData, both of whose
// dimensions a page picks freely: 8192x8192, 256 MiB of RGBA. That is eight
// times a 3840x2160 screen, and small enough that the byte count still fits
// a 32-bit int.
const maxCanvasPixels = 1 << 26

// canvasTooLarge reports whether a w x h bitmap is past maxCanvasPixels,
// for positive w and h. It divides because w*h can wrap around.
func canvasTooLarge(w, h int) bool { return w > maxCanvasPixels/h }

// setCanvasDim backs the width/height IDL setters: they set the
// corresponding content attribute, which resets the canvas. The value converts
// to a Web IDL unsigned long: truncated, then taken modulo 2^32. One past
// 2^31-1 after that, as -1 is, sets the default (HTML Standard §2.6.1).
func (b *binder) setCanvasDim(n *dom.Node, name string, v goja.Value, def int) {
	f := math.Mod(math.Trunc(v.ToFloat()), 1<<32)
	if f < 0 {
		f += 1 << 32
	}
	i := 0 // what NaN and the infinities convert to; f is NaN for them
	if f > math.MaxInt32 {
		i = def
	} else if f > 0 {
		i = int(f)
	}
	b.setAttr(n, name, strconv.Itoa(i))
}

// resetCanvas drops n's bitmap and returns its 2D context to the default state
// when attribute name gives its size: HTML Standard §4.12.5 does both whenever
// width or height is set or removed, even to the value it had. Only a canvas
// ever has either.
func (b *binder) resetCanvas(n *dom.Node, name string) {
	if name != "width" && name != "height" {
		return
	}
	n.CanvasPixels = nil
	n.CanvasW, n.CanvasH = 0, 0
	if reset := b.canvasReset[n]; reset != nil {
		reset()
	}
}

// newCanvas2D builds one <canvas>'s CanvasRenderingContext2D: a mutable
// outline (go-widgets/painter's own Path, the exact outline builder this
// engine's paint package already rasterises SVG/clip-path/list-marker
// shapes with) plus the one paint style a real caller sets before filling,
// fillStyle. beginPath/moveTo/lineTo/closePath/rect/arc build the outline;
// fill()/fillRect() rasterise it (or a plain rect) into the canvas's own
// pixel buffer, lazily allocated at its CURRENT width/height the first time
// anything is drawn — matching a real browser's "the bitmap exists once you
// ask for a context," not before.
func (b *binder) newCanvas2D(n *dom.Node) *goja.Object {
	ctx := b.vm.NewObject()
	var path *painter.Path
	var fillColor css.Color
	var fillStr string
	reset := func() {
		path = painter.NewPath()
		fillColor, fillStr = css.Color{A: 255}, "#000000" // the spec's own fillStyle default
	}
	reset()
	if b.canvasReset == nil {
		b.canvasReset = map[*dom.Node]func(){}
	}
	b.canvasReset[n] = reset

	// ensure allocates/returns a PixelPainter over the canvas's own pixel
	// buffer, sized to its CURRENT width/height — re-allocating if a script
	// resized the element since the buffer was last (re)made. A 0-sized
	// canvas (width or height set to 0) has nothing to paint into, and
	// neither has one past maxCanvasPixels.
	ensure := func() *painter.PixelPainter {
		w, h := canvasWidth(n), canvasHeight(n)
		if w <= 0 || h <= 0 {
			return nil
		}
		if canvasTooLarge(w, h) {
			return nil
		}
		if len(n.CanvasPixels) != w*h*4 {
			n.CanvasPixels = make([]byte, w*h*4)
			n.CanvasW, n.CanvasH = w, h
		}
		return painter.NewPixelPainter(n.CanvasPixels, w, h)
	}

	ctx.Set("beginPath", func(goja.FunctionCall) goja.Value {
		path = painter.NewPath()
		return goja.Undefined()
	})
	ctx.Set("closePath", func(goja.FunctionCall) goja.Value {
		path.Close()
		return goja.Undefined()
	})
	ctx.Set("moveTo", func(call goja.FunctionCall) goja.Value {
		path.MoveTo(call.Argument(0).ToFloat(), call.Argument(1).ToFloat())
		return goja.Undefined()
	})
	ctx.Set("lineTo", func(call goja.FunctionCall) goja.Value {
		path.LineTo(call.Argument(0).ToFloat(), call.Argument(1).ToFloat())
		return goja.Undefined()
	})
	ctx.Set("rect", func(call goja.FunctionCall) goja.Value {
		x, y := call.Argument(0).ToFloat(), call.Argument(1).ToFloat()
		w, h := call.Argument(2).ToFloat(), call.Argument(3).ToFloat()
		path.MoveTo(x, y).LineTo(x+w, y).LineTo(x+w, y+h).LineTo(x, y+h).Close()
		return goja.Undefined()
	})
	ctx.Set("arc", func(call goja.FunctionCall) goja.Value {
		cx, cy := call.Argument(0).ToFloat(), call.Argument(1).ToFloat()
		r := call.Argument(2).ToFloat()
		start, end := call.Argument(3).ToFloat(), call.Argument(4).ToFloat()
		ccw := call.Argument(5).ToBoolean()
		arcToBezier(path, cx, cy, r, start, end, ccw)
		return goja.Undefined()
	})
	ctx.Set("fill", func(goja.FunctionCall) goja.Value {
		if pp := ensure(); pp != nil {
			pp.FillPath(path, painterRGBA(fillColor), painter.NonZero)
		}
		return goja.Undefined()
	})
	ctx.Set("fillRect", func(call goja.FunctionCall) goja.Value {
		if pp := ensure(); pp != nil {
			r := painter.Rect{
				X: int(call.Argument(0).ToFloat()), Y: int(call.Argument(1).ToFloat()),
				W: int(call.Argument(2).ToFloat()), H: int(call.Argument(3).ToFloat()),
			}
			pp.FillRect(r, painterRGBA(fillColor))
		}
		return goja.Undefined()
	})
	ctx.Set("clearRect", func(call goja.FunctionCall) goja.Value {
		if len(n.CanvasPixels) > 0 {
			clearCanvasRect(n, call.Argument(0).ToFloat(), call.Argument(1).ToFloat(),
				call.Argument(2).ToFloat(), call.Argument(3).ToFloat())
		}
		return goja.Undefined()
	})
	b.accessor(ctx, "fillStyle",
		func() goja.Value { return b.vm.ToValue(fillStr) },
		func(v goja.Value) {
			s := v.String()
			if c, ok := css.ParseColor(s); ok {
				fillColor, fillStr = c, s
			}
		})
	b.accessor(ctx, "canvas", func() goja.Value { return b.wrap(n) }, nil)

	// createImageData/putImageData: the confirmed real trigger is
	// go-widgets/webcanvas's own blit path (run_js.go's MountWith/Put),
	// which allocates one ImageData up front and repeatedly fills+pushes it
	// — so only the (width, height) constructor form and the offset/
	// dirty-rect putImageData form it actually calls are implemented here,
	// per this file's own "deliberately not here, no confirmed trigger yet"
	// discipline above.
	ctx.Set("createImageData", func(call goja.FunctionCall) goja.Value {
		w := int(call.Argument(0).ToInteger())
		h := int(call.Argument(1).ToInteger())
		if w <= 0 || h <= 0 {
			panic(b.vm.NewTypeError("createImageData: width and height must be positive"))
		}
		if canvasTooLarge(w, h) {
			panic(b.wasmError("RangeError", "createImageData: the requested size is too large"))
		}
		return b.newImageData(w, h, make([]byte, w*h*4))
	})
	ctx.Set("putImageData", func(call goja.FunctionCall) goja.Value {
		imgData, ok := call.Argument(0).(*goja.Object)
		if !ok {
			return goja.Undefined()
		}
		// Any object gets here, not only what createImageData returned, so
		// its width, height and data are three independent claims: each may
		// be missing, and data may be shorter than the other two say.
		srcW, srcH := intProperty(imgData, "width"), intProperty(imgData, "height")
		src, ok := b.viewMutableBytes(imgData.Get("data"))
		if !ok || srcW <= 0 || srcH <= 0 {
			return goja.Undefined()
		}
		if canvasTooLarge(srcW, srcH) || len(src) < srcW*srcH*4 {
			return goja.Undefined()
		}
		dx := int(call.Argument(1).ToInteger())
		dy := int(call.Argument(2).ToInteger())
		dirtyX, dirtyY, dirtyW, dirtyH := 0, 0, srcW, srcH
		if len(call.Arguments) >= 7 {
			dirtyX = int(call.Argument(3).ToInteger())
			dirtyY = int(call.Argument(4).ToInteger())
			dirtyW = int(call.Argument(5).ToInteger())
			dirtyH = int(call.Argument(6).ToInteger())
		}
		putCanvasImageData(n, src, srcW, srcH, dx, dy, dirtyX, dirtyY, dirtyW, dirtyH)
		return goja.Undefined()
	})
	return ctx
}

// intProperty reads an integer property of a page-supplied object, 0 when
// the object has no such property (goja's Get returns a nil Value then).
func intProperty(o *goja.Object, name string) int {
	v := o.Get(name)
	if v == nil {
		return 0
	}
	return int(v.ToInteger())
}

// newImageData builds an ImageData (HTML Standard, Canvas 2D §4.12.5.4):
// readonly width/height plus a data Uint8ClampedArray view over data — a
// genuine TypedArray backed by a real ArrayBuffer, so a guest's raw
// CopyBytesToJS byte-writes into it (as go-widgets/webcanvas's own alloc
// path does) land exactly where putImageData will later read them back
// from via viewMutableBytes.
func (b *binder) newImageData(w, h int, data []byte) *goja.Object {
	obj := b.vm.NewObject()
	obj.Set("data", b.newUint8ClampedArray(data))
	b.accessor(obj, "width", func() goja.Value { return b.vm.ToValue(w) }, nil)
	b.accessor(obj, "height", func() goja.Value { return b.vm.ToValue(h) }, nil)
	return obj
}

// putCanvasImageData is putImageData's pixel copy: src (srcW x srcH, RGBA8)
// is written byte-for-byte (Canvas 2D's putImageData replaces, it never
// composites) into the canvas's own pixel buffer at (dx,dy), restricted to
// the dirty rect [dirtyX,dirtyY,dirtyX+dirtyW,dirtyY+dirtyH) within src and
// clamped to both the source and the canvas's own bounds — the same
// clamping shape as clearCanvasRect above.
func putCanvasImageData(n *dom.Node, src []byte, srcW, srcH, dx, dy, dirtyX, dirtyY, dirtyW, dirtyH int) {
	x0, y0 := clampInt(float64(dirtyX), 0, srcW), clampInt(float64(dirtyY), 0, srcH)
	x1, y1 := clampInt(float64(dirtyX+dirtyW), 0, srcW), clampInt(float64(dirtyY+dirtyH), 0, srcH)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	w, h := canvasWidth(n), canvasHeight(n)
	if w <= 0 || h <= 0 {
		return
	}
	if canvasTooLarge(w, h) {
		return
	}
	if len(n.CanvasPixels) != w*h*4 {
		n.CanvasPixels = make([]byte, w*h*4)
		n.CanvasW, n.CanvasH = w, h
	}
	cx0, cy0 := clampInt(float64(dx+x0), 0, w), clampInt(float64(dy+y0), 0, h)
	cx1, cy1 := clampInt(float64(dx+x1), 0, w), clampInt(float64(dy+y1), 0, h)
	if cx1 <= cx0 || cy1 <= cy0 {
		return
	}
	srcStride, dstStride := srcW*4, w*4
	rowBytes := (cx1 - cx0) * 4
	for row := cy0; row < cy1; row++ {
		srow := row - dy
		scol0 := cx0 - dx
		srcOff := srow*srcStride + scol0*4
		dstOff := row*dstStride + cx0*4
		copy(n.CanvasPixels[dstOff:dstOff+rowBytes], src[srcOff:srcOff+rowBytes])
	}
}

// painterRGBA converts this engine's own 8-bit colour type to painter's
// identical-shaped one — a field-for-field relabelling, not a conversion.
func painterRGBA(c css.Color) painter.RGBA {
	return painter.RGBA{R: c.R, G: c.G, B: c.B, A: c.A}
}

// clearCanvasRect sets every pixel in [x,y,x+w,y+h) (clamped to the canvas's
// own bounds) to fully transparent black — Canvas2D's clearRect, which,
// unlike fillRect, is NOT a composite-over (painter.Painter has no such
// primitive: filling with a transparent colour would correctly do nothing,
// per the Porter-Duff "over" operator fillRect's own compositing already
// uses). Writes the raw buffer directly, the same shape as paint/vector.go's
// own ink-clearing after a raster fallback.
func clearCanvasRect(n *dom.Node, x, y, w, h float64) {
	cw, ch := n.CanvasW, n.CanvasH
	x0, y0 := clampInt(x, 0, cw), clampInt(y, 0, ch)
	x1, y1 := clampInt(x+w, 0, cw), clampInt(y+h, 0, ch)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	stride := cw * 4
	for row := y0; row < y1; row++ {
		clear(n.CanvasPixels[row*stride+x0*4 : row*stride+x1*4])
	}
}

func clampInt(v float64, lo, hi int) int {
	i := int(v)
	if i < lo {
		return lo
	}
	if i > hi {
		return hi
	}
	return i
}

// arcToBezier appends a circular arc (Canvas2D's arc(x, y, radius,
// startAngle, endAngle, counterclockwise), HTML/CSSOM Canvas §4.12.5.1.14)
// to path as cubic Bezier segments of at most 90 degrees each, via the
// standard 4/3*tan(theta/4) control-point approximation — the same
// construction real browsers use for this exact call. Always starts a new
// subpath at the arc's own first point; no confirmed real caller chains an
// arc onto a preceding moveTo/lineTo point instead.
func arcToBezier(path *painter.Path, cx, cy, r, start, end float64, ccw bool) {
	if r <= 0 {
		return
	}
	sweep := end - start
	switch {
	case ccw && sweep > 0:
		sweep -= 2 * math.Pi * math.Ceil(sweep/(2*math.Pi))
	case !ccw && sweep < 0:
		sweep += 2 * math.Pi * math.Ceil(-sweep/(2*math.Pi))
	}
	if math.Abs(sweep) > 2*math.Pi {
		sweep = math.Copysign(2*math.Pi, sweep)
	}
	path.MoveTo(cx+r*math.Cos(start), cy+r*math.Sin(start))
	const maxSeg = math.Pi / 2
	segs := int(math.Ceil(math.Abs(sweep) / maxSeg))
	if segs < 1 {
		segs = 1
	}
	step := sweep / float64(segs)
	a0 := start
	for i := 0; i < segs; i++ {
		a1 := a0 + step
		k := 4.0 / 3.0 * math.Tan(step/4)
		x0, y0 := cx+r*math.Cos(a0), cy+r*math.Sin(a0)
		x1, y1 := cx+r*math.Cos(a1), cy+r*math.Sin(a1)
		c1x, c1y := x0-k*r*math.Sin(a0), y0+k*r*math.Cos(a0)
		c2x, c2y := x1+k*r*math.Sin(a1), y1-k*r*math.Cos(a1)
		path.CubicTo(c1x, c1y, c2x, c2y, x1, y1)
		a0 = a1
	}
}
