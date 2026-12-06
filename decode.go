package jdogo

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// SyntaxError is returned for text that is not a valid JDogo document.
type SyntaxError struct {
	Offset int    // byte offset in the text, after a byte-order mark and trailing line endings are removed
	Msg    string // what was wrong
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("Invalid JDogo document at offset %d: %s", e.Offset, e.Msg)
}

// Is makes errors.Is(err, ErrSyntax) and errors.Is(err, ErrJDogo) true for a *SyntaxError.
func (e *SyntaxError) Is(target error) bool { return target == ErrSyntax || target == ErrJDogo }

// LimitError is returned when a document nests deeper, holds more items or copies more text than the
// decoder allows.
type LimitError struct{ Msg string }

func (e *LimitError) Error() string { return e.Msg }

// Is makes errors.Is(err, ErrLimit) and errors.Is(err, ErrJDogo) true for a *LimitError.
func (e *LimitError) Is(target error) bool { return target == ErrLimit || target == ErrJDogo }

// The decoder panics with a *SyntaxError or *LimitError internally and recovers at the entry point, so
// the parsing code reads like the other SDKs' and every failure comes back as an error.
type cursor struct {
	s             string
	p             int
	depth         int
	maxDepth      int
	maxCollection int
	maxExpansion  int64
	expansion     int64
}

// copy counts a copied value (spec 2.3.2 rule 8.1) and fails past the expansion limit (rule 8.2).
func (c *cursor) copy(size int) {
	c.expansion += int64(size)
	if c.expansion > c.maxExpansion {
		panic(&LimitError{fmt.Sprintf("Maximum expansion exceeded: more than %d characters copied by constants, dictionaries, prefixes, suffixes and '^' cells", c.maxExpansion)})
	}
}

// writtenSize is the length of s[start:end] without the spaces and tabs at its end (rule 8.1: text as written).
func writtenSize(s string, start, end int) int {
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return end - start
}

func (c *cursor) eof() bool  { return c.p >= len(c.s) }
func (c *cursor) peek() byte { return c.s[c.p] }

func (c *cursor) at(ch byte) bool { return c.p < len(c.s) && c.s[c.p] == ch }

func (c *cursor) fail(format string, args ...any) {
	panic(&SyntaxError{Offset: c.p, Msg: fmt.Sprintf(format, args...)})
}

func (c *cursor) expect(ch byte) {
	if ch == '\n' && strings.HasPrefix(c.s[c.p:], "\r\n") {
		c.p++ // Windows line endings, as Java accepts them
	}
	if !c.at(ch) {
		c.fail("expected '%c'", ch)
	}
	c.p++
}

func (c *cursor) enter() {
	if c.depth++; c.depth > c.maxDepth {
		panic(&LimitError{fmt.Sprintf("Maximum deserialization depth exceeded: %d > %d", c.depth, c.maxDepth)})
	}
}

func (c *cursor) leave() { c.depth-- }

func (c *cursor) checkSize(n int) {
	if n >= c.maxCollection {
		panic(&LimitError{"Maximum collection size exceeded"})
	}
}

