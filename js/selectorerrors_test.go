package js

import "testing"

// selectorCalls runs a selector through each DOM method that takes one, and
// logs what came back or what was thrown.
const selectorCalls = `
	var d=document.getElementById('d');
	var fragment=document.createDocumentFragment();
	var shadow=document.createElement('div').attachShadow({mode:'open'});
	function run(name, f){
		try { var r=f(); console.log(name+'='+(r && r.length===0 ? 'empty' : r)); }
		catch(e){ console.log(name+'='+e.name+','+(e instanceof DOMException)); }
	}
	function all(s){
		run('document.querySelector', function(){ return document.querySelector(s); });
		run('document.querySelectorAll', function(){ return document.querySelectorAll(s); });
		run('element.querySelector', function(){ return d.querySelector(s); });
		run('element.querySelectorAll', function(){ return d.querySelectorAll(s); });
		run('fragment.querySelector', function(){ return fragment.querySelector(s); });
		run('shadow.querySelector', function(){ return shadow.querySelector(s); });
		run('matches', function(){ return d.matches(s); });
		run('closest', function(){ return d.closest(s); });
	}
`

var selectorMethods = []string{
	"document.querySelector", "document.querySelectorAll", "element.querySelector",
	"element.querySelectorAll", "fragment.querySelector", "shadow.querySelector", "matches", "closest",
}

func TestInvalidSelectorThrows(t *testing.T) {
	for _, selector := range []string{"", "div:visible", "[a=1]", "div,", "#1a", "div, ::nope"} {
		t.Run(selector, func(t *testing.T) {
			_, logs, _ := runJS(t, page(selectorCalls+"all('"+selector+"');"))
			for _, method := range selectorMethods {
				mustHave(t, logs, method+"=SyntaxError,true")
			}
		})
	}
}

// A valid selector the engine cannot match is not an error.
func TestValidSelectorDoesNotThrow(t *testing.T) {
	for _, selector := range []string{"p:modal", "::before", "p::-webkit-foo", "p:is(1x)"} {
		t.Run(selector, func(t *testing.T) {
			_, logs, _ := runJS(t, page(selectorCalls+"all('"+selector+"');"))
			mustHave(t, logs,
				"document.querySelector=null", "document.querySelectorAll=empty",
				"element.querySelector=null", "element.querySelectorAll=empty",
				"fragment.querySelector=null", "shadow.querySelector=null",
				"matches=false", "closest=null")
		})
	}
}

// Libraries try the native call and use their own selector engine if it throws.
func TestSelectorFallbackOfLibraries(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		function find(s){
			try { return document.querySelectorAll(s).length+' native'; }
			catch(e){ return 'own engine'; }
		}
		console.log(find('#d')+' / '+find('#d:visible'));
	`))
	mustHave(t, logs, "1 native / own engine")
}
