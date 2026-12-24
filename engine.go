// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

// Package engine is a pure-Go (CGO=0) web rendering engine: it fetches a URL,
// parses the HTML into a DOM, applies a real CSS subset (cascade, inheritance,
// var(), @media, dark-mode, gradients), runs the page's JavaScript against a
// real DOM binding, lays the content out with a full box model (block, inline,
// float, flex, grid, table, position), and paints anti-aliased text,
// backgrounds, gradients, box-shadows, images and SVG to an image.RGBA. A
// settle-then-render loop re-lays-out after scripts mutate the DOM, so
// script-driven changes are reflected in the output; set Engine.DisableJS to
// render the static, no-JavaScript document instead.
package engine

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html/charset"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
	"github.com/go-webengine/engine/paint"
)

// Document is a fetched and parsed page.
type Document struct {
	URL   string    // final URL after redirects
	Title string    // <title> text
	Root  *dom.Node // owned DOM tree
	HTML  string    // decoded (UTF-8) source
	// CrossOriginIsolated reports whether the top document's own response
	// carried Cross-Origin-Opener-Policy: same-origin AND
	// Cross-Origin-Embedder-Policy: require-corp (or credentialless) — the
	// HTML Standard's own gate for exposing SharedArrayBuffer/Atomics at
	// all. Computed by Fetch from the real response headers; false for a
	// Document built any other way (parseDoc-style tests, a host's own
	// Fetcher, which carries no headers) unless Engine.
	// ForceCrossOriginIsolated opts in instead. Confirmed correct by
	// go-wasmcontainers directly, pushing back on an earlier draft of this
	// engine that reported it unconditionally true: this engine is used as
	// a test lane beside real browsers, so a page missing these headers
	// must see SAB denied here exactly as it would be there — reporting it
	// true regardless would be a false green, the worst outcome for a test
	// lane. It is also not merely a process-model question: a render can
	// load cross-origin subresources (scripts, images, fetch) into the SAME
	// runtime, so the Spectre-adjacent threat COOP/COEP gates against is
	// real here too, even without a JIT.
	CrossOriginIsolated bool
}

// RenderInfo carries metadata about a completed render.
type RenderInfo struct {
	Title         string
	URL           string
	ContentHeight int
}

// Engine holds the HTTP client and render configuration.
// ImageCache is an optional byte cache the engine consults before downloading a
// remote image, and populates after a successful download. A host wires it to a
// persistent (e.g. on-disk) cache so repeated renders of the same page — or of
// any page sharing an image — reuse the bytes instead of re-fetching over the
// network. Keys are absolute image URLs. Implementations must be safe for
// concurrent use (the engine loads a page's images concurrently).
type ImageCache interface {
	Get(url string) ([]byte, bool)
	Put(url string, data []byte)
}