func isWS(ch byte) bool { return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' }

// skipWS skips spaces and tabs, and line breaks too when newlines (inside brackets), as JSON does.
func (c *cursor) skipWS(newlines bool) {
	for c.p < len(c.s) {
		ch := c.s[c.p]
		if ch == ' ' || ch == '\t' || (newlines && (ch == '\n' || ch == '\r')) {
			c.p++
		} else {
			return
		}
	}
}

func trimSpaceTab(s string) string { return strings.TrimRight(s, " \t") }

// absent marks a cell or value that is not there (as opposed to null).
type absentT struct{}

var absent = absentT{}

// ------------------------------------------------------------------ tokens

func (c *cursor) parseQuoted() string {
	c.expect('"')
	var b strings.Builder
	for c.p < len(c.s) {
		ch := c.s[c.p]
		c.p++
		switch ch {
		case '"':
			return b.String()
		case '\\':
			if c.eof() {
				c.fail("unterminated string escape")
			}
			esc := c.s[c.p]
			c.p++
			switch esc {
			case '"', '\\', '/':
				b.WriteByte(esc)
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'u':
				b.WriteRune(c.unicodeEscape())
			default:
				c.fail("invalid escape \\%c", esc) // only JSON escapes, as Java and Python
			}
		default:
			b.WriteByte(ch) // raw control characters are allowed, as in Java
		}
	}
	c.fail("unterminated quoted string")
	return ""
}

// unicodeEscape reads the 4 hex digits after '\u', joining a surrogate pair. A lone surrogate, which a
// Go string cannot hold, becomes U+FFFD.
func (c *cursor) unicodeEscape() rune {
	r := c.hex4()
	if utf16.IsSurrogate(r) && r < 0xDC00 && strings.HasPrefix(c.s[c.p:], `\u`) {
		save := c.p
		c.p += 2
		if lo := c.hex4(); lo >= 0xDC00 && lo <= 0xDFFF {
			return utf16.DecodeRune(r, lo)
		}
		c.p = save
	}
	if utf16.IsSurrogate(r) {
		return utf8.RuneError
	}
	return r
}

func (c *cursor) hex4() rune {
	if c.p+4 > len(c.s) {
		c.fail("invalid unicode escape")
	}
	n, err := strconv.ParseUint(c.s[c.p:c.p+4], 16, 32)
	if err != nil || strings.ContainsAny(c.s[c.p:c.p+4], "+-_") {
		c.fail("invalid unicode escape")
	}
	c.p += 4
	return rune(n)
}

// parseToken reads up to a structural character (a dictionary index or difference cell).
func (c *cursor) parseToken(inWrap bool) string {
	start := c.p
	for c.p < len(c.s) {
		switch c.s[c.p] {
		case ',', '\n', '\r', '[', ']', '{', '}', ':', ';':
			return trimSpaceTab(c.s[start:c.p])
		case '(', ')':
			if inWrap {
				return trimSpaceTab(c.s[start:c.p])
			}
		}
		c.p++
	}
	return trimSpaceTab(c.s[start:])
}

// parseValueToken reads a bare value: it runs to the next ',', ']', '}', ';' or line end (and ')'
// inside a wrap), as in Java; ':' and brackets inside it are text (timestamps, URLs).
func (c *cursor) parseValueToken(inWrap bool) string {
	start := c.p
	for c.p < len(c.s) && !endsValue(c.s[c.p], inWrap) {
		c.p++
	}
	return trimSpaceTab(c.s[start:c.p])
}

func endsValue(ch byte, inWrap bool) bool {
	switch ch {
	case ',', '\n', '\r', ']', '}', ';':
		return true
	case ')':
		return inWrap
	}
	return false
}

// ------------------------------------------------------------------ inline values

// parseValue reads one value with the whitespace around it skipped (line breaks too when newlines).
func (c *cursor) parseValue(inWrap, newlines bool) any {
	c.skipWS(newlines)
	v := c.parseValueRaw(inWrap)
	if v != absent {
		c.skipWS(newlines)
	}
	return v
}

func (c *cursor) parseValueRaw(inWrap bool) any {
	if c.eof() || endsValue(c.peek(), inWrap) {
		return absent
	}
	switch c.peek() {
	case '"':
		return c.parseQuoted()
	case '[':
		return c.parseList(inWrap)
	case '{':
		return c.parseObject(inWrap)
	}
	return c.scalar(c.parseValueToken(inWrap))
}

func (c *cursor) parseList(inWrap bool) []any {
	c.enter()
	c.p++
	list := []any{}
	c.skipWS(true)
	for !c.eof() && c.peek() != ']' {
		c.checkSize(len(list))
		v := c.parseValueRaw(inWrap)
		if v == absent {
			c.fail("empty array element") // as Java: never invent a null
		}
		list = append(list, v)
		c.skipWS(true)
		if c.at(';') || c.at(',') {
			c.p++
			c.skipWS(true)
			if c.at(']') {
				c.fail("empty array element") // a trailing comma, as Java rejects it
			}
			continue
		}
		break
	}
	c.expect(']')
	c.leave()
	return list
}

func (c *cursor) parseObject(inWrap bool) *Object {
	c.enter()
	c.p++
	obj := &Object{}
	c.skipWS(true)
	for !c.eof() && c.peek() != '}' {
		var key string
		if c.peek() == '"' {
			key = c.parseQuoted()
			c.skipWS(true)
		} else {
			start := c.p // as Java: an unquoted key runs to the ':'
			for !c.eof() && c.peek() != ':' {
				c.p++
			}
			key = strings.TrimRight(c.s[start:c.p], " \t\r\n")
		}
		c.expect(':')
		c.skipWS(true)
		v := c.parseValueRaw(inWrap)
		if v == absent {
			c.fail("empty object value") // as Java: never invent a null
		}
		obj.Set(key, v)
		c.skipWS(true)
		if c.at(',') {
			c.p++
			c.skipWS(true)
			if c.at('}') {
				c.fail("trailing comma in object")
			}
			continue
		}
		break
	}
	c.expect('}')
	c.leave()
	return obj
}

// scalar reads a bare token: '~' and 'null' are null, 'true' and 'false' booleans, a number (spec 2.1
// rule 5) an int64, *big.Int or float64, and anything else text.
func (c *cursor) scalar(tok string) any {
	switch tok {
	case "~", "null":
		return nil
	case "true":
		return true
	case "false":
		return false
	}
	if looksNumeric(tok) {
		return c.number(tok)
	}
	return tok
}

func (c *cursor) number(tok string) any {
	if isIntegerToken(tok) {
		return integerValue(tok)
	}
	f, err := strconv.ParseFloat(tok, 64)
	if err != nil && !math.IsInf(f, 0) {
		c.fail("invalid number: %.40s", tok)
	}
	if math.IsInf(f, 0) { // too large for a 64-bit float: an error, not Infinity (spec 2.1 rule 5.5)
		c.fail("number out of range: %.40s", tok)
	}
	return f
}

// ------------------------------------------------------------------ the header

func (c *cursor) parseSpecs() []*field {
	c.enter()
	var fields []*field
	for {
		fields = append(fields, c.parseSpec())
		if !c.at(',') {
			break
		}
		c.p++
	}
	c.leave()
	return fields
}

func (c *cursor) parseSpec() *field {
	c.skipWS(false)
	var name string
	if c.at('"') {
		name = c.parseQuoted()
		c.skipWS(false)
	} else {
		start := c.p
		for !c.eof() && !strings.ContainsRune("{[?=@+^$,}\n\r", rune(c.peek())) {
			c.p++
		}
		if name = trimSpaceTab(c.s[start:c.p]); name == "" {
			c.fail("expected a field name") // an empty name is written as ""
		}
	}
	f := &field{name: name}
	if c.eof() {
		return f
	}
	switch c.peek() {
	case '{':
		c.p++
		f.kind, f.sub = kindObj, c.parseSpecs()
		c.expect('}')
	case '?':
		c.p++
		c.expect('{')
		f.kind, f.wrapped, f.sub = kindObj, true, c.parseSpecs()
		c.expect('}')
	case '[':
		c.p++
		c.expect(']')
		if c.at('?') {
			c.p++
			f.wrapped = true
		}
		c.expect('{')
		f.kind, f.sub = kindArr, c.parseSpecs()
		c.expect('}')
	case '=':
		c.p++
		c.skipWS(false)
		start := c.p
		v := c.parseValueRaw(false)
		if v == absent {
			c.fail("empty constant")
		}
		f.constSize = writtenSize(c.s, start, c.p)
		c.skipWS(false)
		f.kind, f.constVal = kindConst, v
	case '@':
		c.p++
		f.kind = kindDict
		for {
			// Read like Java's readRaw: up to , ] } ; or the line end; ':' and brackets are text.
			start := c.p
			if c.at('"') {
				f.dict = append(f.dict, c.parseQuoted())
			} else {
				f.dict = append(f.dict, c.parseValueToken(false))
			}
			f.dictSizes = append(f.dictSizes, writtenSize(c.s, start, c.p))
			if !c.at(';') {
				break
			}
			c.p++
		}
	case '^', '$', '+':
		c.parseModifiers(f)
	}
	return f
}

// parseModifiers reads ^prefix, $suffix and + (differences) in any order, or '+t' / '+t3' alone.
func (c *cursor) parseModifiers(f *field) {
	for !c.eof() && strings.IndexByte("^$+", c.peek()) >= 0 {
		mod := c.peek()
		c.p++
		if mod == '+' {
			if c.at('t') {
				if f.kind == kindAffix {
					c.fail("'+t' cannot follow a prefix or suffix")
				}
				c.p++
				f.timeUnit = unitSeconds
				if c.at('3') {
					c.p++
					f.timeUnit = unitMillis
				}
				f.kind, f.delta = kindTime, true
				if !c.eof() && strings.IndexByte("^$+", c.peek()) >= 0 {
					c.fail("'+t' takes no other modifier")
				}
				return
			}
			if f.kind != kindAffix {
				f.kind = kindDelta
			}
			f.delta = true
			continue
		}
		f.kind = kindAffix
		var val string
		if c.at('"') {
			start := c.p
			val = c.parseQuoted()
			f.affixSize += c.p - start
		} else {
			stop := "+,}\n\r;^"
			if mod == '^' {
				stop = "+,}\n\r;$"
			}
			start := c.p
			for !c.eof() && strings.IndexByte(stop, c.peek()) < 0 {
				c.p++
			}
			val = trimSpaceTab(c.s[start:c.p])
			f.affixSize += len(val)
		}
		if mod == '^' {
			f.prefix = val
		} else {
			f.suffix = val
		}
	}
}

// ------------------------------------------------------------------ rows

func (c *cursor) atCellEnd() bool {
	return c.eof() || c.peek() == ',' || c.peek() == '\n' || c.peek() == '\r'
}

// parseFields reads one row's cells into target; started says whether a cell came before on this line.
func (c *cursor) parseFields(fields []*field, target *Object, started *bool, inWrap bool) {
	for _, f := range fields {
		if f.kind == kindConst {
			c.copy(f.constSize)
			target.Set(f.name, copyValue(f.constVal)) // each row gets its own copy of a list or object
			continue
		}
		if f.kind == kindObj && !f.wrapped {
			// An unwrapped object writes no separator of its own: its fields are cells of this row.
			sub := &Object{}
			c.parseFields(f.sub, sub, started, inWrap)
			target.Set(f.name, sub)
			continue
		}
		if *started {
			c.skipWS(false)
			c.expect(',') // every cell after the first needs its ',', so a cut-off row is an error
		}
		*started = true
		c.skipWS(false)
		switch f.kind {
		case kindObj:
			switch {
			case c.atCellEnd():
			case c.peek() == '~':
				c.p++
				target.Set(f.name, nil)
			case c.peek() == '(':
				c.p++
				sub := &Object{}
				c.parseFields(f.sub, sub, new(bool), true)
				c.expect(')')
				target.Set(f.name, sub)
			}
		case kindArr:
			switch {
			case c.atCellEnd():
			case c.peek() == '~':
				c.p++
				target.Set(f.name, nil)
			case c.peek() == '[':
				c.p++
				target.Set(f.name, c.parseItems(f, inWrap))
			}
		default:
			// An empty cell (field absent) ends at ',' or the line, or at ';' / ']' inside a list item
			// and ')' inside a wrap.
			if c.atCellEnd() || c.peek() == ';' || c.peek() == ']' || (inWrap && c.peek() == ')') {
				continue
			}
			if v := c.parseLeaf(f, inWrap); v != absent {
				target.Set(f.name, v)
			}
		}
	}
	c.skipWS(false)
}

// parseItems reads a list-of-objects cell after its '[': '[]' is empty; otherwise one item per ';'. A
// wrapped item is '(...)' or '~'; an unwrapped item may be empty.
func (c *cursor) parseItems(f *field, inWrap bool) []any {
	list := []any{}
	if c.at(']') {
		c.p++
		return list
	}
	for {
		c.checkSize(len(list))
		switch {
		case f.wrapped && c.at('~'):
			c.p++
			list = append(list, nil)
		case f.wrapped:
			c.expect('(')
			sub := &Object{}
			c.parseFields(f.sub, sub, new(bool), true)
			c.expect(')')
			list = append(list, sub)
		default:
			sub := &Object{}
			c.parseFields(f.sub, sub, new(bool), inWrap)
			list = append(list, sub)
		}
		if c.at(';') {
			c.p++
			continue
		}
		c.expect(']')
		return list
	}
}

func (c *cursor) parseLeaf(f *field, inWrap bool) any {
	switch f.kind {
	case kindDict:
		tok := c.parseToken(inWrap)
		idx, err := strconv.Atoi(tok)
		if err != nil || !isAllDigits(tok) || idx >= len(f.dict) {
			c.fail("dictionary index out of range: %q", tok) // an error, not a value, as in Java
		}
		c.copy(f.dictSizes[idx])
		return f.dict[idx]
	case kindAffix:
		if c.at('~') {
			c.p++
			return nil
		}
		c.copy(f.affixSize)
		if f.delta {
			return f.prefix + strconv.FormatInt(c.runningValue(f, inWrap), 10) + f.suffix
		}
		var mid string
		if c.at('"') {
			mid = c.parseQuoted()
		} else {
			mid = c.parseValueToken(inWrap)
		}
		return f.prefix + mid + f.suffix
	case kindDelta:
		return c.runningValue(f, inWrap)
	case kindTime:
		cur := c.deltaSum(f, inWrap)
		text, ok := formatTimestamp(f.timeUnit, cur)
		if !ok {
			c.fail("timestamp out of range")
		}
		f.prev, f.hasPrev = cur, true
		return text
	}
	if !inWrap && c.peek() == '^' {
		q := c.p + 1
		for q < len(c.s) && (c.s[q] == ' ' || c.s[q] == '\t') {
			q++
		}
		if q >= len(c.s) || strings.IndexByte(",]};\n\r", c.s[q]) >= 0 {
			c.p++
			c.copy(f.prevSize)
			return copyValue(f.prevVal)
		}
	}
	start := c.p
	v := c.parseValueRaw(inWrap) // parseFields has skipped the spaces before the cell
	if v != absent {
		f.prevVal = v
		f.prevSize = writtenSize(c.s, start, c.p)
		c.skipWS(false)
	}
	return v
}

// runningValue reads a difference cell and returns the new running value.
func (c *cursor) runningValue(f *field, inWrap bool) int64 {
	cur := c.deltaSum(f, inWrap)
	f.prev, f.hasPrev = cur, true
	return cur
}

// deltaSum reads a difference ('-'? and ASCII digits, as Java reads it) and adds it to the running
// value; outside 64 bits is an error.
func (c *cursor) deltaSum(f *field, inWrap bool) int64 {
	tok := c.parseToken(inWrap)
	digits := strings.TrimPrefix(tok, "-")
	if digits == "" || !isAllDigits(digits) {
		c.fail("expected integer, got %q", tok)
	}
	diff, err := strconv.ParseInt(tok, 10, 64)
	if err != nil {
		c.fail("integer out of range")
	}
	if !f.hasPrev {
		return diff
	}
	cur := f.prev + diff
	if (diff > 0 && cur < f.prev) || (diff < 0 && cur > f.prev) {
		c.fail("integer out of range")
	}
	return cur
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isAsciiDigit(s[i]) {
			return false
		}
	}
	return s != ""
}

