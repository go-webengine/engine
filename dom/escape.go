// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import "strings"

// rawTextElements are the HTML elements whose text the parser reads as it is
// written, without character references: escaping it would change it.
// <noscript> is one of them because pages run with scripting enabled.
var rawTextElements = map[string]bool{
	"iframe": true, "noembed": true, "noframes": true, "noscript": true,
	"plaintext": true, "script": true, "style": true, "xmp": true,
}

// holdsRawText reports whether the text children of n are serialized as they
// are. In a drawing or a formula, <style> and <script> are ordinary elements
// for the parser, and their text is escaped like any other.
func holdsRawText(n *Node) bool {
	return n != nil && rawTextElements[n.Tag] && foreignNamespace(n) == ""
}

// escape writes s into sb with the characters that HTML source cannot hold as
// they are replaced by character references. A double quote is replaced in an
// attribute value only.
//
// See https://html.spec.whatwg.org/multipage/parsing.html#escapingString
func escape(sb *strings.Builder, s string, attribute bool) {
	last := 0
	for i := skipPlain(s, 0); i < len(s); i = skipPlain(s, i) {
		ref, width := "", 1
		switch s[i] {
		case '&':
			ref = "&amp;"
		case '<':
			ref = "&lt;"
		case '>':
			ref = "&gt;"
		case '"':
			if attribute {
				ref = "&quot;"
			}
		case '\xc2': // The first byte of a no-break space.
			if strings.HasPrefix(s[i:], "\u00a0") {
				ref, width = "&nbsp;", len("\u00a0")
			}
		}
		if ref != "" {
			sb.WriteString(s[last:i])
			sb.WriteString(ref)
			last = i + width
		}
		i += width
	}
	sb.WriteString(s[last:])
}

// mayEscape holds the bytes that start what escape may replace.
var mayEscape = [256]bool{'&': true, '<': true, '>': true, '"': true, '\xc2': true}

// skipPlain returns the index of the first byte of s, from i on, that escape
// has to look at, len(s) if there is none.
func skipPlain(s string, i int) int {
	for i < len(s) && !mayEscape[s[i]] {
		i++
	}
	return i
}
