// Package compute answers counting and aggregate questions about a table exactly, instead of asking a
// model to do the arithmetic. The model writes a short query expression from a schema card, and Run
// evaluates it over the data:
//
//	count where status = "SHIPPED"
//	sum(total) where customer.city = "Berlin"
//	top 3 group by dept with avg(salary)
//
// The expression is parsed by a small recursive-descent parser and evaluated deterministically: model
// text is never executed. Verify recomputes a result with a second, simpler evaluator, so a wrong
// answer is caught.
//
// The grammar, the results, the schema card and the instruction text are the same as in the Python,
// TypeScript and Java SDKs; the shared cases are in the spec repository, fixtures/compute_vectors.json.
//
// Data is a list of records in the JDogo value model ([]any of *jdogo.Object, as jdogo.Decode and
// jdogo.FromJSON return it). Other Go values are accepted too: maps (keys sorted), slices, Go integer
// and float types, json.Number and structs (through encoding/json).
package compute

import (
	"regexp"
	"strings"

	jdogo "github.com/jdogo-dev/jdogo-go/v3"
)

// Instruction asks a model for a query expression, group-by forms included.
const Instruction = "Write a query expression to answer the question: count | count distinct(col) | sum(col) | avg(col) | min(col) | max(col) | [top|bottom] group by col with count|sum(col)|avg(col).\n" +
	"Operators: = != < <= > >= in [..] and or not. is null (null or missing) / is not null / is missing (no such field) / is present (field there, even if null)\n" +
	"min(col) and max(col) also work on text and timestamps. Nested fields: write customer.city.\n" +
	"For lists items[], write items.sku or items.length. Use double quotes for strings.\n" +
	"Examples:\n" +
	"  count where status = \"SHIPPED\"\n" +
	"  count distinct(city)\n" +
	"  group by team with sum(points)\n" +
	"  count where items.length >= 3\n" +
	"Always answer with an expression, even when the schema already shows the number.\n" +
	"Answer with one line: the expression only."

// RoutingInstruction asks a model for a query expression, or NEED_ROWS when the question needs the
// rows themselves (listing records, lookups, group-by, ratios, row arithmetic).
const RoutingInstruction = "Write a query expression to answer the question: count | count distinct(col) | sum(col) | avg(col) | min(col) | max(col).\n" +
	"Operators: = != < <= > >= in [..] and or not. is null (null or missing) / is not null / is missing (no such field) / is present (field there, even if null)\n" +
	"min(col) and max(col) also work on text and timestamps. Nested fields: write customer.city.\n" +
	"For lists items[], write items.sku or items.length. Use double quotes for strings.\n" +
	"Examples:\n" +
	"  count where status = \"SHIPPED\"\n" +
	"  count distinct(city)\n" +
	"  count where items.length >= 3\n" +
	"If the question asks to list records, retrieve specific fields, look up an entity, or perform operations not supported by the grammar (such as group-by, percentage/ratios, or row arithmetic like price * qty), answer: NEED_ROWS.\n" +
	"Always answer with an expression when the grammar can express the question, even when the schema already shows the number.\n" +
	"Answer with one line: the expression only, or NEED_ROWS."

// MaxDatasetRows is the most rows Run accepts.
const MaxDatasetRows = 1_000_000

// RowRefsCap is the most row references a result carries.
const RowRefsCap = 1000

// Result is the outcome of Run.
//
// Value holds a JDogo value-model value: int64 for counts, a number for sum (int64, *big.Int or
// float64 when it holds the total exactly, else the exact decimal digits as a string, such as
// "10000000000000000.5"), float64 for avg, median, ratio and percent, the value itself for min and
// max (a number or text), a group key or a []any of group keys for group-by, and nil when there is
// nothing to aggregate.
type Result struct {
	OK            bool
	Value         any
	MatchedRows   int    // rows that passed the filter
	RowRefs       []any  // with WithRowRefs: the ID (or else the int index) of up to RowRefsCap matching rows
	RowRefsCapped bool   // more rows matched than RowRefs holds
	Error         string // why the expression failed, when OK is false
}

// Option configures Run.
type Option func(*options)

type options struct{ withRefs bool }

// WithRowRefs fills Result.RowRefs with the ID column's value (a column named id, *_id or *Id whose
// values are present and unique), or else the index, of up to RowRefsCap matching rows. Finding the
// ID column costs a pass over the data, so plain Run skips it.
func WithRowRefs() Option { return func(o *options) { o.withRefs = true } }

