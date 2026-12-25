// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package pdfcanvas

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"testing"

	"github.com/go-pdfkit/pdfkit"
	"rsc.io/pdf"

	"github.com/go-webengine/engine"
	"github.com/go-webengine/engine/paint"
)

// plasmaPhoto builds a deterministic w×h opaque image whose channels vary
// smoothly in both axes (a few overlaid sine waves per channel, like a
// simple photograph): good material for DCT (low spatial frequencies, so
// JPEG keeps very few coefficients) while still changing from one pixel to
// the next, so a generic byte-oriented compressor (FlateDecode on raw RGB
// samples) cannot just run-length it away. A flat gradient or solid colour
// would flatter both equally and prove nothing; real noise would flatter
// neither. This is report go-slides's own repro in miniature: an 8.7 MB
// real photograph is exactly the "many smooth low-frequency regions, not
// byte-identical to its neighbour" shape this approximates.
//
// photoNoise's small per-pixel jitter is part of that shape, not an
// afterthought: pdfkit >= v0.28.0 tries a PNG row predictor (/Predictor 15)
// under FlateDecode and keeps it whenever it beats plain deflate
// (predictor.go's encodeSamples) — and a pure sum-of-sines image, with no
// per-pixel noise, has exactly the smooth, locally-linear deltas that
// predictor is built to crush, which let the "baseline" collapse to 0.27x
// the raw byte count instead of demonstrating anything (caught by this
// test's own sanity check below). A real photograph carries sensor and
// quantization noise at this grain, which defeats delta coding the same
// way, while doing nothing to a frequency-domain JPEG encoder — which is
// the whole point of what go-slides measured.
func plasmaPhoto(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x), float64(y)
			r := 128 + 60*math.Sin(fx/23) + 40*math.Sin(fy/31) + 25*math.Sin((fx+fy)/17)
			g := 128 + 60*math.Sin(fx/19+1) + 40*math.Sin(fy/29+2) + 25*math.Sin((fx-fy)/13)
			b := 128 + 60*math.Sin(fx/27+2) + 40*math.Sin(fy/21+1) + 25*math.Sin((fx*0.5+fy)/11)
			img.Set(x, y, color.NRGBA{
				R: clamp8(r + photoNoise(x, y, 0)),
				G: clamp8(g + photoNoise(x, y, 1)),
				B: clamp8(b + photoNoise(x, y, 2)),
				A: 255,
			})
		}
	}
	return img
}

// photoNoise returns a small, deterministic per-pixel perturbation (roughly
// ±8 levels) for pixel (x, y) on the given channel: a splitmix64-style
// integer hash, not math/rand, so the fixture it feeds stays byte-for-byte
// reproducible across runs and platforms.
func photoNoise(x, y, channel int) float64 {
	h := uint64(x)*0x9E3779B97F4A7C15 ^ uint64(y)*0xC2B2AE3D27D4EB4F ^ uint64(channel+1)*0x165667B19E3779F9
	h ^= h >> 33
	h *= 0xFF51AFD7ED558CCD
	h ^= h >> 33
	h *= 0xC4CEB9FE1A85EC53
	h ^= h >> 33
	return float64(h%17) - 8 // ~uniform in [-8, 8]
}

