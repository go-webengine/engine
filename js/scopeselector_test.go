package js

import "testing"

// scopeSelectorHelpers builds a list holding a nested list, and names what a
// query finds by the ids of the elements.
const scopeSelectorHelpers = `
document.getElementById('d').innerHTML =
  '<ul id="u"><li id="a"><ul id="v"><li id="b"></li></ul></li><li id="c"></li></ul>';
var $ = function (id) { return document.getElementById(id); };
var ids = function (list) {
  return Array.prototype.map.call(list, function (n) { return n.id || n.tagName; }).join(' ') || 'none';
};
var one = function (n) { return n ? n.id || n.tagName : 'null'; };
var show = function (name, v) { console.log('[' + name + '=' + v + ']'); };
`

// TestScopeSelector checks ":scope", and "&" which stands for it outside a
// nested rule, against the element a script calls the method on
// (https://dom.spec.whatwg.org/#scope-match-a-selectors-string).
func TestScopeSelector(t *testing.T) {
	for _, c := range []struct{ name, script, want string }{
		{"children", `ids($('u').querySelectorAll(':scope > li'))`, "a c"},
		{"descendants", `ids($('u').querySelectorAll(':scope li'))`, "a b c"},
		{"first child", `one($('v').querySelector(':scope > li'))`, "b"},
		{"no such child", `one($('u').querySelector(':scope > ul'))`, "null"},
		{"with an id", `ids($('u').querySelectorAll('#u:scope > li'))`, "a c"},
		{"with another id", `ids($('u').querySelectorAll('#v:scope > li'))`, "none"},
		{"scope is not a result", `ids($('u').querySelectorAll(':scope'))`, "none"},
		{"in a list", `ids($('u').querySelectorAll(':scope > ul, :scope > li'))`, "a c"},
		{"under an ancestor", `ids($('v').querySelectorAll('#u :scope > li'))`, "b"},
		{"not", `ids($('u').querySelectorAll(':not(:scope) > li'))`, "b"},
		{"is", `ids($('u').querySelectorAll(':is(:scope) > li'))`, "a c"},
		{"where", `ids($('u').querySelectorAll(':where(:scope, #v) > li'))`, "a b c"},
		{"upper case", `ids($('u').querySelectorAll(':SCOPE > li'))`, "a c"},
		{"nesting", `ids($('u').querySelectorAll('& > li'))`, "a c"},
		{"nesting after an id", `ids($('u').querySelectorAll('#u& > li'))`, "a c"},
		{"nesting in not", `ids($('u').querySelectorAll(':not(&) > li'))`, "b"},

		{"matches", `$('a').matches(':scope')`, "true"},
		{"matches child", `$('a').matches(':scope > li')`, "false"},
		{"matches not", `$('a').matches(':not(:scope)')`, "false"},
		{"matches nesting", `$('a').matches('&')`, "true"},
		{"closest", `one($('b').closest(':scope'))`, "b"},
		{"closest other", `one($('b').closest('li:not(:scope)'))`, "a"},
		{"closest has", `one($('b').closest(':has(> :scope)'))`, "v"},

		{"document", `one(document.querySelector(':scope'))`, "HTML"},
		{"document all", `ids(document.querySelectorAll(':scope'))`, "HTML"},
		{"document child", `ids(document.querySelectorAll(':scope > body'))`, "BODY"},
		{"document nesting", `ids(document.querySelectorAll('&'))`, "HTML"},
		{"scripted document", `(function () {
			var d = document.implementation.createHTMLDocument('');
			return ids(d.querySelectorAll(':scope > body'));
		})()`, "BODY"},
		{"detached element", `(function () {
			var e = document.createElement('div');
			e.innerHTML = '<p id="p"><b id="q"></b></p>';
			return ids(e.querySelectorAll(':scope > *')) + ' ' + e.matches(':scope');
		})()`, "p true"},

		// A fragment or a shadow root is no element for ":scope" to stand for:
		// css/selectors/scope-selector.html of web-platform-tests.
		{"fragment", `(function () {
			var f = document.createDocumentFragment();
			f.appendChild(document.createElement('div'));
			return one(f.querySelector(':scope')) + ' ' + ids(f.querySelectorAll(':scope > div'));
		})()`, "null none"},
		{"shadow root", `(function () {
			var h = document.createElement('section');
			document.body.appendChild(h);
			var s = h.attachShadow({mode: 'open'});
			s.innerHTML = '<div id="x"><i id="y"></i></div>';
			return one(s.querySelector(':scope')) + ' ' + ids(s.querySelectorAll(':scope > div')) +
				' ' + ids(s.firstChild.querySelectorAll(':scope > i'));
		})()`, "null none y"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, logs, _ := runJS(t, page(scopeSelectorHelpers+"show('r', "+c.script+");"))
			mustHave(t, logs, "[r="+c.want+"]")
		})
	}
}
