package compute

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxExpressionLength is the longest expression accepted, in characters.
const maxExpressionLength = 2000

// maxNesting bounds parentheses and 'not' nesting.
const maxNesting = 32

// parseError is an expression that breaks the grammar.
type parseError struct{ msg string }

func (e *parseError) Error() string { return e.msg }

func parseErrorf(format string, args ...any) *parseError {
	return &parseError{fmt.Sprintf(format, args...)}
}

// ------------------------------------------------------------------ AST

// node is an aggregate: *agg, *groupBy or *ratio.
type node interface{ String() string }

type agg struct {
	name string   // count, count_distinct, sum, avg, min, max, median
	path []string // nil for a plain count
}

func (a *agg) String() string {
	if a.name == "count_distinct" && len(a.path) > 0 {
		return "count distinct(" + strings.Join(a.path, ".") + ")"
	}
	if len(a.path) > 0 {
		return a.name + "(" + strings.Join(a.path, ".") + ")"
	}
	return a.name
}

// having is a filter on a group's score: op and a number.
type having struct {
	op    string
	bound any
}

// groupBy groups rows by a key and scores each group with count, sum or avg.
//
//	limit 0 or 1: the single best group (a tie is an error)
//	limit N > 1:  the N best groups, best first (a tie at the cut is an error)
//	rankAll:      every group, best first (ties keep first-appearance order)
//	having:       every group whose score passes, in first-appearance order
type groupBy struct {
	groupPath []string
	agg       *agg
	order     string
	limit     int
	rankAll   bool
	having    *having
}

func (g *groupBy) String() string {
	lead := ""
	switch {
	case g.rankAll:
		lead = "rank "
	case g.limit > 1:
		lead = fmt.Sprintf("%s %d ", g.order, g.limit)
	case g.order == "bottom":
		lead = "bottom "
	}
	tail := ""
	if g.having != nil {
		tail = " having " + g.having.op + " " + pyStr(g.having.bound)
	}
	return lead + "group by " + strings.Join(g.groupPath, ".") + " with " + g.agg.String() + tail
}

// ratio is ratio(A, B) = A / B, percent(A) = 100 * A / count or percent(A, B) = 100 * A / B.
type ratio struct {
	num     *query
	den     *query // nil for percent(A)
	percent bool
}

func (r *ratio) name() string {
	if r.percent {
		return "percent"
	}
	return "ratio"
}

func (r *ratio) String() string {
	inner := r.num.String()
	if r.den != nil {
		inner += ", " + r.den.String()
	}
	return r.name() + "(" + inner + ")"
}

type query struct {
	agg  node
	cond cond
}

func (q *query) String() string {
	if q.cond != nil {
		return q.agg.String() + " where " + q.cond.String()
	}
	return q.agg.String()
}

// cond is a condition; every implementation is a pointer, so a condition has an identity.
type cond interface{ String() string }

type orCond struct{ left, right cond }
type andCond struct {
	left, right cond
	conjuncts   []cond // the flattened 'and', filled on first use
}
type notCond struct{ inner cond }
type compareCond struct {
	path  []string
	op    string
	value any
}
type inCond struct {
	path   []string
	values []any
}

// pathCond is 'is null', 'is not null', 'is missing' or 'is present'.
type pathCond struct {
	path []string
	kind string // "null", "not null", "missing", "present"
}

func (c *orCond) String() string  { return "(" + c.left.String() + " or " + c.right.String() + ")" }
func (c *andCond) String() string { return "(" + c.left.String() + " and " + c.right.String() + ")" }
func (c *notCond) String() string { return "not " + c.inner.String() }
func (c *compareCond) String() string {
	return strings.Join(c.path, ".") + " " + c.op + " " + literalString(c.value)
}
func (c *inCond) String() string {
	parts := make([]string, len(c.values))
	for i, v := range c.values {
		parts[i] = literalString(v)
	}
	return strings.Join(c.path, ".") + " in [" + strings.Join(parts, ", ") + "]"
}
func (c *pathCond) String() string { return strings.Join(c.path, ".") + " is " + c.kind }

func literalString(v any) string {
	if s, ok := v.(string); ok {
		return pyJSONString(s)
	}
	return pyStr(v)
}

// ------------------------------------------------------------------ lexer

type token struct {
	kind  string // LPAREN, RPAREN, LBRACKET, RBRACKET, COMMA, DOT, OP, STRING, NUMBER, IDENT, EOF or a keyword in capitals
	value any    // the text, or the number for NUMBER
	pos   int    // in characters
}

func (t token) text() string {
	s, _ := t.value.(string)
	return s
}

var keywords = map[string]bool{
	"count": true, "sum": true, "avg": true, "min": true, "max": true,
	"where": true, "or": true, "and": true, "not": true, "in": true, "is": true,
	"null": true, "true": true, "false": true,
	"distinct": true, "group": true, "by": true, "with": true, "top": true, "bottom": true,
}

