package css

import (
	"strings"
	"unicode/utf8"
)

// maxSelectorNesting bounds how deep functional pseudo-classes may hold
// selector lists that are parsed in turn (`:not(:not(…))`). A selector is
// page-controlled, and each level costs a stack frame of the parser.
const maxSelectorNesting = 256

// ValidSelectorList reports whether s is a valid list of complex selectors, by
// the grammar of Selectors 4 §16 (https://www.w3.org/TR/selectors-4/#grammar).
//
// [ParseSelectorList] keeps what this engine can match and skips the rest, so
// an empty result does not say whether s was malformed or merely out of the
// engine's reach. The DOM needs that difference: querySelector, matches and
// closest throw on the first and answer "no match" on the second.
//
// One invalid selector makes the whole list invalid (§3.9), except inside
// :is() and :where(). Pseudo-classes and pseudo-elements must be ones a
// standard defines, or one of the vendor spellings browsers still accept. A
// namespace prefix is invalid, since no selector given to the DOM declares any.
// What the end of the input leaves open (a bracket, a string) is closed, as CSS
// Syntax 3 does (https://www.w3.org/TR/css-syntax-3/).
func ValidSelectorList(s string) bool {
	// A NUL reads as U+FFFD, which may stand in a name (CSS Syntax 3 §3.3).
	p := &selectorSyntax{s: strings.ReplaceAll(s, "\x00", "\uFFFD")}
	return p.list(listRules{pseudoElements: true}) && p.i == len(p.s)
}

// listRules says what a nested selector list may hold.
type listRules struct {
	relative       bool // each selector may start with a combinator, as in :has()
	pseudoElements bool // pseudo-elements are allowed
	inHas          bool // somewhere inside :has(), which cannot be nested
	depth          int
}

// selectorSyntax is a recursive-descent recogniser. Each method consumes what
// it recognises and returns false on input the grammar refuses.
type selectorSyntax struct {
	s string
	i int
}

// at returns the byte n places ahead, or 0 past the end.
func (p *selectorSyntax) at(n int) byte {
	if p.i+n < len(p.s) {
		return p.s[p.i+n]
	}
	return 0
}

// eat consumes lit if it comes next.
func (p *selectorSyntax) eat(lit string) bool {
	if !strings.HasPrefix(p.s[p.i:], lit) {
		return false
	}
	p.i += len(lit)
	return true
}

// comments skips comments, which separate tokens without being white space.
func (p *selectorSyntax) comments() {
	for p.eat("/*") {
		end := strings.Index(p.s[p.i:], "*/")
		if end < 0 {
			p.i = len(p.s)
			return
		}
		p.i += end + 2
	}
}

// space skips white space and comments, and reports whether there was any
// white space.
func (p *selectorSyntax) space() bool {
	found := false
	for {
		p.comments()
		if !isSelectorSpace(p.at(0)) {
			return found
		}
		found = true
		p.i++
	}
}

func isSelectorSpace(c byte) bool {
	return c == ' ' || c == '\t' || isSelectorNewline(c)
}

func isSelectorNewline(c byte) bool {
	return c == '\n' || c == '\r' || c == '\f'
}

// close ends a bracket or a function: at its closer, or at the end of input.
func (p *selectorSyntax) close(closer string) bool {
	p.space()
	return p.i == len(p.s) || p.eat(closer)
}

// escapeAt reports whether a valid escape starts n places ahead: a backslash
// not followed by a newline.
func (p *selectorSyntax) escapeAt(n int) bool {
	return p.at(n) == '\\' && !isSelectorNewline(p.at(n+1))
}