type Engine struct {
	// Client is the HTTP client (a *net/http.Client) the engine fetches
	// with when Fetcher is nil. A build with both webengine_nonet and
	// webengine_nojs links no net/http, and Client is then a placeholder
	// that nothing reads.
	Client    *httpClient
	UserAgent string
	// Fetcher, when non-nil, fetches every http(s) URL a render needs — the
	// page, its stylesheets, images and fonts — instead of Client, giving
	// back the body and its Content-Type. A host whose platform fetches for
	// it (a browser's fetch, in WebAssembly) sets it; built with
	// webengine_nonet, it is the engine's only way to the network. The
	// engine bounds what it reads of a body as it does Client's.
	Fetcher func(ctx context.Context, url string) (body []byte, contentType string, err error)
	// ImageCache, when non-nil, is consulted before every remote image download
	// and populated after each successful one, so a host can serve repeated
	// renders from a persistent cache. Nil (the default) fetches every time.
	ImageCache ImageCache
	// MaxImages bounds how many RASTER (non-SVG) <img>/background images are
	// fetched and decoded per render — the expensive network + large-decode work.
	MaxImages int
	// MaxVectorImages bounds how many VECTOR images (inline <svg> and
	// <img src="*.svg"> / data:image/svg+xml) are rasterised per render. Vector
	// chrome (nav/footer/social/UI icons) is cheap but plentiful — real design
	// systems place many dozens ahead of the content — so it gets its OWN, more
	// generous budget. Without this split a wall of decorative icons early in the
	// DOM exhausts a single shared budget and starves the actual content photos
	// (raster) further down (the DeepMind hero black-void bug).
	MaxVectorImages int
	// MaxIframes bounds how many <iframe src="..."/srcdoc="..."> elements
	// are fetched and FULLY RENDERED (their own cascade/layout/paint, and
	// their own JavaScript — iframe.go's loadIframe recurses into this
	// engine's own top-level Fetch/RenderDocument) per render. Each one
	// costs far more than a raster image, so it gets its own small,
	// separate budget rather than sharing MaxImages — zero (the
	// zero-value for a plain &Engine{}, matching MaxImages/MaxVectorImages'
	// own zero-means-none shape, not a "zero selects a default" one) means
	// no iframe is rendered at all; New()'s own default is 4.
	MaxIframes int

	// DisableJS turns off the JavaScript pass. Offline fixture tests that must
	// stay byte-deterministic set this; the default (false) runs page scripts.
	DisableJS bool
	// JSTimeout bounds the total script + timer budget per render. Zero selects
	// js.DefaultTimeout.
	JSTimeout time.Duration
	// MaxJSHeapBytes bounds process heap growth during the JavaScript settle
	// stage (script execution AND the esbuild module-bundle fetch/parse). Some
	// real pages ship huge module graphs (GitHub, large SPAs) whose bundling
	// balloons memory into the gigabytes before any time budget trips; a watchdog
	// samples the heap and, once growth from the stage's start exceeds this bound,
	// cancels the stage so it falls back to the already-computed pre-script layout
	// instead of driving the process toward OOM. Zero selects a sane default; a
	// negative value disables the guard. On a document from Open the guard
	// watches until Close, but trips once: events dispatched after that are
	// bounded by JSTimeout, not by this.
	MaxJSHeapBytes int64
	// MaxWasmModuleBytes bounds a single WebAssembly.compile()/instantiate()
	// call's input module size. Zero selects the 32 MiB default — generous
	// for a typical compute module, small enough that a page cannot force
	// an unbounded allocation just by naming a byte count. Raise it for
	// larger real modules (Go-compiled WebAssembly binaries commonly reach
	// into the tens to low hundreds of MiB). There is no "disable" value:
	// a module always has SOME finite cap, matching wazero's own
	// CompileModule, which has no unlimited-size mode either.
	MaxWasmModuleBytes int64
	// MaxWasmMemoryBytes bounds a WebAssembly module's own linear memory
	// growth (its memory.grow). Zero selects the 16 MiB default. Rounded UP
	// to the next whole 64 KiB page (WebAssembly's own page size) if not
	// already a multiple, and clamped to the wasm32 4 GiB ceiling (65536
	// pages) — wazero's WithMemoryLimitPages takes a page count, not a byte
	// count, and always needs a concrete finite value; there is no
	// "unlimited" sentinel to select instead.
	MaxWasmMemoryBytes int64
	// MaxResponseBytes bounds a single fetch()/XMLHttpRequest response
	// body. Zero selects the 8 MiB default. Found genuinely too small for
	// a real workload, not hypothetical: go-wasmcontainers' own ~10 MiB
	// Go-compiled WebAssembly module, fetched via instantiateStreaming,
	// was SILENTLY TRUNCATED to 8 MiB before this field existed — the old
	// hardcoded cap had no way to raise it, and (the real defect, fixed
	// the same round) the truncation itself was never surfaced as an
	// error, so the page saw what looked like a successful fetch of
	// corrupt, incomplete bytes. Raise this for a page that legitimately
	// fetches larger resources; a response that still exceeds the
	// (default or configured) cap now REJECTS the fetch with a clear
	// error naming the limit, rather than silently handing back a
	// truncated body — matching this engine's own "always bounded, never
	// silently wrong" convention (MaxWasmModuleBytes/MaxWasmMemoryBytes/
	// MaxJSHeapBytes above).
	MaxResponseBytes int64
	// MaxPerHostConcurrency bounds how many requests to any single host this
	// engine lets run at once (transport.go's perHostLimitedTransport). Zero
	// selects the 8 default (raised from round 57's 2, which this field did
	// not exist to let a caller override). Round 152 measured raising it to
	// 4 saving ~30% of tailwindcss.com's wall time, but did not ship it,
	// pending round 153's separate check that upload.wikimedia.org's own
	// 429 rate is NOT a function of this cap (so raising the GLOBAL default
	// cannot regress the one host round 57 tuned it for). Round 50 finishes
	// that: measured against the official bench corpus
	// (bench/cmd/compare, full 10-page run), raising the shipped cap=2 to 8
	// cut go.dev/blog/'s wall time from 5.52s to 3.59s (speed× vs Chrome:
	// 0.44→0.58), tailwindcss.com/'s from 4.11s to 2.91s (0.46→0.64), and
	// pkg.go.dev/net/http's from 5.50s to 3.17s (0.72→1.23, now faster than
	// Chrome) — zero 429 responses observed at either cap on any of the
	// three, confirming this was never the 429-avoidance budget round 57
	// tuned. (A same-session live re-check of en.wikipedia.org found an
	// unrelated, separately-known gap — the top-level page GET has no
	// 429-retry at all, unlike sub-resource fetches — reproducing
	// IDENTICALLY at cap=2 and cap=8 (three samples each, six total); this
	// confirms that gap, not this cap, and is tracked separately, not by
	// this field.)
	// Raise this further for a same-origin-heavy workload against a host
	// known to tolerate more; lower it back toward 1 for a host (like
	// upload.wikimedia.org) known to rate-limit on request rate rather than
	// pure simultaneity, where round 57's own measurement showed no benefit
	// past 2 anyway.
	MaxPerHostConcurrency int
	// MaxScriptBytes bounds a single external <script src> body. Zero
	// selects the 4 MiB default. Found genuinely too small for a real
	// workload, not hypothetical: react.dev's own unminified dev-mode
	// `main.js` bundle (6.2 MiB, first encountered when this engine was
	// pointed at a LOCAL Next.js dev server rather than a production
	// site) was SILENTLY TRUNCATED mid-string-literal before this field
	// existed — the truncated body then failed to even compile, with a
	// SyntaxError that named no size limit at all, nothing pointing at
	// the real cause. Raise this for a page that legitimately serves
	// larger scripts; a script that still exceeds the (default or
	// configured) cap now skips execution with a clear, logged reason
	// naming the limit (firing the element's own "error" event, the same
	// outcome a failed fetch already produces) rather than silently
	// handing goja a truncated, corrupt body — matching MaxResponseBytes'
	// own "always bounded, never silently wrong" convention above.
	MaxScriptBytes int64
	// MaxRequests bounds how many fetch()/XMLHttpRequest requests a
	// single render may issue. Zero selects the 100 default. Found
	// genuinely too small for a real workload, not hypothetical:
	// go-wasmcontainers' own page fetches ~123 ONNX models plus their own
	// inputs/outputs — several hundred requests — which the old hardcoded
	// 100 made unconditionally impossible past the first batch, with no
	// way to raise it. Matches MaxResponseBytes' own "always bounded,
	// configurable for a larger real workload" convention immediately
	// above.
	MaxRequests int
	// EnableDoneSignal installs a global function, `__webengineDone(value)`,
	// a page's own script can call to end the settle loop early, once its
	// async work is actually finished, instead of running every pass out to
	// the pass cap or the wall-clock budget (JSTimeout, unchanged either
	// way — a page that never calls it still gets exactly today's bounded
	// behaviour). False (the default) installs nothing — not even the
	// global's name exists — so a caller not using this feature sees no
	// behaviour change at all. Requested directly by go-wasmcontainers for
	// their own e2e automation lane: "a render can wait for the page to
	// post 'done', meaning async completion with a timeout" — the timeout
	// is JSTimeout, already in place; this is the "post done" half.
	EnableDoneSignal bool
	// EnableWorkerStreaming keeps the settle loop alive, after it reaches its
	// own DOM-change fixpoint, continuing to deliver Worker postMessage
	// traffic and drain timers on a REAL wall-clock cadence instead of
	// stopping the instant a pass produces no layout change — js.Worker's
	// own postMessage (engine#342) already delivers a reply synchronously
	// within one postMessage call, but a page whose Worker(s) run
	// independently and post UNSOLICITED messages over real time (a
	// container streaming stdout for minutes, not replying to a request) has
	// no other render-level moment that ever looks at them again, since
	// nothing re-enters the settle loop once the DOM stops changing.
	// False (the default): zero behaviour change, not even the extra
	// real-time polling cost, for a caller not using this. Bounded exactly
	// like every other JS execution path — the session's own JSTimeout
	// deadman — so a render with this on, but no EnableDoneSignal ever
	// firing, still terminates; pairing the two (a large JSTimeout, plus
	// EnableDoneSignal to end precisely when the page's own work is
	// actually finished) is the intended shape. Confirmed needed directly
	// by go-wasmcontainers, whose containers post unsolicited stdout/
	// stderr/exit-status/GPU-frame messages for the container's whole
	// lifetime, not as a reply to any specific postMessage call.
	EnableWorkerStreaming bool
	// ForceCrossOriginIsolated opts every render into SharedArrayBuffer/
	// Atomics exposure (and window.crossOriginIsolated reading true)
	// regardless of the actual document's own response headers — the escape
	// hatch go-wasmcontainers themselves asked for, defaulting to off, so a
	// host that builds its own Document (tests, a Fetcher with no headers to
	// check) can still exercise SAB-using pages without fabricating real
	// HTTP responses. Leave this off for anything meant to behave like a
	// real browser: Document.CrossOriginIsolated (computed from the actual
	// Cross-Origin-Opener-Policy/Cross-Origin-Embedder-Policy response
	// headers by Fetch) is the spec-accurate signal.
	ForceCrossOriginIsolated bool
	// OPFSRoot, when non-empty, enables the Origin Private File System
	// (navigator.storage.getDirectory(), File System Standard) and names the
	// real, durable, writable directory it is scoped under — one
	// SHA-256-hashed subdirectory per origin (scheme://host[:port]), so two
	// different pages fetched by the same Engine can never read or write
	// each other's OPFS tree even though they share one root. Empty (the
	// default): navigator.storage.getDirectory is not installed at all — a
	// caller not opting in gets zero behaviour change, in particular no
	// real-disk writes a page's own script could trigger, matching this
	// field's own roadmap caveat (engine#344): a headless engine fetching
	// arbitrary untrusted URLs and letting their script write to a REAL
	// directory on the host's disk is meaningfully larger attack surface
	// than anything this engine exposes to page content by default (images,
	// fetched bytes, localStorage all stay in memory and die with the
	// render) — a host opts in deliberately, the same shape as FileRoot's
	// own directory-scoped, traversal-refusing file: URL access. Every
	// child name getFileHandle/getDirectoryHandle/removeEntry is given is
	// validated before ever reaching a path join (rejects "", ".", "..",
	// and any "/", "\" or NUL byte), which is what makes traversal outside
	// the per-origin directory structurally impossible rather than merely
	// filtered.
	OPFSRoot string
	// MaxOPFSBytes bounds the total bytes a single origin's OPFS tree may
	// hold — the same "always bounded" convention as MaxWasmModuleBytes/
	// MaxWasmMemoryBytes. Zero selects the 50 MiB default; a negative value
	// disables the guard. Enforced on every FileSystemSyncAccessHandle
	// write()/truncate() that would grow a file, by comparing against the
	// origin directory's real on-disk usage (walked once, lazily, then
	// tracked incrementally) — never against an in-memory copy that could
	// drift from what is actually on disk.
	MaxOPFSBytes int64
	// EnableWebGPU installs navigator.gpu — WebGPU compute, via
	// github.com/go-macos/metal on darwin (requestAdapter() resolves null,
	// per spec, rather than rejecting, on a machine with no usable GPU, and
	// on every other platform — go-macos/metal itself cross-builds and
	// cross-runs everywhere, reporting ErrUnsupported there). False (the
	// default): navigator.gpu is not installed at all, zero behaviour
	// change, matching this engine's own established convention for every
	// other capability that grants a page access to a real host resource
	// (ForceCrossOriginIsolated's SharedArrayBuffer, OPFSRoot's real disk).
	// A page getting arbitrary compute access to the host's real GPU the
	// instant it is rendered — with no opt-in — is a comparable capability
	// grant (GPU compute cycles, driver-crash surface), confirmed by the
	// user to need the same treatment rather than defaulting on like a real
	// browser does.
	EnableWebGPU bool
	// JSLog, if non-nil, receives console.* and diagnostic lines from the script
	// pass (used for debugging; nil discards them).
	JSLog func(string)
	// Backdrop is the base colour painted under a page before its own background.
	// The zero value (transparent) selects the default white paper. A themed host
	// (e.g. a reader in dark mode) sets it to its surface colour so a page that
	// declares no background of its own — most plainly a bare image — is framed to
	// match instead of flashing white. A page that DOES declare a background still
	// paints its own over this, so normal sites are unchanged.
	Backdrop css.Color
	// MetaFallback, when true, renders a clean readable card synthesised from a
	// page's OpenGraph/meta tags (og:title/og:description/og:image, <title>) as a
	// LAST RESORT — only when the real render is empty (a JavaScript SPA the engine
	// cannot hydrate: Mastodon, X, app-shell sites). Default false: it fabricates
	// content that is not in the page's rendered DOM, so it is opt-in; a
	// link-preview / reader consumer enables it, while callers wanting a faithful
	// render (or to detect the blank SPA themselves) are unaffected. It never
	// triggers on a page that renders any real content, so normal pages are
	// byte-identical whether it is on or off.
	MetaFallback bool
	// FileRoot, when non-empty, lets a render read file: URLs — images,
	// stylesheets (and their @imports) and @font-face files — from under this
	// directory, and nowhere else: a path that leaves it through "..", or
	// through a symbolic link resolving outside it, is refused, as is a file:
	// URL naming a host other than localhost. Empty (the default) refuses every
	// file: URL, as a browser does for a page that was not given
	// --allow-file-access-from-files (marp-cli: --allow-local-files). A host
	// rendering a local document (a slide deck referencing ./images/…) sets it
	// to that document's directory and passes a file: base URL.
	FileRoot string
	// DeviceScale is the number of device pixels per CSS pixel — a browser's
	// devicePixelRatio (CSSOM View), Chrome's deviceScaleFactor, marp-cli's
	// --image-scale. The viewport given to a render stays in CSS px; the
	// returned image is viewport × DeviceScale device pixels, painted at that
	// density (text rasterised at size × DeviceScale, vector images and
	// gradients at full resolution, raster images resampled from their CSS-px
	// intrinsic size). Scripts see window.devicePixelRatio and CSS-px
	// geometry; @media width features stay in CSS px and `resolution`
	// reflects the scale. 0 or 1 (the default) renders at one device pixel per
	// CSS px, exactly as before.
	DeviceScale float64
	// PreferredColorScheme is the host's `prefers-color-scheme` answer: ""
	// (the default), "light" or "dark". Empty preserves this engine's
	// original fixed behaviour (the CSS cascade and matchMedia both act as
	// if the host prefers dark). It drives the `prefers-color-scheme` media
	// feature, which of an author's own light-dark() branches and CSS
	// system colours (Canvas, LinkText, ...) resolve, and which scheme
	// `color-scheme: light dark` elements use.
	PreferredColorScheme string
	// FontFaces are typefaces the host provides to every render, as a
	// browser's installed fonts: text whose font-family names one of these
	// families is set in it without the page declaring an @font-face. A
	// family the page does declare a face for keeps the page's. Only
	// Family, Weight, Italic and Data (SFNT, WOFF or WOFF2 bytes) are read;
	// a face that does not parse is skipped. The files are parsed once and
	// the parsed fonts reused across renders, which makes this far cheaper
	// than inlining the same fonts into every page as data: URIs — a host
	// rendering many pages in one typeface (a slide deck, page by page)
	// otherwise pays for decoding and parsing them on each.
	FontFaces []LoadedFontFace

	// Adjust, when non-nil, runs once the document is laid out, where its
	// scripts run (after them, when JavaScript runs): native Go doing what a
	// host would otherwise need a JavaScript engine for — go-slides fits
	// Marp's headings to their slide this way. It reads the layout through
	// g, as a script reads it through CSSOM View, and may change the DOM
	// (dom.Node.SetStyleProperty, as el.style.prop = … does); the render then
	// settles as it does after scripts, re-laid out when the DOM changed.
	// It runs whether or not DisableJS is set, and with the webengine_nojs
	// build tag.
	Adjust func(ctx context.Context, root *dom.Node, g *Geometry)
}

