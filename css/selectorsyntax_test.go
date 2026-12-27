package css

import (
	"strings"
	"testing"
)

var validSelectors = []string{
	// Type, universal, class and id selectors, and combinators.
	"*", "a", "a,b", " a , b ", "a b", "a>b", "a > b", "a+b", "a ~ b", "a || b", "a||b", "a|||b",
	".foo.bar", "a#b.c", "#-a", "#--", "--x", "é", ".\u00a0", "a/**/.b", "a/**/ /**/b", "/* a */ b", "a/*",
	"*|a", "|a", "*|*", "|*",

	// The nesting selector.
	"&", "&&", "& > li", "li:not(& > li)", "div&", "&.a", "&::before", "a &",

	// Escapes.
	`:\68 over`, `:hove\72`, `#\31 a`, `#\31`, `.\000031a`, `.a\:b`, `\`, `-\61`, ".\\61\r\nb", "a\x00",

	// Attribute selectors.
	"[a]", "[ a ]", "[a=b]", `[a="b"]`, "[a='b' ]", "[a~=b]", "[a|=b]", "[a^=b]", "[a$=b]", "[a*=b]",
	`[a="b"i]`, "[a=b i]", "[a=b S]", "[*|a]", "[|a]", `[a="]"]`, `[a="\""]`, "[a=\"b\\\nc\"]", "[a=\"b\\\r\nc\"]",

	// What the end of the input leaves open is closed.
	"[a", "[a=b", `[a="b`, `[a="b\`, ":not(a", ":is(", ":is(a", `:is("`, `:is(\`, ":nth-child(2n+1", ":lang(fr",

	// Pseudo-classes.
	":root", ":ROOT", "a:hover", ":not(a)", ":not( a , b )", ":not(a b)", ":not(:not(a))", ":host", ":host(.a)",
	":host( .a )", ":host-context(.a)", ":has(a)", ":has(> a, + b)", ":not(:has(a))", ":dir(rtl)", ":state(x)",
	`:lang(fr, "en")`, ":heading", ":heading(1, 2)", ":current(p)", ":-webkit-any-link",
	":window-inactive",

	// Forgiving lists.
	":is()", ":where()", ":is(::before, 1x)", ":is([a='('], {[()]})", ":has(:is(:has(a)))", ":is(/*)*/)",

	// An+B.
	":nth-child(1)", ":nth-child(+1)", ":nth-child(-1)", ":nth-child(n)", ":nth-child(-n+3)", ":nth-child(2N)",
	":nth-child(2n+1)", ":nth-child(2n + 1)", ":nth-child(2n -1)", ":nth-child(n- 1)", ":nth-child(n-1)",
	":nth-child( odd )", ":nth-child(EVEN)", ":nth-child(+n)", ":nth-of-type(2)", ":nth-last-of-type(n)",
	":nth-child(2n + 1 of .a)", ":nth-child(2n of .a, b)", ":nth-last-child(odd of a)",

	// Pseudo-elements.
	"::before", ":before", "a::after", "::slotted(a)", "::slotted( a )", "::slotted(a)::before", "::part(a b)", "::part( a )",
	"::part(a)::before", "::part(a):hover", "::before::marker", "::before:hover", "::highlight(x)", "::cue(b)",
	"::cue", "::placeholder", "::details-content", "::view-transition-group(*)", "::-webkit-foo", "::before ",
	"::-webkit-scrollbar-thumb:horizontal", "::-webkit-scrollbar::-webkit-scrollbar-thumb",

	// Read off the pages in this repository's tests.
	"[data-auto-scaling]>[data-fit-content]", ":root > b", ":not(:root)",
}

var invalidSelectors = []string{
	// Nothing, or something missing.
	"", " ", "/**/", ",", "div,", ",div", "a,,b", ">", ">*", "a >", "a > > b", "div ++ a, p", "div ~~ a, p", "a || || b",
	".", "#", ". a", "# a", ".5cm", "..test", ".foo..quux", ".bar.", "#1a", "1a", "-", "-1", ".-1",

	// A type selector comes before the nesting selector, not after it.
	"&div", "&*", "::before&",

	// No name.
	"a:(b)", "a::(b)", "::-webkit-scrollbar::", "::-webkit-scrollbar:",

	// Characters no selector holds.
	"[", "]", "(", ")", "{", "}", "<", "div % a, p", "a!", "a;b", "a)", "a]", "a*", ".a*", "a{}", "$|div", "^|div",
	"\\\na", "\\\fa", "a\\\n", `"a"`,

	// Undeclared namespaces.
	"ns|div", "ns|*", ":not(ns|div)", "[ns|a]", "*|", "|",

	// Attribute selectors.
	"[]", "[*]", "[*=test]", "[*|*=test]", "[class= space unquoted ]", "[a=1]", "[a=]", "[a==b]", "[a!=b]", "[a b]",
	"[a=b x]", "[a=b i i]", `[a="b"x]`, "[a='b'], ::nope", "[a=\"b\nc\"]", "[a~b]", "[1]", "[a=b)", "[a)",

	// Unknown names, and functions with the wrong arguments.
	"div:example", "div::example", ":visible", "div:visible", ":eq(1)", ":contains(a)", ":", "::", ": before",
	":::before", ":: before", "::before()", "::slotted", "::highlight", "::-webkit-foo()", ":hover()", ":not",
	":horizontal", ":not()", ":not( )", ":not(a,)", ":not(1)", ":not(a]", ":not(> a)", ":has()", ":has", ":has(> )",
	":has(*,:jqfake)", ":host()", ":host(a b)", ":host(a, b)", ":dir()", ":dir(a b)", ":lang()", ":lang(fr,)",
	":lang(1)", ":state(1)", ":heading()", ":current()", "::slotted()", "::slotted(a b)", "::part()", "::part(1)",
	"::highlight()", "::cue()", "::view-transition-group()", "::part(a, b)",

	// Forgiving lists still need their brackets and strings.
	":is([)", ":is(])", ":is(\"\n\")", ":is(a))",

	// :has() inside :has().
	":has(:has(a))", ":has(:not(:has(a)))", ":has(:nth-child(1 of :has(a)))",

	// An+B.
	":nth-child()", ":nth-child", ":nth-child(+ n)", ":nth-child(+ 1)", ":nth-child(n+)", ":nth-child(1.5)",
	":nth-child(foo)", ":nth-child(2n 1)", ":nth-child(2n + -1)", ":nth-child(2n+1x)", ":nth-child(1-)",
	":nth-child(1\\61)", ":nth-child(+odd)", ":nth-child(1 of)", ":nth-child(1 or a)", ":nth-of-type(1 of a)",

	// Pseudo-elements where none may be.
	"a::before b", "a::before > b", "::before.a", "::before#a", "::before[a]", "::before::after", "::before:empty",
	"::part(a):first-child", ":not(::before)", ":has(::before)", ":host(::before)", "::slotted(::before)",
	":not(:before)", "::before::before", "::before::-webkit-scrollbar",
}

func TestValidSelectorList(t *testing.T) {
	for _, s := range validSelectors {
		if !ValidSelectorList(s) {
			t.Errorf("%q is refused, want it valid", s)
		}
	}
	for _, s := range invalidSelectors {
		if ValidSelectorList(s) {
			t.Errorf("%q is accepted, want it invalid", s)
		}
	}
}

// The parser recurses once per nested list, on input a page controls.
func TestSelectorNestingIsBounded(t *testing.T) {
	for _, function := range []string{":not(", ":host(", ":nth-child(1 of "} {
		if s := strings.Repeat(function, maxSelectorNesting) + "a"; !ValidSelectorList(s) {
			t.Errorf("%d levels of %q are refused", maxSelectorNesting, function)
		}
		if s := strings.Repeat(function, maxSelectorNesting+1) + "a"; ValidSelectorList(s) {
			t.Errorf("%d levels of %q are accepted", maxSelectorNesting+1, function)
		}
	}
	if s := ":is(" + strings.Repeat("(", 1<<20); !ValidSelectorList(s) {
		t.Error("brackets in a forgiving list are not parsed, so they have no bound")
	}
}

// A colon without a name consumes nothing after itself: what follows is not its
// argument.
func TestPseudoStopsWhereItsNameIsMissing(t *testing.T) {
	for s, want := range map[string]int{"(b)": 0, ":(b)": 1, "": 0, " a": 0} {
		p := &selectorSyntax{s: s}
		if element, ok := p.pseudo(listRules{pseudoElements: true}, ""); element != "" || ok || p.i != want {
			t.Errorf("after a colon, %q gives %q, %v and stops at %d, want nothing and %d", s, element, ok, p.i, want)
		}
	}
}

// FuzzValidSelectorList: the validator ends without a panic on any input, and
// what it accepts stays valid in a list, in a forgiving list and after white
// space.
func FuzzValidSelectorList(f *testing.F) {
	for _, s := range validSelectors {
		f.Add(s)
	}
	for _, s := range invalidSelectors {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		valid := ValidSelectorList(s)
		if got := ValidSelectorList(" " + s); got != valid {
			t.Fatalf("%q: valid = %v, after a space %v", s, valid, got)
		}
		if got := ValidSelectorList("a," + s); got != valid {
			t.Fatalf("%q: valid = %v, second in a list %v", s, valid, got)
		}
		if valid && !ValidSelectorList(":is("+s) {
			t.Fatalf("%q is valid, but not inside :is()", s)
		}
	})
}
