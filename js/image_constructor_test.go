package js

import (
	"fmt"
	"strings"
	"testing"
)

// TestNewImageReturnsRealElement pins HTML Standard §4.8.4.1: the Image(width,
// height) constructor is defined as document.createElement("img") plus, when
// given, the two content attributes. It must therefore return a real <img>
// ELEMENT — not a plain JS object.
//
// Why this is not cosmetic: an official page creates one to probe an avatar URL
// and then detaches it with
//
//	image.onload = null; image.onerror = null; image.removeAttribute('src')
//
// On a plain object that last call throws TypeError, the throw escapes into a
// framework's slot error boundary, and the whole panel that owned it renders
// empty. Measured before this fix: the object handed back was a plain Object
// whose own keys were exactly "onload,onerror".
func TestNewImageReturnsRealElement(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var img = new Image();
		console.log('tag=' + img.tagName);
		console.log('node=' + (img instanceof Node));
		console.log('elem=' + (img instanceof Element));
		console.log('src=' + img.getAttribute('src'));
		console.log('w0=' + (img.getAttribute('width') === null) + ' h0=' + (img.getAttribute('height') === null));
		img.removeAttribute('src');
		img.onload = null; img.onerror = null;
		console.log('detach=ok');

		var sized = new Image(20, 10);
		console.log('sized=' + sized.getAttribute('width') + 'x' + sized.getAttribute('height'));

		var zero = new Image(0, 0);
		console.log('zero=' + (zero.getAttribute('width') === null) + (zero.getAttribute('height') === null));
	`))
	// Before the fix these were: tag=undefined, node=false, elem=false, and the
	// script died at getAttribute with `TypeError: Object has no member
	// 'getAttribute'` — i.e. not one of these lines was produced.
	mustHave(t, logs,
		"tag=IMG", "node=true", "elem=true", "src=null",
		"w0=true h0=true", "detach=ok",
		"sized=20x10", "zero=truetrue",
	)
	fmt.Println(strings.Join(logs, " | "))
}