// New returns an Engine with a browser-like HTTP client (Chrome TLS
// fingerprint, cookie jar, redirect following).
func New() *Engine {
	e := &Engine{
		UserAgent: defaultUserAgent,
		MaxImages: 40,
		// 400 comfortably covers icon-dense design systems (Material, Primer,
		// Font Awesome pages carry well under a few hundred distinct icons in the
		// initial DOM) while still bounding a pathological page — each vector
		// rasterisation is bounded work, so 400 caps runaway cost.
		MaxVectorImages: 400,
		// A real recursive render per iframe is far costlier than a raster
		// image; 4 comfortably covers a page with a few embedded widgets
		// (a video, an ad unit, a payment form) without letting a page full
		// of ad iframes multiply render cost unboundedly.
		MaxIframes: 4,
		// A normal page's whole render stays well under a few hundred MB; 768MB of
		// growth during the script stage means a runaway module bundle, so cut it
		// off there and keep the good pre-script layout.
		MaxJSHeapBytes: 768 << 20,
	}
	// Built after e so the client can resolve Engine.MaxPerHostConcurrency
	// (and any other Engine-held HTTP setting) at request time rather than
	// capturing a value from before the caller ever gets to set one — New()
	// returns e with its zero-selects-default fields still unset, and a
	// caller sets them on the returned *Engine afterward.
	e.Client = newHTTPClient(e)
	return e
}