func tokenize(input string) ([]token, error) {
	s := []rune(input)
	n := len(s)
	var tokens []token
	single := map[rune]string{'(': "LPAREN", ')': "RPAREN", '[': "LBRACKET", ']': "RBRACKET", ',': "COMMA", '.': "DOT"}
	for i := 0; i < n; {
		c := s[i]
		switch {
		case unicode.IsSpace(c):
			i++
		case single[c] != "":
			tokens = append(tokens, token{single[c], string(c), i})
			i++
		case c == '=':
			tokens = append(tokens, token{"OP", "=", i})
			i++
		case c == '!':
			if i+1 < n && s[i+1] == '=' {
				tokens = append(tokens, token{"OP", "!=", i})
				i += 2
			} else {
				return nil, parseErrorf("Unexpected character '!' at pos %d", i)
			}
		case c == '<' || c == '>':
			if i+1 < n && s[i+1] == '=' {
				tokens = append(tokens, token{"OP", string(c) + "=", i})
				i += 2
			} else {
				tokens = append(tokens, token{"OP", string(c), i})
				i++
			}
		case c == '"' || c == '\'':
			start := i
			i++
			var b strings.Builder
			for i < n && s[i] != c {
				if s[i] == '\\' && i+1 < n {
					i++
				}
				b.WriteRune(s[i])
				i++
			}
			if i >= n {
				return nil, parseErrorf("Unterminated string literal at pos %d", start)
			}
			i++
			tokens = append(tokens, token{"STRING", b.String(), start})
		case unicode.IsDigit(c) || (c == '-' && i+1 < n && unicode.IsDigit(s[i+1])):
			start := i
			i++
			for i < n && (unicode.IsDigit(s[i]) || s[i] == '.') {
				i++
			}
			num, err := numberLiteral(string(s[start:i]))
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token{"NUMBER", num, start})
		case unicode.IsLetter(c) || c == '_':
			start := i
			for i < n && (unicode.IsLetter(s[i]) || unicode.IsDigit(s[i]) || unicode.IsNumber(s[i]) || s[i] == '_') {
				i++
			}
			word := string(s[start:i])
			lower := strings.ToLower(word)
			if keywords[lower] {
				tokens = append(tokens, token{strings.ToUpper(lower), lower, start})
			} else {
				tokens = append(tokens, token{"IDENT", word, start})
			}
		default:
			return nil, parseErrorf("Unexpected character '%c' at pos %d", c, i)
		}
	}
	return append(tokens, token{"EOF", "", n}), nil
}

// numberLiteral reads digits with an optional fraction: an int64 or *big.Int, or a float64.
func numberLiteral(text string) (any, error) {
	if !strings.Contains(text, ".") {
		if v, err := strconv.ParseInt(text, 10, 64); err == nil {
			return v, nil
		}
		if b, ok := new(big.Int).SetString(text, 10); ok {
			return b, nil
		}
	} else if f, err := strconv.ParseFloat(text, 64); err == nil {
		return f, nil
	}
	return nil, parseErrorf("Invalid number '%s'", text)
}

// ------------------------------------------------------------------ parser

type parser struct {
	tokens []token
	pos    int
	depth  int
}

func (p *parser) current() token { return p.tokens[p.pos] }

func (p *parser) peekType(offset int) string {
	i := p.pos + offset
	if i > len(p.tokens)-1 {
		i = len(p.tokens) - 1
	}
	return p.tokens[i].kind
}

func (p *parser) consume(expected string) token {
	tok := p.current()
	if expected != "" && tok.kind != expected {
		panic(parseErrorf("Expected %s but got %s at pos %d", expected, tok.kind, tok.pos))
	}
	p.pos++
	return tok
}

// isWord reports whether the current token (plus offset) is the unreserved word w, in any case.
func (p *parser) isWord(offset int, w string) bool {
	i := p.pos + offset
	if i >= len(p.tokens) {
		return false
	}
	t := p.tokens[i]
	return t.kind == "IDENT" && strings.ToLower(t.text()) == w
}

func (p *parser) consumeIdent() token {
	tok := p.current()
	switch tok.kind {
	case "IDENT", "GROUP", "BY", "TOP", "BOTTOM", "WITH", "DISTINCT":
		p.pos++
		return tok
	}
	panic(parseErrorf("Expected identifier but got %s at pos %d", tok.kind, tok.pos))
}

func (p *parser) skipBrackets() {
	if p.peekType(0) == "LBRACKET" {
		p.consume("LBRACKET")
		p.consume("RBRACKET")
	}
}