func clamp8(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// TestAsRGBALeavesTransparencyAlone: an RGBA is premultiplied and an NRGBA is
// not, so one translucent pixel is enough to keep the image as it is.
//
// This test and the next come first in the file: the conversions they check
// are used by the others, which would panic on a wrong one before any
// assertion could say what it is.
func TestAsRGBALeavesTransparencyAlone(t *testing.T) {
	img := flatImage(4, 4)
	if _, ok := asRGBA(img).(*image.RGBA); !ok {
		t.Errorf("asRGBA of an opaque NRGBA is a %T, want an *image.RGBA", asRGBA(img))
	}
	img.SetNRGBA(3, 3, color.NRGBA{R: 200, A: 128})
	if got := asRGBA(img); got != image.Image(img) {
		t.Errorf("asRGBA of a translucent NRGBA is a %T, want the image itself", got)
	}
}

// TestToRGBACopiesOnlyOtherTypes: an RGBA is returned as it is, and an image
// of another type as an RGBA of the same bounds and pixels.
func TestToRGBACopiesOnlyOtherTypes(t *testing.T) {
	rgba := image.NewRGBA(image.Rect(0, 0, 2, 2))
	if got := toRGBA(rgba); got != rgba {
		t.Error("toRGBA of an RGBA is another image, want the image itself")
	}
	grey := image.NewGray(image.Rect(3, 5, 5, 7))
	grey.SetGray(4, 6, color.Gray{Y: 77})
	got := toRGBA(grey)
	if got == nil {
		t.Fatal("toRGBA of a Gray is nil, want its copy")
	}
	if got.Rect != grey.Rect {
		t.Errorf("bounds = %v, want %v", got.Rect, grey.Rect)
	}
	if c, want := got.RGBAAt(4, 6), (color.RGBA{R: 77, G: 77, B: 77, A: 255}); c != want {
		t.Errorf("pixel = %v, want %v", c, want)
	}
}

// TestLargeOpaqueImageIsEmbeddedAsJPEG is the unit-level check on Canvas.Image
// itself: an opaque image at or above jpegPhotoPixels is re-encoded as JPEG
// (/DCTDecode) rather than taking pdfkit's default raw-samples-under-
// /FlateDecode path, and the DCTDecode stream is markedly smaller than what
// the default path produces for the same pixels — the mechanism go-slides
// measured as a 4x-9x blowup on their CSS background-image photographs.
func TestLargeOpaqueImageIsEmbeddedAsJPEG(t *testing.T) {
	img := plasmaPhoto(320, 240) // 76,800px, clears jpegPhotoPixels (40,000)

	doc := pdfkit.New(pdfkit.Options{})
	newPage := doc.AddPage(pdfkit.NewPageSize(100, 100))
	New(newPage, 1, nil).Image(img, imgRect())
	newFilter, newLen := soleImageFilterAndLen(t, doc, newPage)
	if newFilter != "DCTDecode" {
		t.Fatalf("Filter = %q, want DCTDecode for a %dx%d opaque image", newFilter, img.Bounds().Dx(), img.Bounds().Dy())
	}

	// The behaviour being fixed: pdfkit's own default path for the exact
	// same pixels, called directly (bypassing Canvas.Image's JPEG step).
	oldDoc := pdfkit.New(pdfkit.Options{})
	oldPage := oldDoc.AddPage(pdfkit.NewPageSize(100, 100))
	oldPage.DrawImage(img, pdfkit.Rect{Width: 100, Height: 100})
	oldFilter, oldLen := soleImageFilterAndLen(t, oldDoc, oldPage)
	if oldFilter != "FlateDecode" {
		t.Fatalf("baseline Filter = %q, want FlateDecode (this is pdfkit's documented default)", oldFilter)
	}

	rawRGB := int64(img.Bounds().Dx() * img.Bounds().Dy() * 3)
	if newLen >= oldLen {
		t.Errorf("DCTDecode length %d, want it smaller than the FlateDecode baseline %d", newLen, oldLen)
	}
	if newLen*2 >= oldLen {
		t.Errorf("DCTDecode length %d is not meaningfully smaller than the FlateDecode baseline %d (want well under half)", newLen, oldLen)
	}
	if ratio := float64(oldLen) / float64(rawRGB); ratio < 0.5 {
		t.Errorf("baseline FlateDecode length %d is only %.2fx the raw RGB byte count %d: this synthetic image no longer demonstrates the blowup (want the default path close to the raw size)", oldLen, ratio, rawRGB)
	}
	t.Logf("%dx%d opaque image: raw RGB %d bytes, FlateDecode(default) %d bytes, DCTDecode(fixed) %d bytes", img.Bounds().Dx(), img.Bounds().Dy(), rawRGB, oldLen, newLen)
}

// flatImage is a w×h opaque image of one colour.
func flatImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{R: 30, G: 90, B: 160, A: 255}), image.Point{}, draw.Src)
	return img
}