// Fetch retrieves and parses url into a Document.
func (e *Engine) Fetch(ctx context.Context, rawurl string) (*Document, error) {
	body, finalURL, ctype, coi, err := e.get(ctx, rawurl)
	if err != nil {
		return nil, err
	}
	coi = coi || e.ForceCrossOriginIsolated
	// Standalone-image response: the URL is a bare raster image (image/png,
	// image/jpeg, …), not an HTML page. There is no markup to parse — feeding the
	// image bytes to the HTML parser produces a garbage/empty DOM — so synthesise
	// a document that displays the image at the full viewport width, matching how
	// a browser presents a direct image link. SVG is excluded: a fetched SVG
	// document already renders through the inline-<svg> path. This runs before the
	// HTML parse and is shared by every entry point (Render, RenderProgressive,
	// Screenshot), so all of them get the image document.
	if mediaType, ok, _ := imageContentType(ctype); ok {
		title := imageDocTitle(finalURL)
		src := imageDocumentHTML(mediaType, body, finalURL, title)
		root, perr := dom.Parse(src)
		if perr != nil {
			return nil, perr
		}
		return &Document{URL: finalURL, Title: dom.Title(root), Root: root, HTML: src, CrossOriginIsolated: coi}, nil
	}
	utf8, err := decodeCharset(body, ctype)
	if err != nil {
		utf8 = body // fall back to raw bytes on decode failure
	}
	root, err := dom.Parse(string(utf8))
	if err != nil {
		return nil, err
	}
	return &Document{
		URL:                 finalURL,
		Title:               dom.Title(root),
		Root:                root,
		HTML:                string(utf8),
		CrossOriginIsolated: coi,
	}, nil
}

// maxPageBytes bounds a page's body.
const maxPageBytes = 32 << 20

// get fetches a page or a style sheet: body, final URL, content type, and
// whether the response was cross-origin-isolated, through Fetcher when the
// host set one, else the HTTP client (httpGet). A Fetcher carries no headers
// at all, so it always reports false — Engine.ForceCrossOriginIsolated is
// the escape hatch for a host using one that still wants SAB exposed.
func (e *Engine) get(ctx context.Context, rawurl string) ([]byte, string, string, bool, error) {
	if e.Fetcher != nil {
		body, ctype, err := e.Fetcher(ctx, rawurl)
		if err != nil {
			return nil, "", "", false, err
		}
		return capBytes(body, maxPageBytes), rawurl, ctype, false, nil
	}
	return e.httpGet(ctx, rawurl)
}

// fetchBytes fetches one sub-resource (an image, a font) of at most limit
// bytes, through Fetcher when the host set one, else the HTTP client
// (httpBytes). ok is false when it could not be had.
func (e *Engine) fetchBytes(ctx context.Context, abs string, limit int64) ([]byte, bool) {
	if e.Fetcher != nil {
		body, _, err := e.Fetcher(ctx, abs)
		if err != nil {
			return nil, false
		}
		return capBytes(body, limit), true
	}
	return e.httpBytes(ctx, abs, limit)
}

