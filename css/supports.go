// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import "strings"

// supportsConditionHolds evaluates @supports for colour declarations. Tailwind
// probes color-mix(in lab,...) before using a mix in a different space, and
// postcss-preset-env gates its native light-dark() and its fallback on opposite
// answers to the same test. Other features still test false.
func supportsConditionHolds(cond string) bool {
	return supportsCondition(strings.ToLower(trimCSSSpace(cond)), 0)
}

// CSS Conditional Rules 3 §6 allows one negated term or a sequence joined
// by a single kind of operator per level. Even when the result is already
// known, consume the remaining terms to reject a malformed condition.
func supportsCondition(cond string, depth int) bool {
	const maxSupportsDepth = 64
	if depth > maxSupportsDepth {
		return false
	}
	// Reuse the selector tokenizer for CSS identifiers and whitespace.
	p := selectorSyntax{s: cond}
	negate := false
	var op string
	var holds bool
	for {
		// An unknown function such as selector(...) is a false term. Skip
		// its entire argument, including quoted parentheses, before looking
		// for the next operator.
		name, function := p.ident()
		if name == "not" && op == "" && p.space() {
			negate = true
			_, function = p.ident()
		}
		if p.at(0) != '(' {
			return false
		}
		end, ok := matchParenQuoted(cond, p.i)
		if !ok {
			return false
		}
		term := !function && supportsInParens(trimCSSSpace(cond[p.i+1:end]), depth)
		p.i = end + 1
		p.space()
		if negate {
			return p.i == len(cond) && !term
		}
		switch op {
		case "and":
			holds = holds && term
		case "or":
			holds = holds || term
		default:
			holds = term
		}
		if p.i == len(cond) {
			return holds
		}
		next, ok := p.ident()
		if !ok || !p.space() || (next != "and" && next != "or") || (op != "" && next != op) {
			return false
		}
		op = next
	}
}

func supportsInParens(inner string, depth int) bool {
	property, value, ok := strings.Cut(inner, ":")
	if !ok || trimCSSSpace(property) != "color" {
		return supportsCondition(inner, depth+1)
	}
	// Feature detection is independent of the active colour scheme. Check
	// both alternatives when light-dark() is present, using the same
	// substitution and colour parser as the cascade.
	for _, dark := range []bool{false, true} {
		resolved, ok := resolveDeclValueScheme("color", value, nil, dark)
		if !ok {
			return false
		}
		if _, ok := parseColor(resolved); !ok {
			return false
		}
		if resolved == value {
			break
		}
	}
	return true
}
