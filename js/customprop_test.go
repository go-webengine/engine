// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// Custom properties (`--name`) are read back through getComputedStyle the same
// way a browser answers: the element's own already-inherited cascade result.
// Their names are CASE-SENSITIVE (CSS Custom Properties 1 §2), so the binding
// must pass the name through verbatim — camelToKebab ("--MyToken" →
// "---my-token") is a camelCase alias rewrite for ordinary CSS properties and
// must never be applied to a custom property.

// TestComputedStyleCustomPropertyVerbatim proves the binding hands the name to
// the Metrics source unchanged and reports the source's value, for both
// getPropertyValue('--x') and getComputedStyle(el)['--x'].
func TestComputedStyleCustomPropertyVerbatim(t *testing.T) {
	root, err := dom.Parse(`<html><body><div id="d"></div><script>
		var d=document.getElementById('d');
		var cs=getComputedStyle(d);
		console.log('gPV=['+cs.getPropertyValue('--a')+']');
		console.log('idx=['+cs['--a']+']');
		console.log('case=['+cs.getPropertyValue('--MyToken')+']');
		console.log('caseIdx=['+cs['--MyToken']+']');
		console.log('lower=['+cs.getPropertyValue('--mytoken')+']');
		console.log('undef=['+cs.getPropertyValue('--nope')+']');
	</script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	m := &fakeMetrics{comp: map[string]string{"--a": "1px", "--MyToken": "Red"}}

	var logs []string
	sess := Begin(root, Options{PageURL: "https://demo.test/", Timeout: 3 * time.Second,
		Log: func(l string) { logs = append(logs, l) }})
	sess.SetMetrics(m)
	sess.RunInitial()
	sess.Close()

	mustHaveJS(t, logs,
		"gPV=[1px]",
		"idx=[1px]",
		"case=[Red]", // NOT the camelToKebab spelling "---my-token"
		"caseIdx=[Red]",
		"lower=[]", // a custom property is case-sensitive: no fallback match
		"undef=[]", // undeclared property → "" (never undefined, never a throw)
	)
}

// TestComputedStyleCustomPropertyInlineFallback covers the no-Metrics path: with
// no layout feedback installed, the read comes from the element's inline style.
//
// The fixture only uses lower-case custom-property names on purpose:
// dom.ParseInlineStyle canonicalises every declaration's property name with
// strings.ToLower, which for a `--name` is a divergence from CSS Custom
// Properties 1 §3 (those names are case-sensitive). Fixing that belongs to
// dom/, not to the getComputedStyle binding under test here, so this test pins
// the part this file owns — that the binding hands the name through verbatim
// instead of camelToKebab-ing it into "---my-token".
func TestComputedStyleCustomPropertyInlineFallback(t *testing.T) {
	root, err := dom.Parse(`<html><body>` +
		`<div id="d" style="--mytoken:Blue;color:red"></div><script>
		var cs=getComputedStyle(document.getElementById('d'));
		console.log('inline=['+cs.getPropertyValue('--mytoken')+']');
		console.log('inlineIdx=['+cs['--mytoken']+']');
		console.log('inlineOrdinary=['+cs.getPropertyValue('color')+']');
		</script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	sess := Begin(root, Options{PageURL: "https://demo.test/", Timeout: 3 * time.Second,
		Log: func(l string) { logs = append(logs, l) }})
	sess.RunInitial()
	sess.Close()

	mustHaveJS(t, logs, "inline=[Blue]", "inlineIdx=[Blue]", "inlineOrdinary=[red]")
}
