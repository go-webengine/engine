// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"flag"
	"fmt"
	"time"

	"github.com/go-webengine/engine"
)

// maxMiB is the largest size a -max-*-mib flag accepts: 1 TiB, far below where
// the conversion to bytes would overflow an int64.
const maxMiB = 1 << 20

// limits holds the flags that raise the engine's script limits. The defaults
// suit a document; a page that boots a large WebAssembly application needs more.
// A flag left at zero keeps the engine's own default.
type limits struct {
	jsTimeout     time.Duration
	live          bool
	responseMiB   int64
	heapMiB       int64
	wasmModuleMiB int64
	wasmMemoryMiB int64
}

func (l *limits) register(fs *flag.FlagSet) {
	fs.DurationVar(&l.jsTimeout, "js-timeout", 0, "script budget, within -timeout (0: the engine's default, 5s)")
	fs.BoolVar(&l.live, "live", false, "keep running timers and workers in real time until -js-timeout, instead of stopping once the page is stable")
	fs.Int64Var(&l.responseMiB, "max-response-mib", 0, "largest fetch() response, in MiB (0: the engine's default, 8)")
	fs.Int64Var(&l.heapMiB, "max-heap-mib", 0, "largest heap growth while scripts run, in MiB (0: the engine's default, 768)")
	fs.Int64Var(&l.wasmModuleMiB, "max-wasm-module-mib", 0, "largest WebAssembly module, in MiB (0: the engine's default, 32)")
	fs.Int64Var(&l.wasmMemoryMiB, "max-wasm-memory-mib", 0, "largest WebAssembly memory, in MiB (0: the engine's default, 16)")
}

// apply sets the given limits on e. A negative value is refused: for some of the
// engine's fields it would mean "no limit".
func (l *limits) apply(e *engine.Engine) error {
	if l.jsTimeout < 0 {
		return fmt.Errorf("-js-timeout must not be negative")
	}
	for _, s := range []struct {
		flag string
		mib  int64
		dst  *int64
	}{
		{"-max-response-mib", l.responseMiB, &e.MaxResponseBytes},
		{"-max-heap-mib", l.heapMiB, &e.MaxJSHeapBytes},
		{"-max-wasm-module-mib", l.wasmModuleMiB, &e.MaxWasmModuleBytes},
		{"-max-wasm-memory-mib", l.wasmMemoryMiB, &e.MaxWasmMemoryBytes},
	} {
		if s.mib < 0 || s.mib > maxMiB {
			return fmt.Errorf("%s must be between 0 and %d", s.flag, maxMiB)
		}
		if s.mib > 0 {
			*s.dst = s.mib << 20
		}
	}
	e.JSTimeout = l.jsTimeout
	e.EnableWorkerStreaming = l.live
	return nil
}