// capBytes is b cut at limit bytes, as the client's bounded read is.
func capBytes(b []byte, limit int64) []byte {
	if int64(len(b)) > limit {
		return b[:limit]
	}
	return b
}

// decodeCharset converts body to UTF-8, honouring the Content-Type charset and
// any <meta charset> sniffed from the prefix.
func decodeCharset(body []byte, contentType string) ([]byte, error) {
	r, err := charset.NewReader(bytes.NewReader(body), contentType)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

// Render fetches url and renders it into an image at the given viewport width
// (the height is grown to fit the full page, at least the viewport height).
func (e *Engine) Render(ctx context.Context, rawurl string, viewport image.Rectangle) (*image.RGBA, *RenderInfo, error) {
	doc, err := e.Fetch(ctx, rawurl)
	if err != nil {
		return nil, nil, err
	}
	return e.RenderDocument(ctx, doc, viewport)
}

// RenderDocument renders an already-fetched Document. It is the offline entry
// point used by fixtures and tests (image sub-resources are still fetched from
// the network if their src is absolute/resolvable).
func (e *Engine) RenderDocument(ctx context.Context, doc *Document, viewport image.Rectangle) (*image.RGBA, *RenderInfo, error) {
	fonts := paint.NewFonts()
	vpW, vpH := viewportSize(viewport)
	rp := e.renderCore(ctx, doc, vpW, vpH, fonts)
	img := e.newCanvas(doc, rp, viewport, vpW)
	paint.PaintFull(img, rp.box, fonts, rp.imgs, rp.bgImgs)
	return img, renderInfo(doc, rp), nil
}

// viewportSize resolves the render width/height, applying the 1024×768 defaults
// for a non-positive extent (a common "auto-height" caller passes Dy()==0).
func viewportSize(viewport image.Rectangle) (vpW, vpH int) {
	vpW, vpH = viewport.Dx(), viewport.Dy()
	if vpW <= 0 {
		vpW = 1024
	}
	if vpH <= 0 {
		vpH = 768
	}
	return vpW, vpH
}

// renderCore runs the shared cascade → JavaScript settle → layout pipeline for
// doc at the given viewport, returning the settled render pass. It is used by
// both RenderDocument and RenderDocumentWithLinks so the painted image and the
// anchor hit-map always describe the exact same JS-settled DOM and geometry. On
// return doc.Title reflects any document.title a script set.
func (e *Engine) renderCore(ctx context.Context, doc *Document, vpW, vpH int, fonts *paint.Fonts) *renderPass {
	rp, sess, stopHeap := e.renderCoreStaged(ctx, doc, vpW, vpH, fonts, nil)
	stopHeap()
	if sess != nil {
		sess.Close()
	}
	return rp
}

// renderCoreStaged is renderCore with an optional per-stage hook that drives
// progressive rendering. onStage (when non-nil) is called with "initial" for the
// text-first frame (styled layout BEFORE any image is fetched), then "images"
// once the images are loaded and re-laid-out, then "settle" after each settle
// pass that changed the geometry; the caller emits the "final" frame from the
// returned pass. onStage==nil reproduces the original batch pipeline exactly (a
// single images-then-layout pass, no wasted pre-image layout), so RenderDocument
// / RenderDocumentWithLinks are byte-identical to before.
//
// The returned Session is nil when DisableJS is set (settle never ran) and
// otherwise LIVE — the caller decides whether to close it immediately (every
// existing caller does, preserving today's one-shot-render behavior) or keep
// it open across later interactions (Engine.Open, interactive.go). The
// returned func releases the heap-watchdog goroutine that guarded the settle
// stage (a no-op when DisableJS); call it at the same point the Session is
// closed — see the doc comment on settle for why it must not be called
// early on a Session kept alive past this function's return.
func (e *Engine) renderCoreStaged(ctx context.Context, doc *Document, vpW, vpH int, fonts *paint.Fonts, onStage func(stage string, rp *renderPass)) (*renderPass, *jsSession, func()) {
	// A page's images are loaded once here and again after every settle pass
	// that mutates the DOM (a script may add/swap images), each time re-fetching
	// unconditionally — e.ImageCache is opt-in and nil by default, so without
	// this a page whose script re-triggers a load (observed live: caniuse.com
	// re-fetched 3 images a second time within the SAME render) pays a second
	// network round trip for bytes it already has. This ephemeral cache is
	// scoped to just this one render (created fresh per call, never a field on
	// Engine, which is shared/concurrent across renders) and sits in front of
	// e.ImageCache, so cross-render behaviour (nil = fetch every render) is
	// unchanged — only a redundant fetch WITHIN one render is eliminated. ctx
	// carries it because it already threads unchanged through every image-
	// fetching call below, including the settle loop and the meta-fallback
	// path, without a signature change at each of those call sites.
	ctx = withImgByteCache(ctx, newImgByteCache())

	// Set the JS-enabled signal (client-nojs → client-js on <html>) BEFORE the
	// initial cascade so the first layout — the geometry scripts read back — is
	// already the JS-enabled one. DisableJS leaves the no-JS fallback in place.
	if !e.DisableJS {
		markJSEnabled(doc.Root)
	}

	// Initial pass: fetch <link rel="stylesheet"> sheets (the dominant fidelity
	// factor for real sites) and cascade at the render width (so @media width
	// queries and external theme/layout rules resolve).
	rp := &renderPass{}
	rp.sheets = e.fetchExternalSheets(ctx, doc, float64(vpW))
	// The document's own typefaces, before anything is measured: a face
	// registered after layout would be drawn at metrics the line was not
	// built for. A rule whose file cannot be fetched or decoded simply
	// leaves the bundled family in place (see LoadFontFaces). The document's
	// own <style> elements count too: a self-contained document (a slide deck
	// exported to render offline) declares its faces there, as data: URIs.
	fontSheets := append(rp.sheets[:len(rp.sheets):len(rp.sheets)], css.InlineStyleText(doc.Root))
	RegisterFontFaces(fonts, e.LoadFontFaces(ctx, doc, fontSheets, e.media(vpW)))
	registerHostFaces(fonts, e.FontFaces)
	rp.sm = e.cascade(doc.Root, vpW, rp.sheets, nil, fonts)

	// TEXT-FIRST progressive frame (progressive path ONLY): lay out and emit the
	// fully-styled page BEFORE the slow, network-bound image fetch. Images reserve
	// their boxes from width/height attributes or CSS sizes (layout's imageSize
	// falls back to those on an imgSize miss), so the text geometry is already
	// sane; the image regions paint as page background until the refinement frame.
	// This is the big perceived-latency win — sequential image fetch no longer
	// gates the first styled paint. The batch path (onStage==nil) skips this so it
	// does exactly one layout, keeping its output byte-identical to before.
	if onStage != nil {
		rp.box, rp.height = e.layoutDoc(doc.Root, rp.sm, vpW, vpH, fonts, nil)
		onStage("initial", rp)
	}

	// Load images + background images (bounded, fetched concurrently) and lay out
	// with the real intrinsic sizes. This is the geometry the page's scripts see
	// through getBoundingClientRect / offset* / getComputedStyle, so it runs
	// BEFORE the JS settle loop in both paths.
	e.loadAllImages(ctx, doc, rp, e.deviceW(vpW))

	start := time.Now()
	rp.box, rp.height = e.layoutDoc(doc.Root, rp.sm, vpW, vpH, fonts, rp.imgSize)
	// Resolve @container queries against real geometry: rp.sm above necessarily
	// had every @container rule inactive (CascadeVW passes no container sizes),
	// so re-cascade/re-layout to a bounded fixpoint now that a real layout
	// exists to measure query containers from. A page with no container-type
	// anywhere returns immediately after one cheap BuildIndex walk. This runs
	// BEFORE the JS settle loop (like the image load above) so a script reading
	// geometry back already sees the container-query-resolved layout.
	rp.sm, rp.box, rp.height = e.layoutWithContainers(doc.Root, rp.sheets, vpW, vpH, fonts, rp.imgSize, rp.sm, rp.box, rp.height)
	initialLayout := time.Since(start)

	// Refinement frame: the same styled page WITH images placed. The caller dedups
	// it against the text-first frame by geomSig, so a page whose image intrinsic
	// sizes moved nothing (or a page with no images) yields just initial+final.
	if onStage != nil {
		onStage("images", rp)
	}

	// Settle-then-render: run scripts against the real geometry, let them mutate
	// the DOM / inject <script>/<style>, and iterate cascade→layout to a bounded
	// fixpoint. A script error never aborts the render; the pass is bounded by a
	// wall-clock budget and a pass cap, so it can never hang. A heap watchdog
	// additionally cancels the whole stage (aborting a runaway module bundle or
	// script) once memory balloons past MaxJSHeapBytes, so a page like GitHub's
	// huge module graph falls back to its already-good pre-script layout instead
	// of driving the process toward OOM.
	// stopHeap releases the heap watchdog goroutine (and cancels sctx, which the
	// live Session's execute() loop watches to interrupt a runaway script). It is
	// returned rather than called here: a one-shot caller (renderCore,
	// buildProgressive) calls it right away, same as before; Engine.Open keeps
	// it uncalled until the caller is done interacting with the page (calling it
	// early would cancel sctx and permanently poison every later script run on
	// this same live Session — see js ctx-cancel handling in js/js.go).
	var sess *jsSession
	stopHeap := func() {}
	if !e.DisableJS {
		var sctx context.Context
		sctx, stopHeap = e.heapGuardedContext(ctx)
		sess = e.settle(sctx, doc, vpW, vpH, fonts, rp, initialLayout, onStage)
	}
	// A host's native adjustment runs where (and after) the scripts do, and
	// settles the same way (see Adjust).
	if e.Adjust != nil {
		e.adjust(ctx, doc, vpW, vpH, fonts, rp, initialLayout, onStage)
	}

	// A script may have set document.title; re-derive it so RenderInfo reports the
	// post-script title (matching what a browser tab would show).
	doc.Title = dom.Title(doc.Root)

	// A registered ServiceWorker's "fetch" handler may have injected
	// Cross-Origin-Opener-Policy/Cross-Origin-Embedder-Policy headers on a
	// location.reload() it intercepted (the coi-serviceworker polyfill
	// pattern) — fold that back onto the document the same way doc.Title is
	// re-derived above. Never clears an already-true value set from the real
	// response headers.
	if sess != nil {
		doc.CrossOriginIsolated = doc.CrossOriginIsolated || sess.CrossOriginIsolated()
	}

	// Last-resort meta/OG fallback: an un-hydratable SPA lays out to nothing
	// (no visible text or images). Rather than return a blank page, synthesise a
	// readable card from the page's OpenGraph/meta tags and render THAT instead.
	// Only replaces a genuinely empty render, so a page that rendered any real
	// content is untouched. Applied after settle, so the batch render and the
	// progressive "final" frame both carry the card (the pre-settle "initial"
	// frame still reflects the raw page).
	if e.MetaFallback && renderedEmpty(rp.box, rp.height) {
		if fb := e.buildMetaFallback(ctx, doc, vpW, fonts); fb != nil {
			rp = fb
		}
	}
	refreshCanvasImages(doc.Root, rp.imgSize, rp.imgs)
	e.refreshIframeImages(ctx, doc.Root, rp.imgSize, rp.imgs)
	return rp, sess, stopHeap
}

// heapGuardedContext derives a context from parent that is cancelled once the
// process heap grows by more than MaxJSHeapBytes from the moment of the call — a
// runaway-memory backstop for the JavaScript settle stage (script execution and
// the esbuild module bundle). The returned stop function must be called to
// release the watchdog; it also cancels the derived context. A negative
// MaxJSHeapBytes disables the guard (the returned context is a plain cancel
// child); zero selects the 768MB default.
func (e *Engine) heapGuardedContext(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	limit := e.MaxJSHeapBytes
	if limit == 0 {
		limit = 768 << 20
	}
	if limit < 0 {
		return ctx, cancel // guard disabled
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	ceiling := ms.HeapAlloc + uint64(limit)
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(150 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				if m.HeapAlloc > ceiling {
					// Logged, not silent: a render that "completes" with no
					// error after this fires looks identical to one that
					// finished normally — go-wasmcontainers lost three
					// rounds to exactly that ambiguity (ctx.Err() nil on
					// their own side, since this cancels a context derived
					// here, never the caller's own) before the real cause
					// was traced back to this guard tripping.
					e.jslog(fmt.Sprintf("heap guard: HeapAlloc %d > start+MaxJSHeapBytes %d: render cancelled", m.HeapAlloc, ceiling))
					cancel() // heap ballooned: abort the settle stage
					return
				}
			}
		}
	}()
	return ctx, func() {
		close(done)
		cancel()
	}
}