// copyValue copies lists and objects, so rows never share a constant or ditto value.
func copyValue(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = copyValue(e)
		}
		return out
	case *Object:
		out := &Object{}
		for _, k := range x.keys {
			out.Set(k, copyValue(x.vals[k]))
		}
		return out
	}
	return v
}

// ------------------------------------------------------------------ record lines ('@:')

func (c *cursor) readHybridScalar(denseCell bool) any {
	if c.eof() {
		c.fail("missing value")
	}
	ch := c.peek()
	if ch == '"' {
		return c.parseQuoted()
	}
	if !denseCell && (ch == '{' || ch == '[') {
		// Ends at the bracket: the space after it separates the next field (spec 2.3 rule 7.1).
		return c.parseValueRaw(false)
	}
	start := c.p
	for !c.eof() {
		x := c.peek()
		if x == ' ' || x == '\n' || (denseCell && x == ',') {
			break
		}
		c.p++
	}
	tok := c.s[start:c.p]
	switch tok {
	case "":
		c.fail("empty value")
	case "~":
		return nil
	case "true":
		return true
	case "false":
		return false
	}
	if numberToken.MatchString(tok) {
		return c.number(tok)
	}
	return tok
}

func (c *cursor) decodeHybrid() []any {
	c.p = 2
	var dense []string
	for !c.eof() && c.peek() != '\n' {
		start := c.p
		for !c.eof() && c.peek() != ',' && c.peek() != '\n' {
			c.p++
		}
		dense = append(dense, c.s[start:c.p])
		if c.at(',') {
			c.p++
		}
	}
	rows := []any{}
	for !c.eof() {
		c.expect('\n')
		c.checkSize(len(rows))
		row := &Object{}
		for i, name := range dense {
			if i > 0 {
				c.expect(',')
			}
			row.Set(name, c.readHybridScalar(true))
		}
		first := len(dense) == 0
		for !c.eof() && c.peek() != '\n' {
			if !first {
				c.expect(' ')
			}
			first = false
			start := c.p
			for !c.eof() && c.peek() != '=' && c.peek() != ' ' && c.peek() != '\n' {
				c.p++
			}
			key := c.s[start:c.p]
			if key == "" {
				c.fail("empty field name")
			}
			c.expect('=')
			row.Set(key, c.readHybridScalar(false))
		}
		rows = append(rows, row)
	}
	return rows
}

