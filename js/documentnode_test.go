package js

import "testing"

// documentNodeHelpers defines the script functions the tests below share:
// kids lists the children of a document, err names what a call throws.
const documentNodeHelpers = `
	function kids(d) {
		return Array.prototype.map.call(d.childNodes, function (n) { return n.nodeName.toLowerCase(); }).join(',');
	}
	function err(f) {
		try { f(); return 'none'; } catch (e) { return e.name; }
	}
	function made() { return document.implementation.createHTMLDocument(''); }
	function empty() { return document.implementation.createDocument(null, null, null); }
`

// A script that detaches the root element of a document it made goes through
// the document, which is the root's parent.
func TestScriptedDocumentRemovesItsRoot(t *testing.T) {
	_, logs, _ := runJS(t, page(documentNodeHelpers+`
		var d = made(), r = d.documentElement;
		if (r.parentNode) r.parentNode.removeChild(r);
		console.log('parent='+r.parentNode+' root='+d.documentElement+' head='+d.head+' body='+d.body+
			' kids='+d.childNodes.length+' has='+d.hasChildNodes());
		d.appendChild(r);
		console.log('back='+(d.documentElement === r)+' head='+(d.head === r.firstChild)+' body='+(d.body === r.lastChild));
	`))
	mustHave(t, logs, "parent=null root=null head=null body=null kids=0 has=false", "back=true head=true body=true")
}

// The page's document and a document made by a script have the same members of
// a node and of a parent.
func TestDocumentIsANode(t *testing.T) {
	_, logs, _ := runJS(t, page(documentNodeHelpers+`
		function look(name, d) {
			var r = d.documentElement;
			console.log(name+' type='+d.nodeType+' name='+d.nodeName+' value='+d.nodeValue+' text='+d.textContent);
			console.log(name+' up='+d.parentNode+','+d.parentElement+','+d.ownerDocument+','+d.nextSibling+','+d.previousSibling);
			console.log(name+' kids='+(d.childNodes[0] === r)+','+(d.children[0] === r)+','+d.childElementCount+','+d.hasChildNodes());
			console.log(name+' ends='+(d.firstChild === r)+','+(d.lastChild === r)+','+(d.firstElementChild === r)+','+(d.lastElementChild === r));
			console.log(name+' tree='+(d.getRootNode() === d)+','+(r.getRootNode() === d)+','+d.contains(r)+','+d.contains(d)+','+d.isConnected);
			console.log(name+' order='+d.compareDocumentPosition(r)+','+r.compareDocumentPosition(d));
			console.log(name+' proto='+(d instanceof Document)+','+(d instanceof Node));
			d.textContent = 'x'; d.nodeValue = 'x';
			console.log(name+' kept='+(d.documentElement === r));
		}
		look('page', document);
		look('made', made());
	`))
	for _, name := range []string{"page", "made"} {
		mustHave(t, logs,
			name+" type=9 name=#document value=null text=null",
			name+" up=null,null,null,null,null",
			name+" kids=true,true,1,true",
			name+" ends=true,true,true,true",
			name+" tree=true,true,true,true,true",
			name+" order=20,10",
			name+" proto=true,true",
			name+" kept=true",
		)
	}
}

// A document made by a script finds and makes nodes like the page's document.
func TestScriptedDocumentFindsAndMakesNodes(t *testing.T) {
	_, logs, _ := runJS(t, page(documentNodeHelpers+`
		var d = made();
		d.body.innerHTML = '<p id="a" class="c">x</p><p class="c">y</p>';
		console.log('find='+(d.getElementById('a') === d.body.firstChild)+','+d.getElementById('z')+','+
			(d.querySelector('p') === d.body.firstChild)+','+d.querySelector('q'));
		console.log('lists='+d.querySelectorAll('body > p').length+','+d.getElementsByTagName('P').length+','+
			d.getElementsByClassName('c').length);
		console.log('make='+d.createElement('i').tagName+','+d.createElementNS(null, 'b').tagName+','+
			d.createTextNode('t').nodeType+','+d.createComment('c').nodeType);
		var f = d.createDocumentFragment(), into = d.createElement('div');
		f.append('x', d.createElement('u'));
		into.appendChild(f);
		console.log('fragment='+into.childNodes.length+','+f.childNodes.length);
		var copy = d.importNode(document.body, false);
		console.log('import='+copy.tagName+','+(copy !== document.body)+','+copy.parentNode);
		var e = empty();
		console.log('empty='+e.documentElement+','+e.childNodes.length+','+e.firstChild+','+e.querySelector('*'));
		e.appendChild(e.createElement('r'));
		console.log('filled='+e.documentElement.tagName+','+(e.documentElement.parentNode === e)+','+e.documentElement.matches(':root'));
		e.documentElement.append(e.createElement('head'), e.createElement('body'));
		console.log('not html='+e.head+','+e.body);
	`))
	mustHave(t, logs, "find=true,null,true,null", "lists=2,2,2", "make=I,B,3,8", "fragment=2,0", "import=BODY,true,null",
		"empty=null,0,null,null", "filled=R,true,true", "not html=null,null")
}

