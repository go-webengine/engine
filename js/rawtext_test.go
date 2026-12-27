package js

import "testing"

// A script that copies a part of the page through innerHTML gets the style
// sheet and the scripts of the page, not an escaped version of them.
func TestInnerHTMLKeepsRawText(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var d = document.createElement('div');
		d.innerHTML = '<style>ul > li{content:"a"}</style><p title=\'say "x"\'>it\'s "here" & 1 < 2</p>';
		console.log('read='+d.innerHTML);
		console.log('style='+d.firstChild.outerHTML);
		for (var i = 0; i < 3; i++) d.innerHTML = d.innerHTML;
		console.log('css='+d.firstChild.textContent);
		console.log('p='+d.lastChild.textContent);
		var s = document.createElement('script');
		s.type = 'text/plain';
		s.textContent = 'a && b < "c"';
		console.log('script='+s.innerHTML);
		var host = document.createElement('div');
		var root = host.attachShadow({mode: 'open'});
		root.innerHTML = '<style>:host > b{}</style>x > y';
		console.log('root='+root.innerHTML);
	`))
	mustHave(t, logs,
		`read=<style>ul > li{content:"a"}</style><p title="say &quot;x&quot;">it's "here" &amp; 1 &lt; 2</p>`,
		`style=<style>ul > li{content:"a"}</style>`,
		`css=ul > li{content:"a"}`,
		`p=it's "here" & 1 < 2`,
		`script=a && b < "c"`,
		`root=<style>:host > b{}</style>x &gt; y`)
}
