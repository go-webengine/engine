// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"github.com/dop251/goja"

	"github.com/go-webengine/engine/dom"
)

// resizeObserverReg is one live `new ResizeObserver(cb)` instance.
//
// Why this exists: the official DSH frontend publishes layout-derived CSS
// custom properties from JS and re-publishes them on resize. Its
// ConversationWidthControls.publishWidths() sets
// `--dsh-conversation-column-width` from `container.offsetWidth` once, then
// re-runs it inside a `ResizeObserver` callback — so with an inert
// ResizeObserver the variable is frozen at its FIRST value forever. Measured
// live (task-211): after collapsing the sidebar, centerCol grows 900 -> 1180
// but the published variable stays 900, the hero's
// `width:min(calc(var(--dsh-composer-card-max-width) + 2*var(--dsh-composer-
// side-clearance)),100%)` chain collapses onto its clamp() floor, and the
// composer card renders 712px instead of the official 787.19px.
// 14 packaged plugins instantiate `new ResizeObserver` 23 times in total.
//
// Scope, stated honestly: this honours the common subset — observe(el) /
// unobserve(el) / disconnect(), a contentRect/ contentBoxSize matching the
// element's PADDING box, and a callback delivered as a drained job (the same
// bounded-event-loop substitute drainTimers gives MutationObserver). Entries
// are reported only when the observed rect actually CHANGED since the last
// delivery, which is the spec's own "gather a resize observation" filter.
type resizeObserverReg struct {
	entries []*resizeObservation
	cb      goja.Callable
	self    *goja.Object
	// pending holds the observations whose size changed since the last
	// delivery; scheduled collapses repeated changes into one callback.
	pending   []*resizeObservation
	scheduled bool
}

// resizeObservation is one observed element plus the size it last reported.
type resizeObservation struct {
	target *dom.Node
	w, h   float64 // last delivered size; -1 means "never delivered"
}

// installResizeObserver wires a real ResizeObserver constructor onto g,
// replacing the inert shared stub installConstructors used for it.
func (b *binder) installResizeObserver(g *goja.Object) {
	g.Set("ResizeObserver", func(call goja.ConstructorCall) *goja.Object {
		cb, _ := goja.AssertFunction(call.Argument(0))
		reg := &resizeObserverReg{cb: cb}
		o := b.vm.NewObject()
		reg.self = o

		o.Set("observe", func(fc goja.FunctionCall) goja.Value {
			target := b.node(fc.Argument(0))
			if target == nil {
				return goja.Undefined()
			}
			for _, e := range reg.entries {
				if e.target == target {
					return goja.Undefined() // already observed: no-op per spec
				}
			}
			reg.entries = append(reg.entries, &resizeObservation{target: target, w: -1, h: -1})
			b.resizeObservers = append(b.resizeObservers, reg)
			// An initial observation is delivered on the next flush even
			// without a change (the spec's "initial" observation), which is
			// what lets a page publish its FIRST measurement through the
			// observer rather than only on later changes.
			reg.pending = append(reg.pending, reg.entries[len(reg.entries)-1])
			b.scheduleResizeCallback(reg)
			return goja.Undefined()
		})
		o.Set("unobserve", func(fc goja.FunctionCall) goja.Value {
			target := b.node(fc.Argument(0))
			for i, e := range reg.entries {
				if e.target == target {
					reg.entries = append(reg.entries[:i], reg.entries[i+1:]...)
					break
				}
			}
			if len(reg.entries) == 0 {
				b.dropResizeObserver(reg)
			}
			return goja.Undefined()
		})
		o.Set("disconnect", func(goja.FunctionCall) goja.Value {
			reg.entries = nil
			reg.pending = nil
			b.dropResizeObserver(reg)
			return goja.Undefined()
		})
		o.Set("takeRecords", func(goja.FunctionCall) goja.Value {
			recs := reg.pending
			reg.pending = nil
			return b.resizeEntryArray(recs)
		})
		return o
	})
}