// screenshot is a w×h opaque image shaped like a page of text: a coloured
// header, then rows of sharp-edged dark marks of uneven widths on white.
func screenshot(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	fill := func(r image.Rectangle, c color.NRGBA) {
		draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	fill(img.Bounds(), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	fill(image.Rect(0, 0, w, 24), color.NRGBA{R: 30, G: 90, B: 160, A: 255})
	for y := 36; y+8 < h; y += 14 {
		for x, i := 10, 0; x+8 < w; i++ {
			mark := 2 + (i*7+y)%5
			fill(image.Rect(x, y, x+mark, y+8), color.NRGBA{R: 20, G: 20, B: 20, A: 255})
			x += mark + 2
		}
	}
	return img
}

// TestLargeGraphicIsEmbeddedWithoutLossWhenSmaller: above jpegPhotoPixels an
// opaque image is JPEG only if that makes it smaller. A flat colour and a
// page of text do not: they must be stored without loss, in fewer bytes than
// the JPEG they used to become.
func TestLargeGraphicIsEmbeddedWithoutLossWhenSmaller(t *testing.T) {
	for name, img := range map[string]image.Image{
		"flat colour":  flatImage(320, 240),
		"page of text": screenshot(320, 240),
	} {
		t.Run(name, func(t *testing.T) {
			asJPEG, ok := jpegPhoto(img)
			if !ok {
				t.Fatal("jpegPhoto refused an opaque image")
			}
			doc := pdfkit.New(pdfkit.Options{})
			pg := doc.AddPage(pdfkit.NewPageSize(100, 100))
			New(pg, 1, nil).Image(img, imgRect())
			filter, length := soleImageFilterAndLen(t, doc, pg)
			if filter != "FlateDecode" {
				t.Errorf("Filter = %q, want FlateDecode", filter)
			}
			if length >= int64(len(asJPEG)) {
				t.Errorf("stored in %d bytes, want fewer than the %d of its JPEG", length, len(asJPEG))
			}
			t.Logf("stored in %d bytes; its JPEG takes %d", length, len(asJPEG))
		})
	}
}

// greyPage is a w×h page of text in 8-bit grey levels, with a photograph
// across its first photo rows: the more of it, the worse the page does without
// loss against its JPEG.
func greyPage(w, h, photo int) *image.Gray {
	g := image.NewGray(image.Rect(0, 0, w, h))
	draw.Draw(g, g.Rect, screenshot(w, h), image.Point{}, draw.Src)
	draw.Draw(g, image.Rect(0, 0, w, photo), plasmaPhoto(w, photo), image.Point{}, draw.Src)
	return g
}

// TestTheSmallerEncodingIsWritten: what is stored is never larger than the
// JPEG, nor than what pdfkit makes of the same pixels, on two images whose PNG
// encoding misleads. pdfkit stores the first shorter without the PNG row
// filters, below its JPEG when the PNG is above it. The second has one
// channel, and so has its PNG, but pdfkit stores three.
func TestTheSmallerEncodingIsWritten(t *testing.T) {
	for _, c := range []struct {
		name string
		img  image.Image
	}{
		{"flat slide", flatImage(1280, 720)},
		{"photo and text in grey levels", greyPage(320, 240, 130)},
	} {
		t.Run(c.name, func(t *testing.T) {
			asJPEG, ok := jpegPhoto(c.img)
			if !ok {
				t.Fatal("jpegPhoto refused an opaque image")
			}
			var asPNG bytes.Buffer
			if err := png.Encode(&asPNG, c.img); err != nil {
				t.Fatal(err)
			}
			ref := pdfkit.New(pdfkit.Options{})
			refPage := ref.AddPage(pdfkit.NewPageSize(100, 100))
			refPage.DrawImage(c.img, pdfkit.Rect{Width: 100, Height: 100})
			_, lossless := soleImageFilterAndLen(t, ref, refPage)

			if (lossless <= int64(len(asJPEG))) == (asPNG.Len() <= len(asJPEG)) {
				t.Errorf("the PNG, %d bytes, answers like pdfkit's %d against the JPEG's %d: this image tests nothing", asPNG.Len(), lossless, len(asJPEG))
			}

			doc := pdfkit.New(pdfkit.Options{})
			pg := doc.AddPage(pdfkit.NewPageSize(100, 100))
			New(pg, 1, nil).Image(c.img, imgRect())
			filter, length := soleImageFilterAndLen(t, doc, pg)
			if want := min(lossless, int64(len(asJPEG))); length != want {
				t.Errorf("stored in %d bytes (%s), want %d", length, filter, want)
			}
			t.Logf("JPEG %d, PNG %d, pdfkit %d: stored in %d bytes (%s)", len(asJPEG), asPNG.Len(), lossless, length, filter)
		})
	}
}

// TestLosslessFitsStopsAtTheLimit: the answer turns exactly at the shorter of
// the two encodings, so an equal size keeps the image lossless. The unfiltered
// one is pdfkit's own stream, to the byte.
func TestLosslessFitsStopsAtTheLimit(t *testing.T) {
	size := func(encode func(*bytes.Buffer) error) int {
		var buf bytes.Buffer
		if err := encode(&buf); err != nil {
			t.Fatal(err)
		}
		return buf.Len()
	}
	gradient := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for i := range gradient.Pix {
		gradient.Pix[i] = uint8(i/4%320/2 + i/4/320)
		if i%4 == 3 {
			gradient.Pix[i] = 255
		}
	}
	for _, c := range []struct {
		name     string
		img      *image.RGBA
		filtered bool // which of the two is shorter
	}{
		{"flat colour", asRGBA(flatImage(1280, 720)).(*image.RGBA), false},
		{"gradient", gradient, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			plain := size(func(b *bytes.Buffer) error { return deflate(b, rgbSamples(c.img)) })
			filtered := size(func(b *bytes.Buffer) error { return png.Encode(b, c.img) })
			if (filtered < plain) != c.filtered {
				t.Fatalf("%d bytes filtered, %d unfiltered: this image tests the other encoding", filtered, plain)
			}
			if !c.filtered {
				doc := pdfkit.New(pdfkit.Options{})
				pg := doc.AddPage(pdfkit.NewPageSize(100, 100))
				pg.DrawImage(c.img, pdfkit.Rect{Width: 100, Height: 100})
				if _, n := soleImageFilterAndLen(t, doc, pg); n != int64(plain) {
					t.Errorf("the unfiltered encoding takes %d bytes, pdfkit's %d", plain, n)
				}
			}
			limit := min(plain, filtered)
			if !losslessFits(c.img, limit) {
				t.Errorf("losslessFits = false at the encoded size, %d", limit)
			}
			if losslessFits(c.img, limit-1) {
				t.Errorf("losslessFits = true one byte under the encoded size, %d", limit)
			}
		})
	}
}

// throughAt is an image that can only be read through At.
type throughAt struct{ image.Image }

// TestOpaqueNRGBAIsDrawnFromItsBytes: an opaque NRGBA, here a sub-image whose
// rows are not contiguous, is written exactly as its pixels read through At
// are, for a number of allocations that does not follow its size.
func TestOpaqueNRGBAIsDrawnFromItsBytes(t *testing.T) {
	write := func(img image.Image) []byte {
		doc := pdfkit.New(pdfkit.Options{})
		New(doc.AddPage(pdfkit.NewPageSize(100, 100)), 1, nil).Image(img, imgRect())
		var buf bytes.Buffer
		if err := doc.Write(&buf); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	for name, whole := range map[string]*image.NRGBA{
		"stored as JPEG":      plasmaPhoto(320, 240),
		"stored without loss": screenshot(320, 240),
	} {
		t.Run(name, func(t *testing.T) {
			img := whole.SubImage(image.Rect(13, 7, 301, 233))
			if !bytes.Equal(write(img), write(throughAt{img})) {
				t.Error("the document differs from the one read through At")
			}
			if n := testing.AllocsPerRun(5, func() { write(img) }); n > 2000 {
				t.Errorf("%.0f allocations for %d pixels, want at most 2000", n, img.Bounds().Dx()*img.Bounds().Dy())
			}
		})
	}
}

// BenchmarkImage measures one Canvas.Image of a 1280×720 bitmap, a slide's
// background, for an image that ends as JPEG and one that does not.
func BenchmarkImage(b *testing.B) {
	for _, c := range []struct {
		name string
		img  image.Image
	}{
		{"photo", plasmaPhoto(1280, 720)},
		{"screenshot", screenshot(1280, 720)},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				doc := pdfkit.New(pdfkit.Options{})
				New(doc.AddPage(pdfkit.NewPageSize(100, 100)), 1, nil).Image(c.img, imgRect())
			}
		})
	}
}