func (p *parser) parsePath() []string {
	tok := p.consumeIdent()
	p.skipBrackets()
	parts := []string{tok.text()}
	for p.peekType(0) == "DOT" {
		p.consume("DOT")
		sub := p.consumeIdent()
		p.skipBrackets()
		parts = append(parts, sub.text())
	}
	return parts
}

func (p *parser) parseValue() any {
	tok := p.current()
	switch tok.kind {
	case "STRING", "NUMBER":
		p.pos++
		return tok.value
	case "TRUE":
		p.pos++
		return true
	case "FALSE":
		p.pos++
		return false
	}
	panic(parseErrorf("Expected value literal but got %s at pos %d", tok.kind, tok.pos))
}

func (p *parser) parseRatio() *query {
	percent := strings.ToLower(p.consume("").text()) == "percent"
	p.consume("LPAREN")
	num := p.parseSimpleQuery()
	var den *query
	if p.peekType(0) == "COMMA" {
		p.consume("COMMA")
		den = p.parseSimpleQuery()
	} else if !percent {
		panic(parseErrorf("ratio needs two aggregates: ratio(A, B)"))
	}
	p.consume("RPAREN")
	if p.peekType(0) != "EOF" {
		tok := p.current()
		name := "ratio"
		if percent {
			name = "percent"
		}
		panic(parseErrorf("Unexpected token %s after %s(...) at pos %d", tok.kind, name, tok.pos))
	}
	return &query{agg: &ratio{num, den, percent}}
}

func (p *parser) parseSimpleQuery() *query {
	a := p.parseAgg()
	var c cond
	if p.peekType(0) == "WHERE" {
		p.consume("WHERE")
		c = p.parseCond()
	}
	return &query{agg: a, cond: c}
}

func (p *parser) parseHaving() *having {
	if !p.isWord(0, "having") {
		return nil
	}
	p.consume("")
	op := p.current()
	if op.kind != "OP" {
		panic(parseErrorf("having needs a comparison such as '> 10' at pos %d", op.pos))
	}
	p.pos++
	num := p.current()
	if num.kind != "NUMBER" {
		panic(parseErrorf("having compares the group score with a number, at pos %d", num.pos))
	}
	p.pos++
	return &having{op.text(), num.value}
}

func checkGroupAgg(a *agg) {
	if a.name != "count" && a.name != "sum" && a.name != "avg" {
		panic(parseErrorf("group by only supports count, sum, avg; got %s", a.name))
	}
}

func (p *parser) parseQuery() *query {
	tok := p.current()
	// 'ratio', 'percent' and 'rank' are not reserved: they only start a query in these positions.
	if (p.isWord(0, "ratio") || p.isWord(0, "percent")) && p.peekType(1) == "LPAREN" {
		return p.parseRatio()
	}
	rankAll := false
	if p.isWord(0, "rank") && p.peekType(1) == "GROUP" {
		p.consume("")
		rankAll = true
		tok = p.current()
	}
	order := "top"
	hasOrder := false
	limit := 0
	if (tok.kind == "TOP" || tok.kind == "BOTTOM") && !rankAll {
		order = p.consume("").text()
		hasOrder = true
		if p.peekType(0) == "NUMBER" {
			num := p.consume("")
			n, ok := num.value.(int64)
			if !ok || n < 1 {
				panic(parseErrorf("%s needs a whole number of groups, got %s", order, pyStr(num.value)))
			}
			if n > 1<<31 {
				n = 1 << 31
			}
			limit = int(n)
		}
	}

	var c cond
	var a node
	if p.current().kind == "GROUP" {
		p.consume("GROUP")
		p.consume("BY")
		groupPath := p.parsePath()
		p.consume("WITH")
		sub := p.parseAgg()
		checkGroupAgg(sub)
		h := p.parseHaving()
		if p.peekType(0) == "WHERE" {
			p.consume("WHERE")
			c = p.parseCond()
		}
		if h == nil {
			h = p.parseHaving()
		}
		a = &groupBy{groupPath, sub, order, limit, rankAll, h}
	} else {
		first := p.parseAgg()
		a = first
		if p.peekType(0) == "WHERE" {
			p.consume("WHERE")
			c = p.parseCond()
		}
		if p.peekType(0) == "GROUP" {
			p.consume("GROUP")
			p.consume("BY")
			groupPath := p.parsePath()
			sub := first
			if p.peekType(0) == "WITH" {
				p.consume("WITH")
				sub = p.parseAgg()
			}
			checkGroupAgg(sub)
			h := p.parseHaving()
			if p.peekType(0) == "WHERE" {
				p.consume("WHERE")
				c2 := p.parseCond()
				if c != nil {
					c = &andCond{left: c, right: c2}
				} else {
					c = c2
				}
			}
			if h == nil {
				h = p.parseHaving()
			}
			a = &groupBy{groupPath, sub, order, limit, rankAll, h}
		} else if hasOrder || rankAll {
			word := order
			if rankAll {
				word = "rank"
			}
			panic(parseErrorf("%s only supported with group by", word))
		}
	}
	if p.peekType(0) != "EOF" {
		tok := p.current()
		panic(parseErrorf("Unexpected token %s after query at pos %d", tok.kind, tok.pos))
	}
	return &query{agg: a, cond: c}
}