// ------------------------------------------------------------------ documents

func decodeDocument(text string, maxDepth, maxCollection int, maxExpansion int64) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			switch e := r.(type) {
			case *SyntaxError:
				err = e
			case *LimitError:
				err = e
			default:
				panic(r)
			}
		}
	}()
	text = strings.TrimPrefix(validText(text), "\uFEFF") // a byte-order mark is not part of the document
	s := strings.TrimRight(text, "\r\n")
	if strings.Trim(s, " \t\r\n") == "" {
		return nil, nil // empty or whitespace-only text reads as null
	}
	c := &cursor{s: s, maxDepth: maxDepth, maxCollection: maxCollection, maxExpansion: maxExpansion}
	if !startsWithHeader(s) {
		v := c.parseValue(false, true)
		if v == absent {
			c.fail("empty value")
		}
		if !c.eof() {
			c.fail("unexpected trailing data")
		}
		return v, nil
	}
	c.p = 1
	switch {
	case strings.HasPrefix(s[1:], ":"):
		return c.decodeHybrid(), nil
	case strings.HasPrefix(s[1:], "[]"):
		return c.decodeMatrix(), nil
	case strings.HasPrefix(s[1:], "="):
		c.p = 2
		fields := c.parseSpecs()
		if c.eof() {
			c.fail("a single-object document ('@=') needs its row") // '{}' is written inline
		}
		c.expect('\n')
		obj := &Object{}
		c.parseFields(fields, obj, new(bool), false)
		if !c.eof() {
			c.fail("unexpected trailing data") // nothing may follow the one row
		}
		return obj, nil
	case strings.HasPrefix(s[1:], "{}"):
		c.p = 3
		fields := c.parseSpecs()
		out := &Object{}
		for !c.eof() {
			c.expect('\n')
			c.checkSize(out.Len())
			c.skipWS(false)
			var key string
			if c.at('"') {
				key = c.parseQuoted()
			} else {
				key = c.parseValueToken(false) // like Java readRaw: ':' is text
			}
			row := &Object{}
			started := true
			c.parseFields(fields, row, &started, false)
			out.Set(key, row)
		}
		return out, nil
	}
	fields := c.parseSpecs()
	rows := []any{}
	for !c.eof() {
		c.expect('\n')
		c.checkSize(len(rows))
		row := &Object{}
		c.parseFields(fields, row, new(bool), false)
		rows = append(rows, row)
	}
	return rows, nil
}

func (c *cursor) decodeMatrix() []any {
	c.p = 3
	rows := []any{}
	for !c.eof() {
		c.expect('\n')
		c.checkSize(len(rows))
		row := []any{}
		for {
			v := c.parseValue(false, false)
			if v == absent {
				c.fail("empty matrix cell")
			}
			row = append(row, v)
			if !c.at(',') {
				break
			}
			c.p++
		}
		rows = append(rows, row)
	}
	return rows
}

// startsWithHeader: whether the first character that is not whitespace is '@'.
func startsWithHeader(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isWS(s[i]) {
			return s[i] == '@'
		}
	}
	return false
}
