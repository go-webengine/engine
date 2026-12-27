package js

import (
	"testing"

	"github.com/dop251/goja"

	"github.com/go-webengine/engine/dom"
)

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

// A method borrowed from one element works on the node it is called on, as
// jQuery does with document.documentElement.matches.
func TestSelectorMethodsUseThis(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var ul=document.createElement('ul'); ul.innerHTML='<li class="a"><b></b></li><li></li>';
		var a=ul.firstChild, b=a.firstChild, root=document.documentElement;
		var fragment=document.createDocumentFragment(); fragment.appendChild(document.createElement('i'));
		var shadow=document.createElement('div').attachShadow({mode:'open'}); shadow.innerHTML='<u></u>';
		console.log('matches='+root.matches.call(a,'li.a')+','+root.matches.call(ul,'li.a')+','+a.matches.call(root,'li.a'));
		console.log('closest='+(root.closest.call(b,'li')===a)+','+root.closest.call(b,'p'));
		console.log('querySelector='+(root.querySelector.call(ul,'b')===b)+','+root.querySelector.call(b,'b'));
		console.log('querySelectorAll='+root.querySelectorAll.call(ul,'li').length+','+root.querySelectorAll.call(a,'li').length);
		console.log('others='+root.querySelectorAll.call(fragment,'i').length+','+root.querySelectorAll.call(shadow,'u').length+
			','+a.querySelectorAll.call(document,'html').length);
		var matches=a.matches, closest=a.closest;
		console.log('no node='+matches('li.a')+','+matches.call({},'li.a')+','+matches.call(null,'li.a')+','+(closest('li')===a));
	`))
	mustHave(t, logs,
		"matches=true,false,false",
		"closest=true,null",
		"querySelector=true,null",
		"querySelectorAll=2,0",
		"others=1,1,1",
		"no node=true,true,true,true")
}

// An object made by wrap is found by its own entry, not by going through every
// wrapped node, and a method called on its own object does not look it up. Both
// answers are the same either way in a page, so the maps disagree here.
func TestReceiverLooksUpOnlyWhatItMust(t *testing.T) {
	vm := goja.New()
	o, borrowed := vm.NewObject(), vm.NewObject()
	bound, other := &dom.Node{}, &dom.Node{}
	b := &binder{
		vm:    vm,
		cache: map[*dom.Node]*goja.Object{},
		nodes: map[*goja.Object]*dom.Node{o: other, borrowed: other},
	}
	if b.node(borrowed) != other {
		t.Error("node: the entry of the object was not used")
	}
	if b.receiver(goja.FunctionCall{This: o}, o, bound) != bound {
		t.Error("receiver: the method's own object was looked up")
	}
	if b.receiver(goja.FunctionCall{This: borrowed}, o, bound) != other {
		t.Error("receiver: the borrowed method ignored this")
	}
}
