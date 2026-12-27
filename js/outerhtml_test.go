package js

import (
	"strings"
	"testing"
)

// outerHTMLHelpers builds on #d: err(f) is the name of the error f throws, and
// records(target, f) what a MutationObserver of target saw while f ran.
const outerHTMLHelpers = `
	var d=document.getElementById('d');
	function err(f){ try { f(); return 'none' } catch(e) { return e.name } }
	function names(l){ return Array.from(l).map(function(n){ return n.nodeName }).join(',') }
	function records(label, target, f){
		var o=new MutationObserver(function(rs){
			rs.forEach(function(r){
				console.log(label+' +'+names(r.addedNodes)+' -'+names(r.removedNodes)+';');
			});
		});
		o.observe(target,{childList:true});
		f();
	}
`

// https://html.spec.whatwg.org/multipage/dynamic-markup-insertion.html#the-outerhtml-property
func TestSetOuterHTML(t *testing.T) {
	for _, c := range []struct{ name, script, want string }{
		{"replaces the element", `
			d.innerHTML='<i>1</i><b id=x>2</b><u>3</u>';
			document.getElementById('x').outerHTML='<p>a</p>t<p>b</p>';
			console.log(d.innerHTML+';');`,
			"<i>1</i><p>a</p>t<p>b</p><u>3</u>;"},
		{"an empty string removes it", `
			d.innerHTML='<i>1</i><b>2</b>';
			d.lastChild.outerHTML='';
			console.log(d.innerHTML+';');`,
			"<i>1</i>;"},
		{"null is an empty string", `
			d.innerHTML='<i>1</i><b>2</b>';
			d.lastChild.outerHTML=null;
			console.log(d.innerHTML+';');`,
			"<i>1</i>;"},
		{"undefined is not", `
			d.innerHTML='<b>2</b>';
			d.lastChild.outerHTML=undefined;
			console.log(d.innerHTML+';');`,
			"undefined;"},
		{"the variable keeps the old element, without a parent", `
			d.innerHTML='<b>2</b>';
			var x=d.firstChild;
			x.outerHTML='<i>3</i>';
			console.log(x.outerHTML+' '+x.parentNode+' '+(d.firstChild===x)+';');`,
			"<b>2</b> null false;"},
		{"rows are parsed for the table body", `
			d.innerHTML='<table><tbody><tr><td>1</td></tr></tbody></table>';
			d.querySelector('tr').outerHTML='<tr><td>2</td></tr><tr><td>3</td></tr>';
			console.log(d.innerHTML+';');`,
			"<table><tbody><tr><td>2</td></tr><tr><td>3</td></tr></tbody></table>;"},
		{"the context is the parent, not the element", `
			d.innerHTML='<table><tbody><tr><td>1</td></tr></tbody></table>';
			d.querySelector('table').outerHTML='<tr><td>2</td></tr>';
			console.log(d.innerHTML+';');`,
			"2;"},
		{"no parent does nothing", `
			var x=document.createElement('b');
			console.log(err(function(){ x.outerHTML='<i>1</i>' })+' '+x.outerHTML+';');`,
			"none <b></b>;"},
		{"the root element cannot be replaced", `
			var r=document.documentElement;
			console.log(err(function(){ r.outerHTML='<p>1</p>' })+' '+(document.documentElement===r)+';');`,
			"NoModificationAllowedError true;"},
		{"nor the root of a document made by a script", `
			var doc=document.implementation.createHTMLDocument('');
			console.log(err(function(){ doc.documentElement.outerHTML='<p>1</p>' })+';');`,
			"NoModificationAllowedError;"},
		{"in a fragment the context is a body", `
			var f=document.createDocumentFragment();
			f.appendChild(document.createElement('b'));
			f.firstChild.outerHTML='<tr><td>1</td></tr><i>2</i>';
			d.innerHTML=''; d.appendChild(f);
			console.log(d.innerHTML+';');`,
			"1<i>2</i>;"},
		{"at the top of a shadow root", `
			var sr=d.attachShadow({mode:'open'});
			sr.innerHTML='<i>1</i><b>2</b><u>3</u>';
			sr.querySelector('b').outerHTML='<p>a</p><p>b</p>';
			console.log(sr.innerHTML+';');`,
			"<i>1</i><p>a</p><p>b</p><u>3</u>;"},
		{"the body is parsed for the html element", `
			document.body.outerHTML='<body class="n"><p>1</p></body>';
			console.log(document.body.className+' '+document.body.innerHTML+';');`,
			"n <p>1</p>;"},
		{"null is an empty string for innerHTML too", `
			d.innerHTML='<b>2</b>';
			d.innerHTML=null;
			console.log(d.childNodes.length+';');`,
			"0;"},
		{"scripts do not run", `
			d.innerHTML='<b>2</b>';
			d.firstChild.outerHTML='<script>console.log("ran")<'+'/script>';
			console.log(d.firstChild.nodeName+';');`,
			"SCRIPT;"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, logs, _ := runJS(t, page(outerHTMLHelpers+c.script))
			if len(logs) != 1 || logs[0] != "log: "+c.want {
				t.Errorf("logs = %q, want only %q", logs, c.want)
			}
		})
	}
}