func isNameStart(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '_' || c >= utf8.RuneSelf
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// ident consumes an identifier and returns it lowercased, with its escapes
// resolved.
func (p *selectorSyntax) ident() (string, bool) {
	switch c := p.at(0); {
	case isNameStart(c), p.escapeAt(0):
	case c == '-' && (p.at(1) == '-' || isNameStart(p.at(1)) || p.escapeAt(1)):
	default:
		return "", false
	}
	var name strings.Builder
	for {
		c := p.at(0)
		switch {
		case isNameStart(c), isDigit(c), c == '-':
			name.WriteByte(c)
			p.i++
		case p.escapeAt(0):
			p.i++
			name.WriteRune(p.escape())
		default:
			return strings.ToLower(name.String()), true
		}
	}
}

// escape consumes the rest of an escape, after its backslash.
func (p *selectorSyntax) escape() rune {
	var r rune
	n := 0
	for ; n < 6; n++ {
		d := strings.IndexByte("0123456789abcdef", p.at(0)|0x20)
		// |0x20 lowercases letters and maps the control characters 0x10-0x19
		// onto digits, which are not hexadecimal digits.
		if d < 0 || p.at(0) < '0' {
			break
		}
		r = r<<4 | rune(d)
		p.i++
	}
	if n > 0 {
		if !p.eat("\r\n") && isSelectorSpace(p.at(0)) {
			p.i++
		}
		return r
	}
	r, size := utf8.DecodeRuneInString(p.s[p.i:])
	p.i += size
	return r
}

// str consumes a quoted string. The end of the input closes it; a newline
// breaks it.
func (p *selectorSyntax) str() bool {
	quote := p.at(0)
	if quote != '"' && quote != '\'' {
		return false
	}
	p.i++
	for p.i < len(p.s) {
		c := p.s[p.i]
		p.i++
		switch {
		case c == quote:
			return true
		case c == '\\' && p.i < len(p.s):
			if !p.eat("\r\n") {
				p.i++
			}
		case isSelectorNewline(c):
			return false
		}
	}
	return true
}

// list consumes a comma-separated list, up to a closing parenthesis or the end.
func (p *selectorSyntax) list(rules listRules) bool {
	for {
		p.space()
		if rules.relative && p.combinator() {
			p.space()
		}
		if !p.complex(rules) {
			return false
		}
		if !p.eat(",") {
			return true
		}
	}
}

// combinator consumes a combinator other than white space.
func (p *selectorSyntax) combinator() bool {
	return p.eat(">") || p.eat("+") || p.eat("~") || p.eat("||")
}

// complex consumes compound selectors joined by combinators, and the white
// space after them.
func (p *selectorSyntax) complex(rules listRules) bool {
	for {
		pseudoElement, ok := p.compound(rules)
		if !ok {
			return false
		}
		spaced := p.space()
		if c := p.at(0); p.i == len(p.s) || c == ',' || c == ')' {
			return true
		}
		// A pseudo-element ends its selector: nothing descends from it.
		if pseudoElement || !p.combinator() && !spaced {
			return false
		}
		p.space()
	}
}

// compound consumes one compound selector with its pseudo-elements, and
// reports whether it had any. Every nested list comes back here, so this is
// where the nesting is bounded.
func (p *selectorSyntax) compound(rules listRules) (pseudoElement, ok bool) {
	if rules.depth > maxSelectorNesting {
		return false, false
	}
	some, ok := p.typeSelector()
	if !ok {
		return false, false
	}
	last := "" // the pseudo-element the next simple selector would apply to
	for {
		p.comments()
		if last == "" && p.eat("&") { // the nesting selector
			some = true
			continue
		}
		switch c := p.at(0); {
		case c == ':':
			p.i++
			name, valid := p.pseudo(rules, last)
			if !valid {
				return false, false
			}
			if name != "" {
				last = name
			}
		case last != "" && (c == '#' || c == '.' || c == '['):
			return false, false
		case c == '#', c == '.':
			p.i++
			if _, named := p.ident(); !named {
				return false, false
			}
		case c == '[':
			p.i++
			if !p.attribute() {
				return false, false
			}
		default:
			return last != "", some
		}
		some = true
	}
}

// typeSelector consumes an optional type or universal selector. It fails on a
// namespace prefix, declared nowhere.
func (p *selectorSyntax) typeSelector() (found, ok bool) {
	name := func() bool {
		if p.eat("*") {
			return true
		}
		_, named := p.ident()
		return named
	}
	start := p.i
	found = name()
	p.comments()
	if p.at(0) != '|' || p.at(1) == '|' {
		return found, true
	}
	// `*|` is any namespace and a bare `|` is none; both need no declaration.
	if found && p.s[start] != '*' {
		return false, false
	}
	p.i++
	p.comments()
	return true, name()
}

// attribute consumes an attribute selector, after its opening bracket.
func (p *selectorSyntax) attribute() bool {
	p.space()
	if p.eat("*") {
		p.comments()
		if !p.eat("|") {
			return false
		}
	} else {
		p.eat("|")
	}
	p.comments()
	if _, named := p.ident(); !named {
		return false
	}
	p.space()
	if p.i == len(p.s) || p.at(0) == ']' {
		return p.close("]")
	}
	if c := p.at(0); c != '=' {
		if strings.IndexByte("~|^$*", c) < 0 {
			return false
		}
		p.i++
	}
	if !p.eat("=") {
		return false
	}
	p.space()
	if _, named := p.ident(); !named && !p.str() {
		return false
	}
	p.space()
	if flag, given := p.ident(); given && flag != "i" && flag != "s" {
		return false
	}
	return p.close("]")
}

// pseudo consumes a pseudo-class or a pseudo-element, after its first colon,
// applied to the pseudo-element on, if any. It returns the name of a
// pseudo-element, and "" for a pseudo-class. Without a name it stops where the
// name is missing.
func (p *selectorSyntax) pseudo(rules listRules, on string) (element string, ok bool) {
	double := p.eat(":")
	name, ok := p.ident()
	if !ok {
		return "", false
	}
	function := p.eat("(")
	if !double && !legacyPseudoElements[name] {
		return "", p.pseudoClass(name, function, rules, on)
	}
	if !rules.pseudoElements || !pseudoElementMayFollow(on, name) {
		return "", false
	}
	if !function {
		// Browsers accept any -webkit- name that is not a function, and
		// Selectors 4 requires it of all of them for compatibility.
		return name, isPseudoElement(name) && name != "slotted" && name != "highlight" ||
			plainPseudoElements[name] || strings.HasPrefix(name, "-webkit-")
	}
	switch name {
	case "slotted":
		p.space()
		if _, found := p.compound(listRules{depth: rules.depth + 1}); !found {
			return "", false
		}
	case "cue", "cue-region":
		if !p.list(listRules{depth: rules.depth + 1}) {
			return "", false
		}
	case "part":
		if !p.idents(true) {
			return "", false
		}
	case "highlight", "picker":
		if !p.idents(false) {
			return "", false
		}
	case "scroll-button", "view-transition-group", "view-transition-image-pair",
		"view-transition-old", "view-transition-new", "view-transition-group-children":
		return name, p.anything(true)
	default:
		return "", false
	}
	return name, p.close(")")
}

// pseudoElementMayFollow reports whether the pseudo-element name may apply to
// the pseudo-element on ("" for an element).
func pseudoElementMayFollow(on, name string) bool {
	switch on {
	case "", "slotted", "part", "details-content":
		return true
	case "before", "after":
		return name == "marker"
	}
	return strings.HasPrefix(on, "-webkit-scrollbar") && strings.HasPrefix(name, "-webkit-scrollbar")
}

// pseudoClass consumes the arguments of the pseudo-class name, if it is a
// function, and reports whether the whole is valid after the pseudo-element on.
func (p *selectorSyntax) pseudoClass(name string, function bool, rules listRules, on string) bool {
	if on != "" && structuralPseudoClasses[name] {
		return false
	}
	if !function {
		return plainPseudoClasses[name] || on != "" && scrollbarPseudoClasses[name]
	}
	inner := listRules{inHas: rules.inHas, depth: rules.depth + 1}
	switch name {
	case "is", "where", "matches", "-webkit-any", "-moz-any":
		// Forgiving lists: an invalid selector in them is dropped alone.
		return p.anything(false)
	case "not":
		return p.list(inner) && p.close(")")
	case "has":
		if rules.inHas {
			return false
		}
		inner.inHas, inner.relative = true, true
		return p.list(inner) && p.close(")")
	case "host", "host-context":
		p.space()
		_, found := p.compound(inner)
		return found && p.close(")")
	case "nth-child", "nth-last-child":
		return p.nth(&inner) && p.close(")")
	case "nth-of-type", "nth-last-of-type", "nth-col", "nth-last-col":
		return p.nth(nil) && p.close(")")
	case "dir", "state":
		return p.idents(false) && p.close(")")
	case "lang", "active-view-transition-type":
		return p.names() && p.close(")")
	case "current", "heading":
		return p.anything(true)
	}
	return false
}

// idents consumes one identifier, or several separated by white space.
func (p *selectorSyntax) idents(several bool) bool {
	p.space()
	if _, found := p.ident(); !found {
		return false
	}
	for several && p.space() {
		if _, found := p.ident(); !found {
			break
		}
	}
	return true
}

// names consumes a comma-separated list of identifiers and strings.
func (p *selectorSyntax) names() bool {
	for {
		p.space()
		if _, named := p.ident(); !named && !p.str() {
			return false
		}
		p.space()
		if !p.eat(",") {
			return true
		}
	}
}

// nth consumes the An+B notation (CSS Syntax 3 §6), then `of` and a selector
// list where of gives the rules for one.
func (p *selectorSyntax) nth(of *listRules) bool {
	p.space()
	start := p.i
	if word, _ := p.ident(); word != "odd" && word != "even" {
		p.i = start
		if !p.anPlusB() {
			return false
		}
	}
	if of == nil || !p.space() {
		return true
	}
	if word, found := p.ident(); !found || word != "of" {
		return !found
	}
	return p.list(*of)
}

// anPlusB consumes `B`, `An`, or `An+B` with optional white space around the
// second sign.
func (p *selectorSyntax) anPlusB() bool {
	sign := func() bool { return p.eat("+") || p.eat("-") }
	digits := func() bool {
		start := p.i
		for isDigit(p.at(0)) {
			p.i++
		}
		return p.i > start
	}
	sign()
	number := digits()
	if p.eat("n") || p.eat("N") {
		number = true
		after := p.i
		p.space()
		if sign() {
			p.space()
			number = digits()
		} else {
			p.i = after
		}
	}
	return number && !isNameStart(p.at(0)) && p.at(0) != '-' && p.at(0) != '\\'
}

// anything consumes the arguments of a function up to its closing parenthesis,
// checking only that brackets pair and strings end. An empty argument is
// refused where some is needed.
func (p *selectorSyntax) anything(needed bool) bool {
	p.space()
	if needed && (p.i == len(p.s) || p.at(0) == ')') {
		return false
	}
	closers := []byte{')'}
	for {
		p.comments()
		if p.i == len(p.s) {
			return true
		}
		switch c := p.s[p.i]; c {
		case '"', '\'':
			if !p.str() {
				return false
			}
			continue
		case '\\':
			p.i++
			if p.i == len(p.s) {
				return true
			}
		case '(':
			closers = append(closers, ')')
		case '[':
			closers = append(closers, ']')
		case '{':
			closers = append(closers, '}')
		case ')', ']', '}':
			last := len(closers) - 1
			if c != closers[last] {
				return false
			}
			closers = closers[:last]
		}
		p.i++
		if len(closers) == 0 {
			return true
		}
	}
}

func nameSet(names string) map[string]bool {
	set := map[string]bool{}
	for _, name := range strings.Fields(names) {
		set[name] = true
	}
	return set
}

var (
	// legacyPseudoElements may be written with a single colon.
	legacyPseudoElements = nameSet("before after first-line first-letter")

	// plainPseudoElements are the standard pseudo-elements without arguments
	// that isPseudoElement does not list, because no rule here reaches them.
	plainPseudoElements = nameSet(`
		details-content search-text checkmark picker-icon column
		scroll-marker scroll-marker-group view-transition clear-icon
		cue-region field-content field-text field-separator
		slider-fill slider-thumb slider-track color-swatch`)

	// structuralPseudoClasses depend on the element tree, where a
	// pseudo-element has no place.
	structuralPseudoClasses = nameSet(`
		root empty first-child last-child only-child
		first-of-type last-of-type only-of-type
		nth-child nth-last-child nth-of-type nth-last-of-type has`)

	// plainPseudoClasses are the pseudo-classes without arguments of Selectors
	// 4, HTML, CSS Shadow and the specifications next to them, then the vendor
	// spellings browsers accept.
	plainPseudoClasses = nameSet(`
		any-link link visited local-link target target-within target-current
		target-before target-after scope host defined has-slotted heading
		hover active focus focus-visible focus-within
		current past future playing paused seeking buffering stalled muted
		volume-locked open popover-open modal fullscreen picture-in-picture
		active-view-transition
		enabled disabled read-write read-only placeholder-shown autofill
		default checked unchecked indeterminate blank valid invalid
		in-range out-of-range required optional user-valid user-invalid
		root empty first-child last-child only-child
		first-of-type last-of-type only-of-type
		-webkit-any-link -webkit-autofill -webkit-full-screen
		-webkit-autofill-selected -webkit-full-screen-ancestor window-inactive`)

	// scrollbarPseudoClasses qualify the parts of a scroll bar, and only after
	// a pseudo-element.
	scrollbarPseudoClasses = nameSet(`
		horizontal vertical decrement increment start end double-button
		single-button no-button corner-present window-inactive`)
)