// Run parses expr and evaluates it over data. It never panics on a bad expression or bad data: the
// problem is in Result.Error. A single record is treated as a table of one row.
//
// Errors carry these texts, as in the other SDKs: "Parse error: ...", "Expression too long", "Expression
// nested too deeply", "Unknown column 'x'", "Type mismatch: ...", "Non-numeric value in sum: ...",
// "Value out of range in sum: ..." (an infinite or NaN value) and "Tie between groups: ...".
func Run(expr string, data any, opts ...Option) Result {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	model, err := toModel(data)
	if err != nil {
		return failResult("Data must be a list of records")
	}
	var rows []any
	switch x := model.(type) {
	case []any:
		rows = x
	case *jdogo.Object:
		rows = []any{x}
	default:
		return failResult("Data must be a list of records")
	}
	if len(rows) > MaxDatasetRows {
		return failResult("Dataset exceeds maximum limit of 1,000,000 rows")
	}
	q, err := parseExpression(expr)
	if err != nil {
		msg := err.Error()
		if msg == "Expression too long" || msg == "Expression nested too deeply" {
			return failResult(msg)
		}
		return failResult("Parse error: " + msg)
	}
	resolveQuery(q, rows)
	return evaluate(q, rows, o.withRefs)
}

// Valid reports whether expr is a complete expression of the grammar.
func Valid(expr string) bool {
	_, err := parseExpression(expr)
	return err == nil
}

// IsGroupByQuery reports whether expr is a group-by or another form not yet validated in a live
// routing test (ranked or filtered groups, ratio, percent, median).
func IsGroupByQuery(expr string) bool {
	q, err := parseExpression(expr)
	if err != nil {
		return false
	}
	switch a := q.agg.(type) {
	case *groupBy, *ratio:
		return true
	case *agg:
		return a.name == "median"
	}
	return false
}

var needRows = regexp.MustCompile(`(?i)\bNEED_ROWS\b`)

// IsNeedRows reports whether a model reply says NEED_ROWS: the question needs the rows themselves.
func IsNeedRows(text string) bool { return needRows.MatchString(text) }

var answerFormat = regexp.MustCompile(`(?i)\s*(?:Respond|Reply|Answer) (?:with )?only[^.?!]*[.?!]?\s*$`)

// Question returns the question without a trailing answer-format sentence ("Respond with only the
// number."): the compute prompt asks for an expression, and models obey the last instruction they read.
func Question(question string) string {
	q := strings.TrimSpace(question)
	if loc := answerFormat.FindStringIndex(q); loc != nil {
		if stripped := strings.TrimSpace(q[:loc[0]] + q[loc[1]:]); stripped != "" {
			return stripped
		}
	}
	return q
}

// FormatPrompt builds the compute prompt: Instruction, the schema card and the question.
func FormatPrompt(question string, data any) string {
	return Instruction + "\n\nSchema:\n" + SchemaCard(data) + "\n\nQuestion: " + Question(question)
}

// FormatRoutingPrompt builds the routing prompt: RoutingInstruction, the schema card and the question.
func FormatRoutingPrompt(question string, data any) string {
	return RoutingInstruction + "\n\n" + SchemaCard(data) + "\n\nQuestion: " + Question(question)
}

var (
	codeFence   = regexp.MustCompile("(?s)```(?:[a-zA-Z0-9_]*\n)?(.*?)```")
	answerLabel = regexp.MustCompile(`(?i)^(?:expression|query|answer|compute)\s*:\s*`)
)

// ParseAnswer extracts the query expression from a model reply. It accepts a line only when the whole
// line parses, after removing a code fence, a leading label (Expression:, Query:, Answer:, Compute:),
// surrounding backticks and a trailing period. It returns false when the reply says NEED_ROWS or no
// line is an expression.
func ParseAnswer(text string) (string, bool) {
	if text == "" || IsNeedRows(text) {
		return "", false
	}
	cleaned := strings.TrimSpace(text)
	if m := codeFence.FindStringSubmatch(cleaned); m != nil {
		cleaned = strings.TrimSpace(m[1])
	}
	for _, line := range splitLines(cleaned) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.TrimSpace(answerLabel.ReplaceAllString(line, ""))
		line = unquote(line)
		if strings.HasSuffix(line, ".") {
			line = strings.TrimSpace(line[:len(line)-1])
		}
		line = unquote(line)
		if line == "" {
			continue
		}
		if Valid(line) {
			return line, true
		}
	}
	return "", false
}

func unquote(line string) string {
	if len(line) >= 2 && strings.HasPrefix(line, "`") && strings.HasSuffix(line, "`") {
		return strings.TrimSpace(line[1 : len(line)-1])
	}
	return line
}

// splitLines splits at the line boundaries Python's str.splitlines uses.
func splitLines(s string) []string {
	var lines []string
	start := 0
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		switch rs[i] {
		case '\r':
			lines = append(lines, string(rs[start:i]))
			if i+1 < len(rs) && rs[i+1] == '\n' {
				i++
			}
			start = i + 1
		case '\n', '\v', '\f', '\x1c', '\x1d', '\x1e', '\u0085', ' ', ' ':
			lines = append(lines, string(rs[start:i]))
			start = i + 1
		}
	}
	if start < len(rs) {
		lines = append(lines, string(rs[start:]))
	}
	return lines
}
