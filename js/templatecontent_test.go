package js

import "testing"

// A <template> put into its own content used to be accepted, and the next
// serialization overflowed the stack, which ends the process. The script only
// serializes once the tree is known to have no loop, so that this test can fail
// without taking the others with it.
func TestTemplateRefusesItsOwnContent(t *testing.T) {
	for name, build := range map[string]string{
		"created": `var t = document.createElement('template'); t.content.appendChild(document.createElement('p'));`,
		"parsed":  `var h = document.createElement('div'); h.innerHTML = '<template><p></p></template>'; var t = h.firstChild;`,
		"cloned":  `var h = document.createElement('div'); h.innerHTML = '<template><p></p></template>'; var t = h.firstChild.cloneNode(true);`,
	} {
		t.Run(name, func(t *testing.T) {
			_, logs, _ := runJS(t, page(build+`
				var p = t.content.firstChild;
				var tries = [
					function () { t.content.appendChild(t); },
					function () { p.appendChild(t); },
					function () { t.content.insertBefore(t, p); },
				];
				for (var i = 0; i < tries.length; i++) { try { tries[i](); } catch (e) {} }
				var loop = t.content.childNodes.length !== 1 || p.childNodes.length !== 0;
				console.log('loop=' + loop);
				if (!loop) console.log('html=' + t.outerHTML);
			`))
			mustHave(t, logs, "loop=false", "html=<template><p></p></template>")
		})
	}
}

// The content of a template is not part of the document, though the template is.
func TestTemplateContentIsNotConnected(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var t = document.createElement('template');
		var p = t.content.appendChild(document.createElement('p'));
		document.body.appendChild(t);
		console.log('template=' + t.isConnected + ' content=' + p.isConnected);
		document.body.appendChild(p);
		console.log('moved=' + p.isConnected);
	`))
	mustHave(t, logs, "template=true content=false", "moved=true")
}
