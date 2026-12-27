package dom

import "testing"

// holding returns an element of the given tag around children.
func holding(tag string, children ...*Node) *Node {
	n := NewElement(tag)
	for _, c := range children {
		AppendChild(n, c)
	}
	return n
}

// The text of these elements is source, not markup: a browser gives it back as
// it stands.
func TestSerializeRawText(t *testing.T) {
	const src = "a > b && c < \"d\" 'e'\u00a0"
	for _, tag := range []string{
		"style", "script", "xmp", "iframe", "noembed", "noframes", "plaintext", "noscript",
	} {
		n := holding(tag, NewText(src))
		if got := InnerHTML(n); got != src {
			t.Errorf("InnerHTML(%s) = %q, want %q", tag, got, src)
		}
		want := "<" + tag + ">" + src + "</" + tag + ">"
		if got := OuterHTML(n); got != want {
			t.Errorf("OuterHTML(%s) = %q, want %q", tag, got, want)
		}
		if got := InnerHTML(holding("div", n)); got != want {
			t.Errorf("InnerHTML(div around %s) = %q, want %q", tag, got, want)
		}
	}
}

// Everywhere else the characters that would be read as markup are escaped, and
// only those: quotes stand as they are.
func TestSerializeEscapedText(t *testing.T) {
	const src = "a > b && c < \"d\" 'e'\u00a0f\u00e9"
	const want = "a &gt; b &amp;&amp; c &lt; \"d\" 'e'&nbsp;f\u00e9"
	for _, tag := range []string{"div", "p", "textarea", "title", "pre", "option"} {
		if got := InnerHTML(holding(tag, NewText(src))); got != want {
			t.Errorf("InnerHTML(%s) = %q, want %q", tag, got, want)
		}
	}
	if got := OuterHTML(NewText(src)); got != want {
		t.Errorf("OuterHTML(text on its own) = %q, want %q", got, want)
	}
	// Only the parent counts: an element between the text and the raw one
	// holds ordinary text.
	if got, want := InnerHTML(holding("noscript", holding("b", NewText("1<2")))), "<b>1&lt;2</b>"; got != want {
		t.Errorf("InnerHTML(noscript around b) = %q, want %q", got, want)
	}
}

// The pieces around an escaped character are all kept, wherever it stands.
func TestSerializeEscapePositions(t *testing.T) {
	for src, want := range map[string]string{
		"":                 "",
		"plain":            "plain",
		"&":                "&amp;",
		"&x":               "&amp;x",
		"x&":               "x&amp;",
		"<<":               "&lt;&lt;",
		"\u00a0":           "&nbsp;",
		"\u00a0\u00a0x":    "&nbsp;&nbsp;x",
		"\u00c2\u00a1":     "\u00c2\u00a1", // neighbours of U+00A0 in UTF-8
		"\u00e0":           "\u00e0",       // its last byte is that of U+00A0
		"x\xc2":            "x\xc2",        // cut in the middle of a character
		"&amp;":            "&amp;amp;",
		"\u65e5<\u672c>z&": "\u65e5&lt;\u672c&gt;z&amp;",
	} {
		if got := OuterHTML(NewText(src)); got != want {
			t.Errorf("text %q = %q, want %q", src, got, want)
		}
	}
}

// In an attribute the double quote is escaped as well, and nothing is raw.
func TestSerializeAttributes(t *testing.T) {
	for _, tag := range []string{"div", "style"} {
		n := NewElement(tag)
		n.Attr = map[string]string{"title": "\"a\" 'b' <c> & \u00a0"}
		want := "<" + tag + " title=\"&quot;a&quot; 'b' &lt;c&gt; &amp; &nbsp;\"></" + tag + ">"
		if got := OuterHTML(n); got != want {
			t.Errorf("OuterHTML(%s) = %q, want %q", tag, got, want)
		}
	}
}

// An svg <style> is parsed as ordinary text, so it is written as such; HTML
// inside a foreignObject is HTML again.
func TestSerializeForeignText(t *testing.T) {
	for _, src := range []string{
		"<svg><style>a &gt; b</style></svg>",
		"<svg><g><style>a &gt; b</style></g></svg>",
		"<math><style>a &gt; b</style></math>",
		"<svg><desc><style>a > b</style></desc></svg>",
		"<svg></svg><style>a > b</style>",
	} {
		nodes, err := ParseFragment(src)
		if err != nil {
			t.Fatal(err)
		}
		if got := InnerHTML(holding("div", nodes...)); got != src {
			t.Errorf("%q reads back as %q", src, got)
		}
	}
}

// Reading a page and writing it back, as many scripts do, changes nothing more
// the second time.
func TestSerializeRoundTrip(t *testing.T) {
	for _, src := range []string{
		`<style>ul > li{content:"a"}</style>`,
		`<script>if (a < b && c) x = "</" + "p>";</script>`,
		`<noscript><p>no "script"</p></noscript>`,
		`<iframe><b>old & new</b></iframe>`,
		`<xmp><i>shown</i></xmp>`,
		`<p title="it's &quot;so&quot;">it's "quoted" &amp; 1 &lt; 2&nbsp;!</p>`,
		`<textarea>a &lt;b&gt;</textarea>`,
	} {
		n := NewElement("div")
		for pass := 1; pass <= 2; pass++ {
			if err := SetInnerHTML(n, src); err != nil {
				t.Fatal(err)
			}
			if got := InnerHTML(n); got != src {
				t.Errorf("pass %d: %q reads back as %q", pass, src, got)
			}
		}
	}
}