// maxCanvasPixels bounds the output image's total pixel count (width ×
// height). image.NewRGBA allocates and zero-fills every byte up front —
// confirmed NOT the sparse, cheap-until-painted allocation it might look
// like: a canvas this large, built from nothing more than a script growing
// a page's content height via ordinary DOM calls (round 172's own finding —
// `root.appendChild(root.cloneNode(true))` in a 25-iteration loop; no
// pathologically large string or recursion depth needed at all), measured
// at ~20GB of REAL resident memory in under 10 seconds, not virtual/sparse.
// The tallest page in this engine's own 500-page bench corpus is Wikipedia
// at 1024×28,562 (~29M pixels); 200 megapixels is generous against that by
// 7×, bounding worst case to ~800MB (4 bytes/pixel) rather than tens of GB.
const maxCanvasPixels = 200_000_000

// newCanvas allocates the output image, fills the white base and paints the page
// backdrop (body/html background) over the whole viewport, matching a browser.
// The height is grown to the laid-out content, at least the viewport height,
// clamped to a minimum of one pixel and a maximum set by maxCanvasPixels (a
// page whose real content is taller than that gets a TRUNCATED render rather
// than an unbounded allocation — no corpus page measured anywhere near this
// limit, so no legitimate page should ever visibly hit it).
func (e *Engine) newCanvas(doc *Document, rp *renderPass, viewport image.Rectangle, vpW int) *image.RGBA {
	// viewport and vpW are CSS px; the canvas, like rp.height and every box,
	// is in device px (Engine.DeviceScale).
	vpW = e.deviceW(vpW)
	canvasH := e.deviceW(viewport.Dy())
	if int(rp.height) > canvasH {
		canvasH = int(rp.height)
	}
	if canvasH <= 0 {
		canvasH = 1
	}
	if vpW > 0 && int64(vpW)*int64(canvasH) > maxCanvasPixels {
		canvasH = int(maxCanvasPixels / int64(vpW))
		if canvasH <= 0 {
			canvasH = 1
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, vpW, canvasH))
	// Base paper: the configured Backdrop when opaque, else white.
	if e.Backdrop.A > 0 {
		fillColor(img, e.Backdrop)
	} else {
		fillWhite(img)
	}
	if bg, ok := pageBackground(doc.Root, rp.sm); ok {
		fillColor(img, bg)
	}
	return img
}