// Comments may stand anywhere beside the root element.
func TestDocumentChildrenChange(t *testing.T) {
	_, logs, _ := runJS(t, page(documentNodeHelpers+`
		var d = made(), r = d.documentElement, c = d.createComment('1');
		console.log('append='+(d.appendChild(c) === c)+' '+kids(d));
		console.log('before='+(d.insertBefore(c, r) === c)+' '+kids(d));
		d.insertBefore(c, c);
		console.log('itself='+kids(d));
		d.insertBefore(c, null);
		console.log('last='+kids(d));
		console.log('remove='+(d.removeChild(c) === c)+' '+kids(d)+' '+c.parentNode);

		var x = d.createElement('x');
		console.log('replace='+(d.replaceChild(x, r) === r)+' '+kids(d)+' '+r.parentNode+' '+(d.documentElement === x));
		d.replaceChild(x, x);
		console.log('same='+kids(d));

		var d2 = made(), a = d2.createComment('a'), b = d2.createComment('b');
		console.log('void='+d2.append(a)+','+d2.prepend(b)+' '+kids(d2)+' '+d2.firstChild.data);
		d2.prepend(a, b);
		console.log('prepend='+d2.childNodes[0].data+d2.childNodes[1].data+' '+kids(d2));
		d2.append(d2.documentElement, a);
		console.log('moved='+kids(d2)+' '+d2.firstChild.data);
		d2.append();
		var root = d2.createElement('y');
		console.log('children='+d2.replaceChildren(a, root)+' '+kids(d2)+' '+b.parentNode);
		d2.replaceChildren(root);
		console.log('root='+kids(d2)+' '+a.parentNode);
		d2.replaceChildren();
		console.log('none='+d2.childNodes.length+' '+root.parentNode);

		var f = d2.createDocumentFragment();
		f.appendChild(d2.createComment('f'));
		f.appendChild(d2.createElement('z'));
		d2.appendChild(f);
		console.log('fragment='+kids(d2)+' '+f.childNodes.length);
	`))
	mustHave(t, logs,
		"append=true html,#comment", "before=true #comment,html", "itself=#comment,html", "last=html,#comment",
		"remove=true html null", "replace=true x null true", "same=x",
		"void=undefined,undefined #comment,html,#comment b", "prepend=ab #comment,#comment,html",
		"moved=#comment,html,#comment b", "children=undefined #comment,y null", "root=y null", "none=0 null",
		"fragment=#comment,z 0")
}

