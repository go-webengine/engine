package css

import (
	"strings"
	"testing"

	"github.com/go-webengine/engine/dom"
)

const scopePage = `<html id=h><body id=b><div id=d class="x&amp;y"><p id=p><i id=i></i></p></div></body></html>`

// scopeMatches returns the ids of the elements of root that selector matches
// with ":scope" standing for the element of id scope, or unbound when empty.
func scopeMatches(t *testing.T, root *dom.Node, scope, selector string) string {
	t.Helper()
	var all []*dom.Node
	byID := map[string]*dom.Node{}
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		if n.Type == dom.Element {
			all = append(all, n)
			byID[n.ID()] = n
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	sels := ParseSelectorList(selector)
	if len(sels) == 0 {
		t.Fatalf("%q is not understood", selector)
	}
	var ids []string
	for _, n := range all {
		for _, s := range sels {
			if scope != "" {
				s = s.InScope(byID[scope])
			}
			if s.Matches(n) {
				ids = append(ids, n.ID())
				break
			}
		}
	}
	return strings.Join(ids, " ")
}

func TestScopeMatching(t *testing.T) {
	root := mustParse(t, scopePage)
	for _, c := range []struct{ scope, selector, want string }{
		{"", ":scope", "h"},
		{"", "&", "h"},
		{"", ":scope > body", "b"},
		{"", "[id]:not(:scope)", "b d p i"},
		{"d", ":scope", "d"},
		{"d", ":scope > *", "p"},
		{"d", ":scope *", "p i"},
		{"d", "div:scope", "d"},
		{"d", "p:scope", ""},
		{"d", ":scope#d", "d"},
		{"d", "*:scope", "d"},
		{"d", "#p:not(:scope)", "p"},
		{"p", "#p:not(:scope)", ""},
		{"p", ":has(> :scope)", "d"},
		{"d", "&", "d"},
		{"d", "& &", ""},
		{"d", "&& > p", "p"},
		{"d", "div&", "d"},
		{"d", "&#d", "d"},
		{"d", "&#p", ""},
		{"d", "&:not(p)", "d"},
		{"d", ":not(p)&", "d"},
		{"d", "&:hover", ""},
		{"d", ":is(&, #i)", "d i"},
		// An escaped "&" belongs to the class name.
		{"p", `.x\&y`, "d"},
		{"p", `.x\&y&`, ""},
		{"d", `.x\&y&`, "d"},
		{"d", `[class="x&y"]`, "d"},
		{"p", `[class="x&y"]`, "d"},
	} {
		if got := scopeMatches(t, root, c.scope, c.selector); got != c.want {
			t.Errorf("%q in scope %q matches %q, want %q", c.selector, c.scope, got, c.want)
		}
	}
}

// TestScopeIsNoElement: nothing is the scope of a fragment.
func TestScopeIsNoElement(t *testing.T) {
	p := el("p", "p", "")
	f := &dom.Node{Type: dom.Element, Tag: "#fragment", Children: []*dom.Node{p}}
	p.Parent = f
	for _, selector := range []string{":scope", ":scope > p", "& > p"} {
		s := ParseSelectorList(selector)[0].InScope(f)
		if s.Matches(p) || s.Matches(f) {
			t.Errorf("%q matches in a fragment", selector)
		}
	}
}

// TestInScopeLeavesTheSelector: a selector can be used for several scopes.
func TestInScopeLeavesTheSelector(t *testing.T) {
	root := mustParse(t, scopePage)
	html := dom.Find(root, "html")
	p := dom.Find(root, "p")
	for _, selector := range []string{":scope", ":is(html):scope", ":root:not(:not(:scope))"} {
		s := ParseSelectorList(selector)[0]
		s.InScope(p)
		if !s.Matches(html) || s.Matches(p) {
			t.Errorf("%q changed", selector)
		}
	}
	s := ParseSelectorList("html:has(> :scope), body:has(> :scope)")[1]
	s.InScope(dom.Find(root, "div"))
	if s.Matches(dom.Find(root, "body")) {
		t.Error("the argument of :has() changed")
	}
}

func TestInScopeOfADocumentIsTheRootElement(t *testing.T) {
	root := mustParse(t, scopePage)
	if root.Type != dom.Document {
		t.Fatalf("the parsed page is a node of type %v, want a document", root.Type)
	}
	s := ParseSelectorList(":scope")[0].InScope(root)
	if !s.Matches(dom.Find(root, "html")) {
		t.Error("the root element is not matched")
	}
	if s.Matches(dom.Find(root, "body")) {
		t.Error("an element below the root is matched")
	}
}

func TestScopeSpecificity(t *testing.T) {
	for selector, want := range map[string][3]int{
		":scope":    {0, 1, 0},
		"p:scope":   {0, 1, 1},
		"#a:scope":  {1, 1, 0},
		"&":         {0, 0, 0},
		"p&":        {0, 0, 1},
		".a&:hover": {0, 2, 0},
		"&:scope":   {0, 1, 0},
	} {
		a, b, c := ParseSelectorList(selector)[0].parts[0].specificity()
		if got := [3]int{a, b, c}; got != want {
			t.Errorf("%q has specificity %v, want %v", selector, got, want)
		}
	}
}

// TestNestingWeighsNothingInTheCascade: outside of a nested rule "&" has no
// specificity, so a type selector wins over it whatever the order.
func TestNestingWeighsNothingInTheCascade(t *testing.T) {
	for _, sheet := range []string{
		"& { width: 7px } html { width: 9px }",
		"html { width: 9px } & { width: 7px }",
		"& { width: 7px } & { width: 9px }",
	} {
		root, styles := parseAndCascade(t, `<html><head><style>`+sheet+`</style></head><body></body></html>`)
		if got := styles[dom.Find(root, "html")].Width; got != (Length{Px: 9}) {
			t.Errorf("%s: the root element has width %v, want 9px", sheet, got)
		}
	}
}

// TestMisspelledScopeMatchesNothing: a compound that is not valid CSS does not
// become a selector of the root element because it holds ":scope" or "&".
func TestMisspelledScopeMatchesNothing(t *testing.T) {
	root := mustParse(t, scopePage)
	html := dom.Find(root, "html")
	matches := func(selector string) bool {
		for _, s := range ParseSelectorList(selector) {
			if s.Matches(html) {
				return true
			}
		}
		return false
	}
	for _, selector := range []string{"&html", "ht&ml", "&*", "::scope", ":scope(div)", "html::scope", "&::scope"} {
		if matches(selector) {
			t.Errorf("%q matches the root element", selector)
		}
	}
	for _, selector := range []string{"&", "&&", "html&", "*&", "html:scope", "&:scope", "&:not(p)", ":is(html)&"} {
		if !matches(selector) {
			t.Errorf("%q does not match the root element", selector)
		}
	}
}

// TestScopeInStylesheet: ":scope" is the root element in a stylesheet, and a
// rule nested in another one, which is not supported, does not leak out of it.
func TestScopeInStylesheet(t *testing.T) {
	root, styles := parseAndCascade(t, `<html><head><style>
		:scope { width: 9px }
		.a { color: rgb(1, 2, 3); & .b { width: 7px } &:not(.c) { width: 7px } }
	</style></head><body><p class="b">x</p></body></html>`)
	if got := styles[dom.Find(root, "html")].Width; got != (Length{Px: 9}) {
		t.Errorf("the root element has width %v, want 9px", got)
	}
	if got := styles[dom.Find(root, "p")].Width; got == (Length{Px: 7}) {
		t.Error("a nested rule reaches <p>")
	}
}