// dropResizeObserver unregisters reg once it observes nothing.
func (b *binder) dropResizeObserver(reg *resizeObserverReg) {
	for i := len(b.resizeObservers) - 1; i >= 0; i-- {
		if b.resizeObservers[i] != reg {
			continue
		}
		b.resizeObservers = append(b.resizeObservers[:i], b.resizeObservers[i+1:]...)
		return
	}
}

// scheduleResizeCallback queues reg's callback as a drained job, batching every
// observation gathered before it runs into one invocation — the same shape
// scheduleObserverCallback gives MutationObserver.
func (b *binder) scheduleResizeCallback(reg *resizeObserverReg) {
	if reg.scheduled {
		return
	}
	reg.scheduled = true
	b.jobs = append(b.jobs, timerJob{fn: b.wrapJob(func() {
		reg.scheduled = false
		entries := reg.pending
		reg.pending = nil
		if len(entries) == 0 || reg.cb == nil {
			return
		}
		b.callSafely(reg.cb, goja.Undefined(), b.resizeEntryArray(entries), reg.self)
	})})
}

// paddingBoxSize returns n's used padding-box size in CSS px, the box a
// ResizeObserver reports as contentRect (this engine draws no scrollbars, so
// the padding box and the content box coincide — see BoxMetrics).
func (b *binder) paddingBoxSize(n *dom.Node) (float64, float64) {
	if bm, ok := b.metrics.(BoxMetrics); ok {
		b.refreshLayout()
		if w, h, ok := bm.ClientSize(n); ok {
			return w, h
		}
		return 0, 0
	}
	_, _, w, h, ok := b.rectOf(n)
	if !ok {
		return 0, 0
	}
	return w, h
}

// resizeEntryArray builds the JS array of ResizeObserverEntry objects for one
// callback invocation, recording each observation's current size as its new
// baseline.
func (b *binder) resizeEntryArray(obs []*resizeObservation) goja.Value {
	vals := make([]interface{}, 0, len(obs))
	for _, o := range obs {
		w, h := b.paddingBoxSize(o.target)
		o.w, o.h = w, h
		vals = append(vals, b.newResizeEntry(o.target, w, h))
	}
	return b.vm.NewArray(vals...)
}

// newResizeEntry builds one ResizeObserverEntry: target plus a contentRect and
// contentBoxSize describing the element's padding box (this engine draws no
// scrollbars, so the padding box IS the content box — see BoxMetrics).
func (b *binder) newResizeEntry(target *dom.Node, w, h float64) goja.Value {
	o := b.vm.NewObject()
	if w2, _ := b.wrap(target).(*goja.Object); w2 != nil {
		o.Set("target", w2)
	}
	rect := b.vm.NewObject()
	rect.Set("width", b.vm.ToValue(w))
	rect.Set("height", b.vm.ToValue(h))
	rect.Set("inlineSize", b.vm.ToValue(w))
	rect.Set("blockSize", b.vm.ToValue(h))
	o.Set("contentRect", rect)
	var box goja.Value = b.vm.NewObject()
	if bo, ok := box.(*goja.Object); ok {
		bo.Set("inlineSize", b.vm.ToValue(w))
		bo.Set("blockSize", b.vm.ToValue(h))
	}
	o.Set("contentBoxSize", b.vm.NewArray(box))
	o.Set("borderBoxSize", b.vm.NewArray(box))
	return o
}

// notifyResizeObservers re-measures every observed element and schedules the
// callbacks of those whose size actually changed. Called once per layout
// pass (Session.SetMetrics), which is the only point where used geometry is
// fresh — the same seam a browser's own resize step hooks.
func (b *binder) notifyResizeObservers() {
	if len(b.resizeObservers) == 0 {
		return
	}
	for _, reg := range b.resizeObservers {
		for _, e := range reg.entries {
			w, h := b.paddingBoxSize(e.target)
			if e.w == w && e.h == h {
				continue
			}
			reg.pending = append(reg.pending, e)
			b.scheduleResizeCallback(reg)
		}
	}
}
