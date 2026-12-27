package css

import (
	"slices"
	"strings"

	"github.com/go-webengine/engine/dom"
)

// A compound holding ":scope" names in its Scope field the element the
// pseudo-class stands for. Two values name no element of any document.
var (
	// scopeIsRoot is what the parser sets: with no scoping root given,
	// ":scope" stands for the root element, as ":root" does
	// (https://www.w3.org/TR/selectors-4/#the-scope-pseudo).
	scopeIsRoot = &dom.Node{}
	// scopeIsNothing is for a scoping root that is not an element.
	scopeIsNothing = &dom.Node{}
)

// inScope reports whether n is the element that ":scope" stands for in c.
func (c *compound) inScope(n *dom.Node) bool {
	if c.Scope == scopeIsRoot {
		return n.ShadowHost == nil && n.Parent != nil && elementParent(n) == nil
	}
	return n == c.Scope
}

// InScope returns s with ":scope" standing for scope, the node a script calls
// querySelector, matches or closest on; it must not be nil. s itself does not
// change.
//
// In a document ":scope" stands for the root element. In a fragment or a shadow
// root it stands for nothing. Selectors Level 4 says there that ":scope > p"
// finds the top-level p elements; web-platform-tests
// (css/selectors/scope-selector.html) wants no result, and that is what is
// done here.
func (s Selector) InScope(scope *dom.Node) Selector {
	if scope.Type == dom.Document {
		return s
	}
	if scope.Tag == "#fragment" {
		scope = scopeIsNothing
	}
	s.parts = bindScope(s.parts, scope)
	return s
}

// bindScope returns a copy of cs with every ":scope" standing for scope,
// those in the arguments of other pseudo-classes included.
func bindScope(cs []compound, scope *dom.Node) []compound {
	cs = slices.Clone(cs)
	for i := range cs {
		c := &cs[i]
		if c.Scope != nil {
			c.Scope = scope
		}
		c.Not = bindScope(c.Not, scope)
		c.HostSelector = bindScope(c.HostSelector, scope)
		c.Has = slices.Clone(c.Has)
		for j := range c.Has {
			c.Has[j].sel = &bindScope([]compound{*c.Has[j].sel}, scope)[0]
		}
	}
	return cs
}

// cutNesting removes the nesting selectors "&" of a compound whose attribute
// selectors are gone already, and reports whether there was one. An escaped
// "\&" is part of a name.
func cutNesting(s string) (string, bool) {
	var out strings.Builder
	found, escaped := false, false
	for i := 0; i < len(s); i++ {
		if s[i] == '&' && !escaped {
			found = true
			continue
		}
		escaped = s[i] == '\\' && !escaped
		out.WriteByte(s[i])
	}
	return out.String(), found
}
