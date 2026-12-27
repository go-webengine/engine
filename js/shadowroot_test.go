// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"net/http"
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// shadowPrelude gives the scripts below a host H in the document, its empty
// shadow root S, and short names for what they all do.
const shadowPrelude = `
var H = document.getElementById('d'), S = H.attachShadow({mode: 'open'});
function out() { console.log('<<' + Array.prototype.join.call(arguments, ' ') + '>>') }
function el(tag, id) { var e = document.createElement(tag); if (id) e.id = id; return e }
function ids(list) { return Array.prototype.map.call(list, function (n) { return n.id || n.nodeName }).join(',') }
function thrown(f) { try { f(); return 'nothing' } catch (e) { return e.name } }
`

func TestShadowRootScriptAPI(t *testing.T) {
	for _, c := range []struct{ name, script, want string }{
		{"kind", `out(S.nodeType, S.nodeName, S.parentNode, S.parentElement, S.ownerDocument === document, S.host === H)`,
			"11 #document-fragment   true true"},
		{"connected", `var before = S.isConnected; H.remove(); out(before, S.isConnected)`, "true false"},

		{"innerHTML", `S.innerHTML = '<b>x</b>y'; out(S.innerHTML, S.childNodes.length, H.innerHTML === '')`,
			"<b>x</b>y 2 true"},
		{"innerHTML replaces", `S.innerHTML = '<b></b>'; S.innerHTML = '<i></i>'; out(S.innerHTML)`, "<i></i>"},
		{"innerHTML null", `S.innerHTML = '<b></b>'; S.innerHTML = null; out('[' + S.innerHTML + ']')`, "[]"},
		{"innerHTML that cannot be parsed",
			`S.innerHTML = '<b></b>'; S.innerHTML = '<div>'.repeat(600); out(S.innerHTML)`, "<b></b>"},
		{"textContent", `S.innerHTML = '<b>x</b>y'; var t = S.textContent; S.textContent = 'a<b'; out(t, S.innerHTML)`,
			"xy a&lt;b"},
		{"textContent null", `S.textContent = 'x'; S.textContent = null; out(S.childNodes.length)`, "0"},
		{"textContent undefined", `S.textContent = 'x'; S.textContent = undefined; out(S.childNodes.length)`, "0"},

		{"children", `S.innerHTML = 'x<a id=a></a><b id=b></b>y';
			out(S.childNodes.length, ids(S.children), S.childElementCount, S.firstChild.data, S.lastChild.data,
				S.firstElementChild.id, S.lastElementChild.id, S.hasChildNodes())`,
			"4 a,b 2 x y a b true"},
		{"sibling selectors", `S.innerHTML = '<a id=a></a><b id=b></b><b id=c></b>'; var a = S.getElementById('a');
			var got = [ids(S.querySelectorAll('a + b')), ids(S.querySelectorAll('a ~ b')), S.querySelector(':last-child').id,
				a.matches(':first-child'), a.matches(':last-child'), a.matches(':root')];
			S.removeChild(a); out(got.join(' '), ids(S.querySelectorAll(':first-child')), S.querySelector('a + b') === null)`,
			"b b,c c true false false b true"},
		{"no children", `out(S.childNodes.length, S.childElementCount, S.firstChild === null, S.lastChild === null,
			S.firstElementChild === null, S.lastElementChild === null, S.hasChildNodes())`,
			"0 0 true true true true false"},

		{"appendChild", `var a = el('a', 'a'); out(S.appendChild(a) === a, S.appendChild(null), S.appendChild('x') === null, ids(S.childNodes))`,
			"true  true a"},
		{"append", `S.append(el('a', 'a'), 'x', el('b', 'b')); out(S.innerHTML)`, `<a id="a"></a>x<b id="b"></b>`},
		{"prepend", `S.append(el('i', 'i')); S.prepend(el('a', 'a'), 'x', el('b', 'b')); out(ids(S.childNodes))`,
			"a,#text,b,i"},
		{"prepend the first child", `S.append(el('a', 'a'), el('b', 'b')); S.prepend(S.firstChild); out(ids(S.children))`,
			"a,b"},
		{"replaceChildren", `S.append(el('a', 'a')); S.replaceChildren(el('b', 'b'), 'x'); out(ids(S.childNodes))`,
			"b,#text"},
		{"replaceChildren keeps a child", `S.append(el('a', 'a'), el('b', 'b')); S.replaceChildren(S.lastChild); out(ids(S.children))`,
			"b"},
		{"replaceChildren with nothing", `S.append(el('a', 'a')); S.replaceChildren(); out(S.childNodes.length)`, "0"},
		{"insertBefore", `var a = el('a', 'a'), b = el('b', 'b'); S.append(b);
			out(S.insertBefore(a, b) === a, S.insertBefore(null, b), S.insertBefore('x', b) === null, ids(S.childNodes))`, "true  true a,b"},
		{"insertBefore null", `S.append(el('a', 'a')); S.insertBefore(el('b', 'b'), null); out(ids(S.children))`, "a,b"},
		{"removeChild", `var a = el('a', 'a'); S.append(a, el('b', 'b'));
			out(S.removeChild(a) === a, ids(S.children), a.isConnected, a.getRootNode() === a)`, "true b false true"},
		{"removeChild of others", `S.innerHTML = '<p><b id=b></b></p>';
			out(S.removeChild(S.getElementById('b')), S.removeChild(el('i')), S.removeChild(null), S.innerHTML)`,
			`   <p><b id="b"></b></p>`},
		{"replaceChild", `var a = el('a', 'a'); S.append(a, el('b', 'b'));
			out(S.replaceChild(el('i', 'i'), a) === a, ids(S.children), a.isConnected)`, "true i,b false"},
		{"replaceChild by itself", `var a = el('a', 'a'); S.append(a, el('b', 'b')); S.replaceChild(a, a); out(ids(S.children))`,
			"a,b"},
		{"replaceChild by its neighbour", `S.append(el('a', 'a'), el('b', 'b'), el('i', 'i'));
			S.replaceChild(S.children[1], S.firstChild); out(ids(S.children))`, "b,i"},
		{"replaceChild of others", `var a = el('a', 'a'); S.append(a);
			out(S.replaceChild(el('i'), el('b')), S.replaceChild(null, a), S.replaceChild(a, null), ids(S.children))`,
			"   a"},
		{"a fragment", `var f = document.createDocumentFragment(); f.append(el('a', 'a'), el('b', 'b'));
			S.append(el('i', 'i')); S.insertBefore(f, S.firstChild); out(ids(S.children), f.childNodes.length)`, "a,b,i 0"},

		{"the host is refused everywhere", `var a = el('a', 'a'), n = [], put = el('i', 'i'); S.append(a);
			[function () { S.appendChild(H) }, function () { S.append(put, H) }, function () { S.prepend(put, H) },
			 function () { S.replaceChildren(put, H) }, function () { S.insertBefore(H, a) },
			 function () { S.replaceChild(H, a) }, function () { S.appendChild(document.body) },
			 function () { a.before(put, H) }, function () { a.after(H) }, function () { a.replaceWith(H) },
			 function () { a.insertAdjacentElement('beforebegin', H) }].forEach(function (f) { n.push(thrown(f)) });
			var odd = n.filter(function (x) { return x !== 'HierarchyRequestError' });
			out(n.length, '[' + odd + ']', ids(S.childNodes), H.parentNode === document.body, put.isConnected)`,
			"11 [] a true false"},

		{"the tops of the tree", `S.innerHTML = '<a id=a></a>x<b id=b></b>'; var a = S.firstChild, b = S.lastChild;
			out(a.parentNode === S, a.parentElement, a.nextSibling.data, a.nextElementSibling.id, b.previousSibling.data,
				b.previousElementSibling.id, a.previousSibling === null, b.nextSibling === null, a.isConnected)`,
			"true  x b x a true true true"},
		{"root nodes", `S.innerHTML = '<p><b id=b></b></p>'; var b = S.getElementById('b');
			out(b.getRootNode() === S, b.getRootNode({composed: true}) === document, S.getRootNode() === S,
				S.getRootNode({composed: true}) === document, H.getRootNode() === document)`, "true true true true true"},
		{"around a top", `var a = el('a', 'a'); S.append(a); a.before('x', el('b', 'b')); a.after(el('i', 'i'), 'y');
			out(ids(S.childNodes))`, "#text,b,a,i,#text"},
		{"remove a top", `S.append(el('a', 'a'), el('b', 'b')); S.firstChild.remove(); out(ids(S.children))`, "b"},
		{"remove a top comment", `S.append(document.createComment('c'), el('b', 'b')); const c = S.firstChild;
			c.remove(); out(c.nodeType, ids(S.childNodes))`, "8 b"},
		{"replace a top", `S.append(el('a', 'a'), el('b', 'b')); S.firstChild.replaceWith(el('i', 'i'), 'x'); out(ids(S.childNodes))`,
			"i,#text,b"},
		{"adjacent to a top", `var a = el('a', 'a'); S.append(a);
			a.insertAdjacentHTML('beforebegin', '<b id=b></b><i id=i></i>'); a.insertAdjacentHTML('afterend', '<u id=u></u><s id=s></s>');
			a.insertAdjacentElement('beforebegin', el('p', 'p')); a.insertAdjacentElement('afterend', el('q', 'q'));
			out(ids(S.children))`, "b,i,p,a,q,u,s"},
		{"adjacent to a top, nowhere", `var a = el('a', 'a'); S.append(a);
			out(a.insertAdjacentElement('nowhere', el('b', 'b')) === null, ids(S.children))`, "true a"},

		{"contains", `S.innerHTML = '<p><b id=b></b></p>'; var b = S.getElementById('b');
			out(S.contains(b), S.contains(S.firstChild), S.contains(H), S.contains(el('i')), S.contains(null))`,
			"true true false false false"},
		{"positions", `S.innerHTML = '<a id=a><u></u></a><b id=b></b>'; var a = S.firstChild, b = S.lastChild;
			out(a.compareDocumentPosition(b), b.compareDocumentPosition(a), a.firstChild.compareDocumentPosition(b),
				a.compareDocumentPosition(a.firstChild), a.firstChild.compareDocumentPosition(a))`, "4 2 4 20 10"},
		{"positions of the root", `S.innerHTML = '<a id=a><u></u></a>'; var a = S.firstChild;
			out(S.compareDocumentPosition(a), a.compareDocumentPosition(S), S.compareDocumentPosition(a.firstChild),
				a.firstChild.compareDocumentPosition(S), S.compareDocumentPosition(S))`, "20 10 20 10 0"},
		{"positions in other trees", `var P = document.createElement('p'), R = P.attachShadow({mode: 'open'});
			document.body.append(P); S.innerHTML = '<a></a>'; R.innerHTML = '<b></b>'; var a = S.firstChild;
			out([[a, R.firstChild], [R.firstChild, a], [a, H], [H, a], [S, H], [H, S], [S, R]].map(function (p) {
				return p[0].compareDocumentPosition(p[1]) & ~6 }))`, "33,33,33,33,33,33,33"},
		{"queries", `S.innerHTML = '<p class=k id=p><b class=k id=b></b></p><i id=i></i>';
			out(S.querySelector('.k').id, ids(S.querySelectorAll('.k')), S.querySelector('p > b').id,
				S.querySelector('u'), S.getElementById('i').id, S.getElementById('d'), document.querySelector('.k'),
				document.getElementById('b'))`, "p p,b b  i   "},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, logs, _ := runJS(t, page(shadowPrelude+c.script))
			mustHave(t, logs, "<<"+c.want+">>")
		})
	}
}

