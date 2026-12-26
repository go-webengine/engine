// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package engine

import (
	"context"
	"image"
	"strings"
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
	"github.com/go-webengine/engine/layout"
	"github.com/go-webengine/engine/paint"
)

// getComputedStyle(el).getPropertyValue('--token') is how a design-token
// system is read from script at runtime (the official frontend's theme and
// brand plugins, and any plugin resolving a `--dsw-*` token). The value must be
// the element's own CASCADED custom property — inherited from the ancestor
// chain, `:root` included — and an undeclared name must read back as ""
// (never undefined, never a throw).
//
// The cases below are the whole contract:
//  1. a `:root` token is readable from a leaf several levels down;
//  2. an element's own declaration wins for itself AND is inherited by its child;
//  3. an undeclared name reads "";
//  4. getPropertyValue('--x') and getComputedStyle(el)['--x'] agree.
//
// Custom-property names are CASE-SENSITIVE (CSS Custom Properties 1 §3), so
// `--MyToken` and `--mytoken` are two different properties.
const customPropDoc = `<html><head><style>
	:root { --a: 1px; --MyToken: Red; --chain: var(--a); --broken: var(--no-such-token); }
	#self { --a: 2px; }
</style></head><body>
	<div id="mid"><div id="leaf"></div></div>
	<div id="self"><div id="child"></div></div>
	<script>
		var leaf = document.getElementById('leaf');
		var self = document.getElementById('self');
		var child = document.getElementById('child');
		var cs = getComputedStyle(leaf);
		console.log('root-visible=[' + cs.getPropertyValue('--a') + ']');
		console.log('self=[' + getComputedStyle(self).getPropertyValue('--a') + ']');
		console.log('inherited=[' + getComputedStyle(child).getPropertyValue('--a') + ']');
		console.log('own-vs-root=[' + cs.getPropertyValue('--a') + '|' +
			getComputedStyle(child).getPropertyValue('--a') + ']');
		console.log('index=[' + cs['--a'] + ']');
		console.log('unknown=[' + cs.getPropertyValue('--no-such-token') + ']');
		console.log('unknownType=' + (typeof cs.getPropertyValue('--no-such-token')));
		console.log('caseUpper=[' + cs.getPropertyValue('--MyToken') + ']');
		console.log('caseLower=[' + cs.getPropertyValue('--mytoken') + ']');
		console.log('caseIndex=[' + cs['--MyToken'] + ']');
		console.log('chained=[' + cs.getPropertyValue('--chain') + ']');
		console.log('broken=[' + cs.getPropertyValue('--broken') + ']');
	</script></body></html>`

func renderCustomPropDoc(t *testing.T) []string {
	t.Helper()
	var logs []string
	e := New()
	e.JSLog = func(s string) { logs = append(logs, s) }
	if _, _, err := e.RenderHTML(context.Background(), customPropDoc,
		"https://demo.test/", image.Rect(0, 0, 400, 300)); err != nil {
		t.Fatal(err)
	}
	return logs
}

// TestComputedStyleCustomPropertyReadback is the script-level contract: a
// custom property is read back from the element's cascaded map (already
// inherited), verbatim by name, "" when undeclared.
func TestComputedStyleCustomPropertyReadback(t *testing.T) {
	joined := strings.Join(renderCustomPropDoc(t), "\n")
	for _, want := range []string{
		"root-visible=[1px]", // :root token visible from a nested leaf
		"self=[2px]",         // the element's own declaration wins
		"inherited=[2px]",    // ...and its child inherits it
		"own-vs-root=[1px|2px]",
		"index=[1px]",        // both read paths agree
		"unknown=[]",         // undeclared → ""
		"unknownType=string", // never undefined / never a throw
		"caseUpper=[Red]",    // verbatim, case-sensitive name
		"caseLower=[]",       // ...so the wrong case must not resolve
		"caseIndex=[Red]",    // ...through the indexer too
		"chained=[1px]",      // var() substituted at computed-value time
		"broken=[]",          // unresolvable var() → guaranteed-invalid
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing console output %q; got:\n%s", want, joined)
		}
	}
}

// TestLayoutMetricsComputedCustomProperty pins the same contract one layer
// down, on the Metrics implementation that answers getComputedStyle — so a
// future refactor of the binding cannot silently drop the branch.
func TestLayoutMetricsComputedCustomProperty(t *testing.T) {
	root, err := dom.Parse(customPropDoc)
	if err != nil {
		t.Fatal(err)
	}
	fonts := paint.NewFonts()
	sm := css.CascadeVW(root, 400, nil)
	box, _ := layout.LayoutDocument(root, sm, 400, fonts, nil)
	m := newLayoutMetrics(box, sm, 400, 300)

	byID := map[string]*dom.Node{}
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		if n.Type == dom.Element && n.ID() != "" {
			byID[n.ID()] = n
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	leaf, self, child := byID["leaf"], byID["self"], byID["child"]
	if leaf == nil || self == nil || child == nil {
		t.Fatalf("missing nodes: leaf=%v self=%v child=%v", leaf, self, child)
	}

	for _, tc := range []struct {
		n          *dom.Node
		prop, want string
	}{
		{leaf, "--a", "1px"},       // inherited from :root
		{self, "--a", "2px"},       // own declaration
		{child, "--a", "2px"},      // inherited from its parent's declaration
		{leaf, "--MyToken", "Red"}, // verbatim, case-sensitive name
		{leaf, "--mytoken", ""},    // ...so the wrong case must not resolve
		{leaf, "--chain", "1px"},   // var() substituted at computed-value time
		{leaf, "--no-such-token", ""},
	} {
		got, ok := m.Computed(tc.n, tc.prop)
		if tc.want == "" {
			if got != "" {
				t.Errorf("Computed(%q) = %q,%v want empty", tc.prop, got, ok)
			}
			continue
		}
		if !ok || got != tc.want {
			t.Errorf("Computed(%q) = %q,%v want %q", tc.prop, got, ok, tc.want)
		}
	}
}
