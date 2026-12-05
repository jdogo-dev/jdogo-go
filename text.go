package jdogo

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// Text rules shared by the encoders. Column choices count UTF-16 code units and classify one unit at a
// time, as Java and TypeScript strings do (spec 2.3 rule 2.5): a character outside the Basic
// Multilingual Plane is two units, neither of them a letter, digit or space.

// len16 is the length of s in UTF-16 code units.
func len16(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func toUnits(s string) []uint16 { return utf16.Encode([]rune(s)) }

func fromUnits(u []uint16) string { return string(utf16.Decode(u)) }

// Java's Character.isLetter, isDigit and isWhitespace for one UTF-16 unit.
func isLetter16(u uint16) bool { return !isSurrogate(u) && unicode.IsLetter(rune(u)) }

func isDigit16(u uint16) bool { return !isSurrogate(u) && unicode.Is(unicode.Nd, rune(u)) }

func isWhitespace16(u uint16) bool {
	switch u {
	case 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x1C, 0x1D, 0x1E, 0x1F:
		return true
	case 0x00A0, 0x2007, 0x202F: // non-breaking spaces are not whitespace in Java
		return false
	}
	if isSurrogate(u) {
		return false
	}
	return unicode.In(rune(u), unicode.Zs, unicode.Zl, unicode.Zp)
}

func isSurrogate(u uint16) bool { return u >= 0xD800 && u <= 0xDFFF }

func isAsciiDigit(c byte) bool { return c >= '0' && c <= '9' }

// ------------------------------------------------------------------ quoting

// unsafeChar: characters that end a bare value (and '(' ')' inside a wrapped object).
func unsafeChar(c rune, inWrap bool) bool {
	switch c {
	case ',', '[', ']', '{', '}', '"', '\\', ';':
		return true
	case '(', ')':
		return inWrap
	}
	return c < 0x20
}

// unsafeKeyChar: characters that force a key or header name to be quoted, since the header uses
// them as markers (Java DocEscaper.UNSAFE_KEY).
func unsafeKeyChar(c rune) bool {
	return c < 0x20 || strings.ContainsRune(",[]{}()\"\\;=:@?+^$", c)
}

// edgeSpace: a leading or trailing space or tab, which readers would drop around bare text.
func edgeSpace(s string) bool {
	a, b := s[0], s[len(s)-1]
	return a == ' ' || a == '\t' || b == ' ' || b == '\t'
}

// needsQuoteRaw: whether a dictionary entry, affix or row key must be quoted. An affix (prefix true)
// with '+', '$' or '^' is quoted too, since the header reads a prefix up to '$' and a suffix up to '^'.
func needsQuoteRaw(s string, inWrap, prefix bool) bool {
	if s == "" || edgeSpace(s) {
		return true
	}
	for _, c := range s {
		if unsafeChar(c, inWrap) || (prefix && (c == '+' || c == '$' || c == '^')) {
			return true
		}
	}
	return false
}

// needsQuoteValue: whether a string value must be quoted so it reads back as the same string.
func needsQuoteValue(s string, inWrap, top bool) bool {
	if s == "" || edgeSpace(s) {
		return true
	}
	// At the top level, text a reader would take for something else (spec 2.3 rule 7.3): a document header,
	// a byte-order mark (every reader drops it) or the typed marker.
	if top && (s[0] == '@' || strings.HasPrefix(s, "\uFEFF") || strings.HasPrefix(s, "!JDOGO/")) {
		return true
	}
	for _, c := range s {
		if unsafeChar(c, inWrap) {
			return true
		}
	}
	switch s {
	case "~", "^", "true", "false", "null":
		return true
	}
	return looksNumeric(s)
}

// looksNumeric: '-'?, ASCII digits, optional '.digits', at least one digit, optional exponent
// (Java DocEscaper.looksNumeric). '.5' and '007' are numbers.
func looksNumeric(s string) bool {
	i, n := 0, len(s)
	if i < n && s[i] == '-' {
		i++
	}
	ds := i
	for i < n && isAsciiDigit(s[i]) {
		i++
	}
	intDigits, frac := i-ds, 0
	if i < n && s[i] == '.' {
		i++
		fs := i
		for i < n && isAsciiDigit(s[i]) {
			i++
		}
		if frac = i - fs; frac == 0 {
			return false
		}
	}
	if intDigits == 0 && frac == 0 {
		return false
	}
	if i < n && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < n && (s[i] == '+' || s[i] == '-') {
			i++
		}
		es := i
		for i < n && isAsciiDigit(s[i]) {
			i++
		}
		if i == es {
			return false
		}
	}
	return i == n
}