// BenchmarkPhotoSteps sets losslessFits, on the photograph it answers no for,
// against the JPEG encoding it follows.
func BenchmarkPhotoSteps(b *testing.B) {
	img := asRGBA(plasmaPhoto(1280, 720))
	data, ok := jpegPhoto(img)
	if !ok {
		b.Fatal("jpegPhoto refused an opaque image")
	}
	b.Run("jpegPhoto", func(b *testing.B) {
		for b.Loop() {
			jpegPhoto(img)
		}
	})
	b.Run("losslessFits", func(b *testing.B) {
		for b.Loop() {
			if losslessFits(img, len(data)) {
				b.Fatal("the photograph is smaller without loss: it measures nothing")
			}
		}
	})
}

// TestTransparentLargeImageStaysLossless: DrawJPEG has no soft mask, so an
// image with any transparency must keep the default, lossless path even
// above jpegPhotoPixels.
func TestTransparentLargeImageStaysLossless(t *testing.T) {
	src := plasmaPhoto(320, 240)
	img := image.NewNRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	// One transparent pixel is enough to fail isOpaque.
	img.SetNRGBA(0, 0, color.NRGBA{A: 0})

	doc := pdfkit.New(pdfkit.Options{})
	pg := doc.AddPage(pdfkit.NewPageSize(100, 100))
	New(pg, 1, nil).Image(img, imgRect())
	filter, _ := soleImageFilterAndLen(t, doc, pg)
	if filter != "FlateDecode" {
		t.Errorf("Filter = %q for an image with transparency, want FlateDecode (DrawJPEG would drop the alpha)", filter)
	}
}