// What a document cannot hold is refused, and the document stays as it was.
func TestDocumentRefusesChildren(t *testing.T) {
	_, logs, _ := runJS(t, page(documentNodeHelpers+`
		var d = made(), r = d.documentElement, c = d.createComment('c');
		d.appendChild(c);
		var div = function () { return d.createElement('div'); };
		var text = function () { return d.createTextNode('t'); };
		var fragment = function () {
			var f = d.createDocumentFragment();
			for (var i = 0; i < arguments.length; i++) f.appendChild(arguments[i]);
			return f;
		};
		var host = document.createElement('div'), shadow = host.attachShadow({mode: 'open'});
		var says = function (name, f) { console.log(name+'='+err(f)+' '+kids(d)); };

		says('second element', function () { d.appendChild(div()); });
		says('own root', function () { d.appendChild(r); });
		says('text', function () { d.appendChild(text()); });
		says('string', function () { d.append('t'); });
		says('document', function () { d.appendChild(made()); });
		says('itself', function () { d.appendChild(d); });
		says('shadow root', function () { d.appendChild(shadow); });
		says('text in fragment', function () { d.appendChild(fragment(text())); });
		says('element in fragment', function () { d.appendChild(fragment(div())); });
		says('comment then element', function () { d.prepend(d.createComment('n'), div()); });
		says('two in fragment', function () { d.replaceChild(fragment(div(), div()), r); });
		says('two at once', function () { d.replaceChildren(div(), div()); });
		says('element for comment', function () { d.replaceChild(div(), c); });
		says('foreign reference', function () { d.insertBefore(d.createComment('n'), d.head); });
		says('foreign old', function () { d.replaceChild(d.createComment('n'), d.head); });
		says('foreign removed', function () { d.removeChild(d.head); });
		says('null child', function () { d.appendChild(null); });
		says('null inserted', function () { d.insertBefore(null, r); });
		says('bad reference', function () { d.insertBefore(d.createComment('n'), {}); });
		says('null new', function () { d.replaceChild(null, r); });
		says('null old', function () { d.replaceChild(d.createComment('n'), null); });
		says('null removed', function () { d.removeChild(null); });
		says('no reference', function () { d.insertBefore(d.createComment('n')); });
		says('document in fragment', function () { d.appendChild(fragment(made())); });
		says('empty fragment', function () { d.appendChild(fragment()); });
		var inner = div(), outer = div();
		outer.appendChild(inner);
		inner.appendChild(d);
		says('parent for root', function () { d.replaceChild(inner, r); });
		says('ancestor for root', function () { d.replaceChildren(outer); });
		console.log('page='+err(function () { document.appendChild(div()); })+' '+document.childElementCount);
	`))
	const same = " html,#comment"
	for _, name := range []string{"second element", "own root", "text", "string", "document", "itself", "shadow root",
		"text in fragment", "element in fragment", "comment then element", "two in fragment", "two at once",
		"element for comment", "document in fragment", "parent for root", "ancestor for root"} {
		mustHave(t, logs, name+"=HierarchyRequestError"+same)
	}
	for _, name := range []string{"foreign reference", "foreign old", "foreign removed"} {
		mustHave(t, logs, name+"=NotFoundError"+same)
	}
	for _, name := range []string{"null child", "null inserted", "bad reference", "null new", "null old", "null removed", "no reference"} {
		mustHave(t, logs, name+"=TypeError"+same)
	}
	mustHave(t, logs, "empty fragment=none"+same, "page=HierarchyRequestError 1")
}

// A copy of a document is another document.
func TestDocumentCloneNode(t *testing.T) {
	_, logs, _ := runJS(t, page(documentNodeHelpers+`
		var d = made();
		d.body.innerHTML = '<p>x</p>';
		var deep = d.cloneNode(true), flat = d.cloneNode();
		console.log('deep='+deep.nodeType+','+(deep !== d)+','+(deep.documentElement !== d.documentElement)+','+
			deep.body.innerHTML+','+(deep.documentElement.parentNode === deep)+','+deep.isEqualNode(d));
		console.log('flat='+flat.nodeType+','+flat.childNodes.length+','+flat.isEqualNode(d));
		var copy = document.cloneNode(true);
		console.log('page='+(copy !== document)+','+(copy.documentElement !== document.documentElement)+','+
			copy.documentElement.tagName+','+copy.isEqualNode(document));
	`))
	mustHave(t, logs, "deep=9,true,true,<p>x</p>,true,true", "flat=9,0,false", "page=true,true,HTML,true")
}

// An observer of a document sees its own children change.
func TestDocumentChildrenAreObserved(t *testing.T) {
	_, logs, _ := runJS(t, page(documentNodeHelpers+`
		var names = function (list) { return Array.prototype.map.call(list, function (n) { return n.data; }).join(''); };
		var c = function (s) { return document.createComment(s); };
		var o = new MutationObserver(function (records) {
			console.log('records='+records.map(function (r) {
				return (r.target === document)+'+'+names(r.addedNodes)+'-'+names(r.removedNodes);
			}).join(' '));
		});
		o.observe(document, {childList: true});
		var a = c('a'), f = document.createDocumentFragment();
		f.appendChild(c('f')); f.appendChild(c('g'));
		document.appendChild(a);
		document.replaceChild(c('b'), a);
		document.append(c('x'), c('y'));
		document.insertBefore(f, document.firstChild);
		document.removeChild(document.firstChild);
	`))
	mustHave(t, logs, "records=true+a- true+b-a true+xy- true+fg- true+-f")
}