// renderInfo builds the RenderInfo for a completed render pass.
func renderInfo(doc *Document, rp *renderPass) *RenderInfo {
	return &RenderInfo{
		Title:         doc.Title,
		URL:           doc.URL,
		ContentHeight: int(rp.height),
	}
}

// RenderHTML renders an HTML string (with baseURL used to resolve relative
// image sources) into an image at the given viewport. It is the offline entry
// point for local fixtures and demos, running the same cascade/layout/paint
// pipeline as Render but without fetching the page itself.
func (e *Engine) RenderHTML(ctx context.Context, htmlSrc, baseURL string, viewport image.Rectangle) (*image.RGBA, *RenderInfo, error) {
	root, err := dom.Parse(htmlSrc)
	if err != nil {
		return nil, nil, err
	}
	doc := &Document{URL: baseURL, Title: dom.Title(root), Root: root, HTML: htmlSrc}
	return e.RenderDocument(ctx, doc, viewport)
}

// Screenshot renders url and encodes the result as PNG.
func (e *Engine) Screenshot(ctx context.Context, rawurl string, viewport image.Rectangle) ([]byte, error) {
	img, _, err := e.Render(ctx, rawurl, viewport)
	if err != nil {
		return nil, err
	}
	return EncodePNG(img)
}

// EncodePNG encodes an image as PNG bytes.
func EncodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func fillWhite(img *image.RGBA) {
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i+0] = 255
		img.Pix[i+1] = 255
		img.Pix[i+2] = 255
		img.Pix[i+3] = 255
	}
}

func fillColor(img *image.RGBA, c css.Color) {
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i+0] = c.R
		img.Pix[i+1] = c.G
		img.Pix[i+2] = c.B
		img.Pix[i+3] = 255
	}
}

// pageBackground returns the opaque backdrop colour to paint under the whole
// viewport: the body's background-color if set, else the html element's.
func pageBackground(root *dom.Node, sm css.StyleMap) (css.Color, bool) {
	for _, tag := range []string{"body", "html"} {
		if el := dom.Find(root, tag); el != nil {
			if st := sm[el]; st != nil && st.Background.A > 0 {
				return st.Background, true
			}
		}
	}
	return css.Color{}, false
}

// External-stylesheet fetch limits (safety: bounded work per page).
const (
	// maxExternalSheets was 20 until a live render of github.com/golang/go
	// showed exactly why that undercounts a real modern site: it ships 38
	// separate <link rel=stylesheet> tags (per-component CSS modules plus
	// several mutually-exclusive colour-scheme variants), and the ONE sheet
	// holding its header's hide/sr-only rules (visibility, clip-path,
	// position:fixed for its mega-menu dropdowns) happened to be 38th —
	// dropped past the old cap, so that markup rendered fully unstyled and
	// visible: the raw text of every dropdown menu, all concatenated at the
	// top of the page. The cap is not "how many sheets can a page have" (a
	// browser has no such limit) but "how much network/memory work is this
	// engine willing to do per render" — 64 comfortably covers a
	// component-styled site like this one while still bounding a
	// pathological page's fetch fan-out.
	maxExternalSheets    = 64
	maxSheetBytes        = 4 << 20 // 4 MB per sheet
	maxImportDepth       = 2       // @import nesting levels honoured
	externalSheetTimeout = 10 * time.Second
)