// quote writes s as a JSON string literal: '\b' and '\f' by name, other control characters as
// lowercase '\u00xx', everything else as it is (spec 2.3 rule 1.4).
func quote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, c := range s {
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if c < 0x20 {
				b.WriteString(`\u00`)
				if c < 0x10 {
					b.WriteByte('0')
				}
				b.WriteString(strconv.FormatInt(int64(c), 16))
			} else {
				b.WriteRune(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func writeRawString(s string, inWrap bool) string {
	if needsQuoteRaw(s, inWrap, false) {
		return quote(s)
	}
	return s
}

func writeString(s string, inWrap, top bool) string {
	if needsQuoteValue(s, inWrap, top) {
		return quote(s)
	}
	return s
}

func writeAffix(s string) string {
	if needsQuoteRaw(s, false, true) {
		return quote(s)
	}
	return s
}

func writeKey(k string) string {
	if k == "" || edgeSpace(k) {
		return quote(k)
	}
	for _, c := range k {
		if unsafeKeyChar(c) {
			return quote(k)
		}
	}
	return k
}

// ------------------------------------------------------------------ token estimate

// tokenEstimate is the Java codec's calibrated token estimate over UTF-16 units: a run of ASCII digits
// costs 1 per 3, a run of letters 1 per 4 (at least 1), whitespace nothing, any other unit 1; a
// non-empty value costs at least 1 in all.
func tokenEstimate(s string) int {
	tokens := 0
	i, n := 0, len(s)
	for i < n {
		c := s[i]
		switch {
		case isAsciiDigit(c):
			j := i
			for j < n && isAsciiDigit(s[j]) {
				j++
			}
			tokens += (j - i + 2) / 3
			i = j
		default:
			r, size := utf8.DecodeRuneInString(s[i:])
			if r > 0xFFFF { // two surrogate units: two symbols
				tokens += 2
				i += size
				continue
			}
			u := uint16(r)
			if isLetter16(u) {
				run := 0
				for i < n {
					r, size = utf8.DecodeRuneInString(s[i:])
					if r > 0xFFFF || !isLetter16(uint16(r)) {
						break
					}
					run++
					i += size
				}
				tokens += max(1, (run+2)/4)
				continue
			}
			if !isWhitespace16(u) {
				tokens++
			}
			i += size
		}
	}
	if n == 0 {
		return 0
	}
	return max(1, tokens) // as Java: a non-empty value costs at least one token (a lone space too)
}

// ------------------------------------------------------------------ affixes

const boundarySeparators = "_-:/.@#"

func isBoundary(u uint16) bool {
	return u < 0x80 && strings.IndexByte(boundarySeparators, byte(u)) >= 0
}

// snapPrefix is the Java codec's snapPrefix: the common prefix of every value, cut after its last
// separator, or after a letter that every value follows with a digit ('ORD-' in 'ORD-1', 'v' in 'v12').
func snapPrefix(strs []string) string {
	if len(strs) == 0 {
		return ""
	}
	units := make([][]uint16, len(strs))
	for i, s := range strs {
		units[i] = toUnits(s)
	}
	lcp := units[0]
	for _, s := range units[1:] {
		k, m := 0, min(len(lcp), len(s))
		for k < m && lcp[k] == s[k] {
			k++
		}
		if k == 0 {
			return ""
		}
		lcp = lcp[:k]
	}
	best := 0
	for i, c := range lcp {
		if isBoundary(c) {
			best = i + 1
		} else if isLetter16(c) && allFollowedByDigit(units, i+1) {
			best = i + 1
		}
	}
	if best > 0 && lcp[best-1] >= 0xD800 && lcp[best-1] <= 0xDBFF {
		best-- // never split a surrogate pair
	}
	return fromUnits(lcp[:best])
}

func allFollowedByDigit(units [][]uint16, at int) bool {
	for _, s := range units {
		if len(s) <= at || !isDigit16(s[at]) {
			return false
		}
	}
	return true
}

// snapSuffix is the Java codec's snapSuffix: the longest common suffix after the prefix, cut so that it
// starts at a separator ('@company.internal', '/END'), never inside a word or number. pfxLen is in
// UTF-16 units.
func snapSuffix(strs []string, pfxLen int) string {
	if len(strs) == 0 {
		return ""
	}
	first := toUnits(strs[0])
	if len(first) <= pfxLen {
		return ""
	}
	s0 := first[pfxLen:]
	common := len(s0)
	for _, v := range strs[1:] {
		u := toUnits(v)
		if len(u) <= pfxLen {
			return ""
		}
		cur := u[pfxLen:]
		k, m := 0, min(common, len(cur))
		for k < m && s0[len(s0)-1-k] == cur[len(cur)-1-k] {
			k++
		}
		if common = k; common == 0 {
			return ""
		}
	}
	tail := s0[len(s0)-common:]
	for i, c := range tail {
		if isBoundary(c) {
			return fromUnits(tail[i:])
		}
	}
	return ""
}

// stripAffix removes a prefix and suffix (counted in UTF-16 units) from s; ok is false when they overlap.
func stripAffix(s string, pfx, sfx string) (string, bool) {
	u := toUnits(s)
	start, end := len16(pfx), len(u)-len16(sfx)
	if start > end {
		return "", false
	}
	return fromUnits(u[start:end]), true
}