func (p *parser) parseAgg() *agg {
	tok := p.current()
	switch {
	case tok.kind == "COUNT":
		p.consume("COUNT")
		if p.peekType(0) == "DISTINCT" {
			p.consume("DISTINCT")
			p.consume("LPAREN")
			path := p.parsePath()
			p.consume("RPAREN")
			return &agg{"count_distinct", path}
		} else if p.peekType(0) == "LPAREN" {
			p.consume("LPAREN")
			switch p.peekType(0) {
			case "DISTINCT":
				p.consume("DISTINCT")
				path := p.parsePath()
				p.consume("RPAREN")
				return &agg{"count_distinct", path}
			case "RPAREN":
				p.consume("RPAREN")
				return &agg{name: "count"}
			default:
				path := p.parsePath()
				p.consume("RPAREN")
				return &agg{"count", path}
			}
		}
		return &agg{name: "count"}
	case p.isWord(0, "median") && p.peekType(1) == "LPAREN":
		// 'median' is not a reserved word: it is an aggregate only when followed by '('.
		p.consume("")
		p.consume("LPAREN")
		path := p.parsePath()
		p.consume("RPAREN")
		return &agg{"median", path}
	case tok.kind == "SUM" || tok.kind == "AVG" || tok.kind == "MIN" || tok.kind == "MAX":
		name := p.consume("").text()
		p.consume("LPAREN")
		if p.peekType(0) == "DISTINCT" {
			panic(parseErrorf("distinct is only supported with count"))
		}
		path := p.parsePath()
		p.consume("RPAREN")
		return &agg{name, path}
	}
	panic(parseErrorf("Expected aggregate function at pos %d", tok.pos))
}

func (p *parser) parseCond() cond {
	left := p.parseTerm()
	for p.peekType(0) == "OR" {
		p.consume("OR")
		left = &orCond{left, p.parseTerm()}
	}
	return left
}

func (p *parser) parseTerm() cond {
	left := p.parseFactor()
	for p.peekType(0) == "AND" {
		p.consume("AND")
		left = &andCond{left: left, right: p.parseFactor()}
	}
	return left
}

func (p *parser) enter() {
	p.depth++
	if p.depth > maxNesting {
		panic(parseErrorf("Expression nested too deeply"))
	}
}

func (p *parser) parseFactor() cond {
	switch p.peekType(0) {
	case "NOT":
		p.consume("NOT")
		p.enter()
		inner := p.parseFactor()
		p.depth--
		return &notCond{inner}
	case "LPAREN":
		p.consume("LPAREN")
		p.enter()
		inner := p.parseCond()
		p.consume("RPAREN")
		p.depth--
		return inner
	}
	return p.parseCompare()
}

func (p *parser) parseCompare() cond {
	path := p.parsePath()
	tok := p.current()
	switch tok.kind {
	case "IS":
		p.consume("IS")
		// 'missing' and 'present' are not reserved words; they only mean this after 'is'
		if p.isWord(0, "missing") || p.isWord(0, "present") {
			kind := strings.ToLower(p.consume("").text())
			return &pathCond{path, kind}
		}
		if p.peekType(0) == "NOT" {
			p.consume("NOT")
			p.consume("NULL")
			return &pathCond{path, "not null"}
		}
		p.consume("NULL")
		return &pathCond{path, "null"}
	case "IN":
		p.consume("IN")
		p.consume("LBRACKET")
		values := []any{p.parseValue()}
		for p.peekType(0) == "COMMA" {
			p.consume("COMMA")
			values = append(values, p.parseValue())
		}
		p.consume("RBRACKET")
		return &inCond{path, values}
	case "OP":
		op := p.consume("OP").text()
		return &compareCond{path, op, p.parseValue()}
	}
	panic(parseErrorf("Expected comparison operator at pos %d", tok.pos))
}

// parseExpression parses an expression, or returns a *parseError.
func parseExpression(expr string) (q *query, err error) {
	if utf8.RuneCountInString(expr) > maxExpressionLength {
		return nil, &parseError{"Expression too long"}
	}
	tokens, err := tokenize(expr)
	if err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			pe, ok := r.(*parseError)
			if !ok {
				panic(r)
			}
			q, err = nil, pe
		}
	}()
	p := &parser{tokens: tokens}
	return p.parseQuery(), nil
}