func TestComparePositionWithNothing(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("compareDocumentPosition(null) panics: %v", r)
		}
	}()
	want := docPositionDisconnected | docPositionImplementationSpecific | docPositionFollowing
	if got := compareDocumentPosition(dom.NewElement("a"), nil); got != want {
		t.Errorf("compareDocumentPosition(null) = %d, want %d", got, want)
	}
}

func TestShadowRootInnerHTMLReportsWhatItCannotParse(t *testing.T) {
	_, logs, _ := runJS(t, page(shadowPrelude+`S.innerHTML = '<div>'.repeat(600)`))
	mustHave(t, logs, "innerHTML:")
}

func TestShadowRootEvents(t *testing.T) {
	const tree = `
S.innerHTML = '<p id=p><b id=b></b></p>';
var p = S.getElementById('p'), b = S.getElementById('b'), got = [];
function on(name, n, opts) { n.addEventListener('go', function (e) { got.push(name + ':' + (e.target.id || e.target.nodeName)) }, opts) }
on('b', b); on('p', p); on('S', S); on('H', H); on('body', document.body);
`
	for _, c := range []struct{ name, script, want string }{
		{"stays in the tree", `b.dispatchEvent(new Event('go', {bubbles: true})); out(got)`, "b:b,p:b,S:b"},
		{"composed", `b.dispatchEvent(new Event('go', {bubbles: true, composed: true})); out(got)`,
			"b:b,p:b,S:b,H:d,body:d"},
		{"composed without bubbling", `b.dispatchEvent(new Event('go', {composed: true})); out(got)`, "b:b,H:d"},
		{"neither", `b.dispatchEvent(new Event('go')); out(got)`, "b:b"},
		{"stopped", `p.addEventListener('go', function (e) { e.stopPropagation() });
			b.dispatchEvent(new Event('go', {bubbles: true, composed: true})); out(got)`, "b:b,p:b"},
		{"from the root", `S.dispatchEvent(new Event('go', {bubbles: true})); out(got)`, "S:#document-fragment"},
		{"from the host", `H.dispatchEvent(new Event('go', {bubbles: true})); out(got)`, "H:d,body:d"},
		{"once", `on('1', S, {once: true}); S.dispatchEvent(new Event('go')); S.dispatchEvent(new Event('go')); out(got.length)`, "3"},
		{"removed", `function f() { got.push('f') } S.addEventListener('go', f); S.removeEventListener('go', f);
			S.dispatchEvent(new Event('go')); out(got.length)`, "1"},
		{"after an attribute handler", `H.onclick = function (e) { got.push('click:' + e.target.id + ':' + e.composed) }; b.click(); out(got)`,
			"click:d:true"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, logs, _ := runJS(t, page(shadowPrelude+tree+c.script))
			mustHave(t, logs, "<<"+c.want+">>")
		})
	}
}

