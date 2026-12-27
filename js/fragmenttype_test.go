package js

import "testing"

// A DocumentFragment is node type 11, named "#document-fragment", and has
// neither tagName nor localName: libraries tell it from an element by these.
func TestFragmentNodeType(t *testing.T) {
	for _, c := range []struct{ name, expr string }{
		{"created", `document.createDocumentFragment()`},
		{"cloned", `document.createDocumentFragment().cloneNode(true)`},
		{"imported", `document.importNode(document.createDocumentFragment(), true)`},
		{"of a scripted document", `document.implementation.createHTMLDocument('').createDocumentFragment()`},
		{"from a range", `document.createRange().createContextualFragment('<b>x</b>')`},
		{"content of a created template", `document.createElement('template').content`},
		{"content of a parsed template", `document.getElementById('t').content`},
		{"content of a cloned template", `document.getElementById('t').cloneNode(true).content`},
		{"parent of a template's child", `document.getElementById('t').content.firstChild.parentNode`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, logs, _ := runJS(t, `<html><body><template id="t"><i>x</i></template><script>
				var f = `+c.expr+`;
				console.log('got='+f.nodeType+' '+f.nodeName+' '+f.tagName+' '+f.localName+' '+
					(f.nodeType === Node.DOCUMENT_FRAGMENT_NODE));
			</script></body></html>`)
			mustHave(t, logs, "got=11 #document-fragment undefined undefined true")
		})
	}
}

// An element keeps its own type and names, in and out of a fragment.
func TestElementNodeTypeInFragment(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var f = document.createDocumentFragment(), e = document.createElement('p');
		f.appendChild(e);
		console.log('in='+e.nodeType+' '+e.nodeName+' '+e.tagName+' '+e.localName);
		document.body.appendChild(f);
		console.log('out='+e.nodeType+' '+e.nodeName+' '+f.childNodes.length+' '+(e.parentNode === document.body));
	`))
	mustHave(t, logs, "in=1 P P p", "out=1 P 0 true")
}
