package js

import "testing"

// fragmentContextHelpers defines tree, which writes the nodes under n: an
// element as tag(children), a text as it is.
const fragmentContextHelpers = `
	function tree(n) {
		return Array.prototype.map.call(n.childNodes, function (c) {
			if (c.nodeType === 3) return c.data;
			var kids = tree(c);
			return c.nodeName.toLowerCase() + (kids ? '(' + kids + ')' : '');
		}).join(' ');
	}
	function el(tag, html) {
		var e = document.createElement(tag);
		if (html !== undefined) e.innerHTML = html;
		return e;
	}
`

// A script fills a table row by row, or a text area with markup.
func TestInnerHTMLParsesInItsElement(t *testing.T) {
	_, logs, _ := runJS(t, page(fragmentContextHelpers+`
		console.log('table='+tree(el('table', '<tr><td>1</td></tr>')));
		console.log('tbody='+tree(el('tbody', '<tr><td>1</td><td>2</td></tr>')));
		console.log('tr='+tree(el('tr', '<td>1</td><td>2</td>')));
		console.log('div='+tree(el('div', '<tr><td>1</td></tr>')));
		console.log('textarea='+tree(el('textarea', '<b>x</b> &amp;')));
		console.log('style='+tree(el('style', 'a > b{content:"<i>"}')));
		console.log('template='+tree(el('template', '<tr><td>1</td></tr>').content));
		document.body.innerHTML = '<svg><g id="g"></g></svg>';
		var g = document.getElementById('g');
		g.innerHTML = '<path/><rect/>';
		console.log('g='+tree(g));
	`))
	mustHave(t, logs,
		"table=tbody(tr(td(1)))",
		"tbody=tr(td(1) td(2))",
		"tr=td(1) td(2)",
		"div=1",
		"textarea=<b>x</b> &",
		`style=a > b{content:"<i>"}`,
		"template=tr(td(1))",
		"g=path rect")
}

// insertAdjacentHTML parses in the element for a position inside it, in its
// parent for a position beside it.
func TestInsertAdjacentHTMLContext(t *testing.T) {
	_, logs, _ := runJS(t, page(fragmentContextHelpers+`
		function row(s) { return '<tr><td>' + s + '</td></tr>'; }
		var b = el('tbody', row('m')), r = b.firstChild;
		r.insertAdjacentHTML('beforebegin', row('a'));
		r.insertAdjacentHTML('AfterEnd', row('z'));
		b.insertAdjacentHTML('afterbegin', row('first'));
		b.insertAdjacentHTML('beforeend', row('last'));
		r.insertAdjacentHTML('beforeend', '<td>2</td>');
		r.insertAdjacentHTML('afterbegin', '<td>0</td>');
		console.log('rows='+tree(b));

		var d = el('div', '<i></i>');
		d.firstChild.insertAdjacentHTML('afterend', row('x'));
		console.log('div='+tree(d));

		var f = document.createDocumentFragment(), i = el('i');
		f.appendChild(i);
		i.insertAdjacentHTML('beforebegin', row('x'));
		console.log('fragment='+tree(f));

		var h = document.createElement('my-host'), sr = h.attachShadow({mode: 'open'});
		sr.innerHTML = '<i></i>';
		sr.firstChild.insertAdjacentHTML('afterend', row('x'));
		console.log('shadow='+tree(sr));

		var before = document.documentElement.childNodes.length;
		document.documentElement.insertAdjacentHTML('beforeend', '<b>x</b>');
		var last = document.documentElement.lastChild;
		console.log('html='+(document.documentElement.childNodes.length - before)+' '+last.nodeName.toLowerCase()+' '+tree(last));
	`))
	mustHave(t, logs,
		"rows=tr(td(first)) tr(td(a)) tr(td(0) td(m) td(2)) tr(td(z)) tr(td(last))",
		"div=i x",
		"fragment=x i",
		"shadow=i x",
		"html=1 b x")
}

// A fragment made from a range that starts nowhere is parsed as in a body.
func TestContextualFragmentContext(t *testing.T) {
	_, logs, _ := runJS(t, page(fragmentContextHelpers+`
		console.log('range='+tree(document.createRange().createContextualFragment('<tr><td>1</td></tr><b>x</b>')));
	`))
	mustHave(t, logs, "range=1 b(x)")
}