// An event of the user crosses the shadow boundary when the platform says so.
func TestDispatchedEventsLeaveTheShadowTree(t *testing.T) {
	root, err := dom.Parse(page(shadowPrelude + `
S.innerHTML = '<b id=b></b>';
['click', 'change'].forEach(function (typ) {
	H.addEventListener(typ, function (e) { console.log('<<' + typ + ' at ' + e.target.id + '>>') })
});`))
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	s := Begin(root, Options{PageURL: testURL, Client: http.DefaultClient, Timeout: 3 * time.Second,
		Log: func(l string) { logs = append(logs, l) }})
	defer s.Close()
	s.RunInitial()
	host := byID(root, "d")
	inner := host.Shadow.Children[0]
	s.Dispatch(inner, "click", EventInit{Bubbles: true})
	s.Dispatch(inner, "change", EventInit{Bubbles: true})
	mustHave(t, logs, "<<click at d>>")
	if has(logs, "<<change") {
		t.Error("a change event left the shadow tree")
	}
}

func TestMutationObserverOnAShadowRoot(t *testing.T) {
	_, logs, _ := runJS(t, page(shadowPrelude+`
S.innerHTML = '<a id=a></a>';
new MutationObserver(function (list) {
	out(list.map(function (r) {
		return (r.target === S) + ':' + ids(r.addedNodes) + '-' + ids(r.removedNodes)
	}).join(' '))
}).observe(S, {childList: true});
S.append(el('b', 'b'));
S.firstChild.remove();
S.replaceChildren(el('i', 'i'));
S.innerHTML = '<u id=u></u>';
S.textContent = '';`))
	mustHave(t, logs, "<<true:b- true:-a true:-b true:i- true:u-i true:-u>>")
}
