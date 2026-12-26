// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import "testing"

// TestCanvasDimParsing follows the HTML Standard's rules for parsing
// non-negative integers (§2.3.4.2); 300 and 150 are the defaults an error
// falls back to.
func TestCanvasDimParsing(t *testing.T) {
	const bad = -1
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
		{"50%", 50},
		{"2147483647", 2147483647},
		{"2147483648", bad},
		{"99999999999999999999999", bad},
		{"-4", bad},
		{"", bad},
		{"+", bad},
		{"+-4", bad},
		{"- 4", bad},
		{"px4", bad},
		{"\u00a04", bad}, // a no-break space is not ASCII whitespace
		{"\u0664", bad},  // nor is an Arabic-Indic four an ASCII digit
	} {
		w, h := c.want, c.want
		if c.want == bad {
			w, h = 300, 150
		}
		n := &Node{Attr: map[string]string{"width": c.in, "height": c.in}}
		if got := CanvasWidth(n); got != w {
			t.Errorf("width=%q reads as %d, want %d", c.in, got, w)
		}
		if got := CanvasHeight(n); got != h {
			t.Errorf("height=%q reads as %d, want %d", c.in, got, h)
		}
	}
}

// TestCanvasWidthWithNoAttributeAllocatesNothing: canvasDim's `!ok` guard
// returns the same DEFAULT VALUE with or without the guard: Node.Attribute
// returns ("", false) on a miss, and with the `!ok` branch skipped, execution
// falls through to strconv.ParseInt(""), which always errors, so the
// `err != nil` guard returns the same default either way. But the guard has an
// observable COST: skipping it allocates the *strconv.NumError the guarded
// path never reaches.
func TestCanvasWidthWithNoAttributeAllocatesNothing(t *testing.T) {
	n := &Node{}
	allocs := testing.AllocsPerRun(1000, func() {
		_ = CanvasWidth(n)
	})
	if allocs != 0 {
		t.Fatalf("CanvasWidth with no attribute allocated %v per call, want 0 (the no-attribute guard must short-circuit before strconv.ParseInt)", allocs)
	}
}