// TestSmallOpaqueImageStaysLossless: below jpegPhotoPixels (an icon, a small
// logo) the lossless path stays, since JPEG's fixed overhead and block
// artifacts are a worse trade at that size.
func TestSmallOpaqueImageStaysLossless(t *testing.T) {
	img := plasmaPhoto(40, 40) // 1,600px, well under jpegPhotoPixels
	doc := pdfkit.New(pdfkit.Options{})
	pg := doc.AddPage(pdfkit.NewPageSize(100, 100))
	New(pg, 1, nil).Image(img, imgRect())
	filter, _ := soleImageFilterAndLen(t, doc, pg)
	if filter != "FlateDecode" {
		t.Errorf("Filter = %q for a 40x40 opaque image, want FlateDecode (below jpegPhotoPixels)", filter)
	}
}

// TestCSSBackgroundImagePhotoIsJPEGCompressed is the end-to-end repro of the
// go-slides report: a real `background: url(...) center / cover no-repeat`
// rule (not a Marp ![bg], but the same paint.Canvas.Image call either way —
// paint/vector.go's bgBitmap and its <img> counterpart both end here)
// painting a large opaque photo-like image onto a full-bleed section, laid
// out and drawn through the real engine+paint pipeline, must produce a
// DCTDecode XObject.
func TestCSSBackgroundImagePhotoIsJPEGCompressed(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, plasmaPhoto(320, 240)); err != nil {
		t.Fatal(err)
	}
	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	html := `<!DOCTYPE html><html><body style="margin:0">
<section style="width:320px;height:240px;background:url(` + uri + `) center / cover no-repeat"></section>
</body></html>`

	e := engine.New()
	e.DisableJS = true
	l, err := e.LayoutHTML(context.Background(), html, "", image.Rect(0, 0, 320, 240))
	if err != nil {
		t.Fatal(err)
	}
	doc := pdfkit.New(pdfkit.Options{})
	pg := doc.AddPage(pdfkit.NewPageSize(240, 180))
	c := New(pg, 0.75, nil)
	l.PaintVector(c)
	if c.Err != nil {
		t.Fatal(c.Err)
	}
	filter, length := soleImageFilterAndLen(t, doc, pg)
	if filter != "DCTDecode" {
		t.Errorf("CSS background-image Filter = %q, want DCTDecode", filter)
	}
	rawRGB := int64(320 * 240 * 3)
	if length >= rawRGB {
		t.Errorf("embedded background image is %d bytes, not smaller than its raw RGB size %d: the blowup go-slides measured", length, rawRGB)
	}
}

// hugeOpaqueImage reports a fully opaque 1-pixel-tall but extremely wide
// bitmap: wide enough (1<<16) to trip the Go JPEG encoder's own hard size
// limit without allocating anywhere near that many real pixels.
type hugeOpaqueImage struct{}

func (hugeOpaqueImage) ColorModel() color.Model { return color.NRGBAModel }
func (hugeOpaqueImage) Bounds() image.Rectangle { return image.Rect(0, 0, 1<<16, 1) }
func (hugeOpaqueImage) At(int, int) color.Color { return color.NRGBA{A: 255} }