// fetchExternalSheets resolves and fetches every applicable
// <link rel="stylesheet"> for doc, plus their leading @import chains, returning
// the sheet texts in cascade order (imports before importer, links in document
// order). Only http/https absolute URLs are fetched; failures degrade
// gracefully (that sheet is skipped, the page still renders). vw is used to
// drop media-query-excluded links (e.g. print-only).
func (e *Engine) fetchExternalSheets(ctx context.Context, doc *Document, vw float64) []string {
	return e.loadStylesheets(ctx, doc, css.Media{Width: vw})
}

// loadStylesheets is fetchExternalSheets against a css.Media: under print,
// a <link media="print"> and a print-only @import are fetched and the
// screen-only ones skipped. Exported as LoadStylesheets.
func (e *Engine) loadStylesheets(ctx context.Context, doc *Document, m css.Media) []string {
	links := css.StylesheetLinks(doc.Root)
	if len(links) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, externalSheetTimeout)
	defer cancel()

	// Prefetch the applicable top-level sheet bodies CONCURRENTLY into a cache to
	// cut time-to-first-styled-paint (the initial progressive frame waits on this
	// fetch). This does NOT change the cascade: the sequential walk below still
	// applies sheets and their @imports in document order — it just reads bodies
	// the concurrent prefetch already retrieved. Deterministic: goroutines write
	// only their own result slot; the cache map is populated single-threaded.
	cache := map[string]sheetResult{}
	var pre []string
	seenPre := map[string]bool{}
	for _, ln := range links {
		if len(pre) >= maxExternalSheets {
			break
		}
		if !css.MediaAppliesTo(ln.Media, m) {
			continue
		}
		if abs, ok := resolveURL(doc.URL, ln.Href); ok && !seenPre[abs] {
			seenPre[abs] = true
			pre = append(pre, abs)
		}
	}
	e.prefetchSheets(ctx, pre, cache)

	seen := map[string]bool{}
	var out []string
	for _, ln := range links {
		if len(out) >= maxExternalSheets {
			break
		}
		if !css.MediaAppliesTo(ln.Media, m) {
			continue
		}
		abs, ok := resolveURL(doc.URL, ln.Href)
		if !ok {
			continue
		}
		out = e.appendSheet(ctx, abs, m, seen, out, 0, cache)
	}
	return out
}

// sheetResult is a fetched stylesheet body and whether the fetch succeeded.
type sheetResult struct {
	text string
	ok   bool
}

// prefetchSheets fetches urls concurrently, storing each result in cache keyed
// by URL. Each goroutine writes only its own slot, and the cache map is filled
// single-threaded after the fetches join, so the result is race-free and
// independent of completion order.
func (e *Engine) prefetchSheets(ctx context.Context, urls []string, cache map[string]sheetResult) {
	if len(urls) == 1 {
		t, ok := e.fetchSheetNet(ctx, urls[0])
		cache[urls[0]] = sheetResult{t, ok}
		return
	}
	res := make([]sheetResult, len(urls))
	var wg sync.WaitGroup
	for i, u := range urls {
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			t, ok := e.fetchSheetNet(ctx, u)
			res[i] = sheetResult{t, ok}
		}(i, u)
	}
	wg.Wait()
	for i, u := range urls {
		cache[u] = res[i]
	}
}

// appendSheet fetches the sheet at absURL (if not already seen and within
// limits), recursively prepends its leading @import targets, then appends the
// sheet's own text. It returns the possibly-extended out slice.
func (e *Engine) appendSheet(ctx context.Context, absURL string, m css.Media, seen map[string]bool, out []string, depth int, cache map[string]sheetResult) []string {
	if depth > maxImportDepth || len(out) >= maxExternalSheets || seen[absURL] {
		return out
	}
	seen[absURL] = true
	text, ok := e.fetchSheet(ctx, absURL, cache)
	if !ok {
		return out
	}
	// @imports load (and thus cascade) before the importing sheet's own rules.
	imports, medias := css.ImportURLs(text)
	for i, imp := range imports {
		if !css.MediaAppliesTo(medias[i], m) {
			continue
		}
		if abs, ok := resolveURL(absURL, imp); ok {
			out = e.appendSheet(ctx, abs, m, seen, out, depth+1, cache)
		}
	}
	return append(out, text)
}

// fetchSheet returns a stylesheet body, preferring a value the concurrent
// prefetch already placed in cache and falling back to a direct network fetch
// (for @import targets, which are not prefetched).
func (e *Engine) fetchSheet(ctx context.Context, absURL string, cache map[string]sheetResult) (string, bool) {
	if r, ok := cache[absURL]; ok {
		return r.text, r.ok
	}
	return e.fetchSheetNet(ctx, absURL)
}

// fetchSheetNet performs the actual network fetch of a stylesheet body,
// bounded by maxSheetBytes. Non-2xx or oversized/undecodable responses report
// false.
func (e *Engine) fetchSheetNet(ctx context.Context, absURL string) (string, bool) {
	var body []byte
	var ctype string
	if isFileURL(absURL) {
		// Only under Engine.FileRoot; no Content-Type, so the charset comes
		// from @charset / BOM sniffing alone.
		b, ok := e.readFileURL(absURL, maxSheetBytes)
		if !ok {
			return "", false
		}
		body, ctype = b, "text/css"
	} else {
		if !strings.HasPrefix(absURL, "http://") && !strings.HasPrefix(absURL, "https://") {
			return "", false
		}
		b, _, ct, _, err := e.get(ctx, absURL)
		if err != nil {
			return "", false
		}
		body, ctype = b, ct
	}
	if len(body) > maxSheetBytes {
		body = body[:maxSheetBytes]
	}
	utf8, err := decodeCharset(body, ctype)
	if err != nil {
		utf8 = body
	}
	return string(utf8), true
}

// resolveURL resolves ref against the document base URL.
func resolveURL(base, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", false
	}
	b, err := url.Parse(base)
	if err != nil {
		return "", false
	}
	r, err := url.Parse(ref)
	if err != nil {
		return "", false
	}
	return b.ResolveReference(r).String(), true
}

// Package-level convenience wrappers using a fresh default Engine.

// Render renders url with a default engine.
func Render(ctx context.Context, rawurl string, viewport image.Rectangle) (*image.RGBA, *RenderInfo, error) {
	return New().Render(ctx, rawurl, viewport)
}

// Screenshot renders url with a default engine and returns PNG bytes.
func Screenshot(ctx context.Context, rawurl string, viewport image.Rectangle) ([]byte, error) {
	return New().Screenshot(ctx, rawurl, viewport)
}