// The parser refuses elements nested too deep. The element then stays, and the
// log says why. Without a parent the source is not even parsed.
func TestSetOuterHTMLRefusedSource(t *testing.T) {
	_, logs, _ := runJS(t, page(outerHTMLHelpers+`
		var deep='<div>'.repeat(600);
		document.createElement('b').outerHTML=deep;
		console.log('alone;');
		d.innerHTML='<i>1</i><b>2</b>';
		d.lastChild.outerHTML=deep;
		console.log(d.innerHTML+';');
	`))
	if len(logs) != 3 || logs[0] != "log: alone;" ||
		!strings.Contains(logs[1], "outerHTML: ") || logs[2] != "log: <i>1</i><b>2</b>;" {
		t.Errorf("logs = %q, want one error, for the element with a parent, and no change", logs)
	}
}

// https://html.spec.whatwg.org/multipage/dynamic-markup-insertion.html#the-insertadjacenthtml()-method
func TestInsertAdjacentHTMLErrors(t *testing.T) {
	_, logs, _ := runJS(t, page(outerHTMLHelpers+`
		var x=document.createElement('b'), r=document.documentElement;
		function at(e,p){ return err(function(){ e.insertAdjacentHTML(p,'<i>1</i>') }) }
		console.log('alone '+['beforebegin','AfterEnd','afterbegin','beforeend'].map(function(p){ return at(x,p) }).join()+' '+x.outerHTML+';');
		console.log('root '+at(r,'beforebegin')+','+at(r,'afterend')+' '+document.childNodes.length+';');
		d.innerHTML='';
		console.log('position '+at(d,'middle')+','+at(d,'')+','+at(x,'before')+' '+d.innerHTML+';');
		var f=document.createDocumentFragment(); f.appendChild(x);
		console.log('fragment '+at(x,'beforebegin')+','+at(x,'afterend')+' '+f.childNodes.length+';');
		var sr=d.attachShadow({mode:'open'}); sr.innerHTML='<b></b>';
		var s=sr.querySelector('b');
		console.log('shadow '+at(s,'beforebegin')+','+at(s,'afterend')+' '+sr.innerHTML+';');
	`))
	mustHave(t, logs,
		"alone NoModificationAllowedError,NoModificationAllowedError,none,none <b><i>1</i><i>1</i></b>;",
		"root NoModificationAllowedError,NoModificationAllowedError 1;",
		"position SyntaxError,SyntaxError,SyntaxError ;",
		"fragment none,none 3;",
		"shadow none,none <i>1</i><b></b><i>1</i>;")
}

func TestHTMLInsertionIsObserved(t *testing.T) {
	for _, c := range []struct{ name, script, want string }{
		{"outerHTML", `x.outerHTML='<i></i>t'`, "r +I,#text -B;"},
		{"outerHTML with nothing", `x.outerHTML=''`, "r + -B;"},
		{"beforebegin", `x.insertAdjacentHTML('beforebegin','<i></i>t')`, "r +I,#text -;"},
		{"afterend", `x.insertAdjacentHTML('afterend','<i></i>t')`, "r +I,#text -;"},
		{"afterbegin", `d.insertAdjacentHTML('afterbegin','<i></i>t')`, "r +I,#text -;"},
		{"beforeend", `d.insertAdjacentHTML('beforeend','<i></i>t')`, "r +I,#text -;"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, logs, _ := runJS(t, page(outerHTMLHelpers+`
				d.innerHTML='<b></b>';
				var x=d.firstChild;
				records('r', d, function(){ `+c.script+` });`))
			if len(logs) != 1 || logs[0] != "log: "+c.want {
				t.Errorf("records = %q, want only %q", logs, c.want)
			}
		})
	}
}