// TestJpegPhotoFallsBackOnEncodeError exercises jpegPhoto's own error path
// (pdfcanvas.go:273): an image the Go JPEG encoder refuses (too large) must
// report ok=false, not panic or hand back a broken stream, so Canvas.Image
// has something real to fall back from.
func TestJpegPhotoFallsBackOnEncodeError(t *testing.T) {
	if _, ok := jpegPhoto(hugeOpaqueImage{}); ok {
		t.Fatal("jpegPhoto reported ok=true for an image the JPEG encoder must reject (width 1<<16)")
	}
}

// scanProbe is opaque everywhere except, optionally, at one named pixel; it
// has no Opaque() method, so isOpaque must take its per-pixel fallback scan
// (pdfcanvas.go:287-294) to answer it.
type scanProbe struct {
	w, h int
	seam image.Point // out of bounds: every pixel is opaque
}

func (p scanProbe) ColorModel() color.Model { return color.NRGBAModel }
func (p scanProbe) Bounds() image.Rectangle { return image.Rect(0, 0, p.w, p.h) }
func (p scanProbe) At(x, y int) color.Color {
	if x == p.seam.X && y == p.seam.Y {
		return color.NRGBA{R: 1, G: 2, B: 3, A: 254}
	}
	return color.NRGBA{R: 1, G: 2, B: 3, A: 255}
}

// TestIsOpaqueScansFallbackPixels pins down the fallback scan's own alpha
// test (pdfcanvas.go:290): one pixel short of full alpha must be enough to
// flip the answer, in either direction.
func TestIsOpaqueScansFallbackPixels(t *testing.T) {
	allOpaque := scanProbe{w: 4, h: 4, seam: image.Point{X: -1, Y: -1}}
	if !isOpaque(allOpaque) {
		t.Error("isOpaque = false for an image whose every pixel is fully opaque (fallback scan, no Opaque() method)")
	}
	oneTransparent := scanProbe{w: 4, h: 4, seam: image.Point{X: 2, Y: 3}}
	if isOpaque(oneTransparent) {
		t.Error("isOpaque = true for an image with one pixel at alpha 254 (fallback scan should have caught it)")
	}
}

// opaqueLies implements Opaque() reporting a fixed answer that disagrees
// with its own pixels, which are always actually opaque: an assertion on
// isOpaque's return value (not a panic) then tells whether the fast path
// (pdfcanvas.go:284) was really taken, since a scan of the real pixels
// would answer the opposite of a false claim.
type opaqueLies struct{ claim bool }

func (opaqueLies) ColorModel() color.Model { return color.NRGBAModel }
func (opaqueLies) Bounds() image.Rectangle { return image.Rect(0, 0, 2, 2) }
func (opaqueLies) At(int, int) color.Color { return color.NRGBA{A: 255} } // really always opaque
func (o opaqueLies) Opaque() bool          { return o.claim }

func TestIsOpaqueTrustsOpaqueFastPathOverPixels(t *testing.T) {
	if isOpaque(opaqueLies{claim: false}) {
		t.Error("isOpaque = true, want the Opaque() fast path's false trusted over the (actually opaque) pixels")
	}
	if !isOpaque(opaqueLies{claim: true}) {
		t.Error("isOpaque = false, want the Opaque() fast path's true value")
	}
}

func imgRect() paint.Rect { return paint.Rect{W: 100, H: 100} }

// soleImageFilterAndLen serialises doc (which must hold exactly one page,
// with exactly one image XObject on it) and reads back, with rsc.io/pdf, an
// independent reader, that image's /Filter and its *stored* stream length
// (the embedded, filtered byte count — what the file actually spends on
// it, not the decoded pixel count).
func soleImageFilterAndLen(t *testing.T, doc *pdfkit.Document, _ *pdfkit.Page) (filter string, length int64) {
	t.Helper()
	var buf bytes.Buffer
	if err := doc.Write(&buf); err != nil {
		t.Fatal(err)
	}
	r, err := pdf.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	xo := r.Page(1).V.Key("Resources").Key("XObject")
	var found []string
	for _, k := range xo.Keys() {
		v := xo.Key(k)
		if v.Key("Subtype").Name() != "Image" {
			continue
		}
		found = append(found, k)
		filter = v.Key("Filter").Name()
		length = v.Key("Length").Int64()
	}
	if len(found) != 1 {
		t.Fatalf("page has %d image XObjects (%v), want exactly 1", len(found), found)
	}
	return filter, length
}
