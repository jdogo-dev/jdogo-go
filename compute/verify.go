package compute

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"

	jdogo "github.com/jdogo-dev/jdogo-go/v3"
)

// The independent check is a second, deliberately simple evaluator. It shares only the parser with Run:
// conditions and aggregates are recomputed with plain loops over plain top-level fields. Anything it
// cannot recompute exactly (nested paths, list fields, group-by, values of mixed types) is "not
// checked", never "passed".

type notCheckable struct{ reason string }

func skip(reason string) { panic(&notCheckable{reason}) }

func flat(row any, path []string) any {
	o, ok := row.(*jdogo.Object)
	if len(path) != 1 || !ok {
		skip("nested path")
	}
	v, _ := o.Get(path[0])
	switch v.(type) {
	case []any, *jdogo.Object:
		skip("list or object field")
	}
	return v
}

func sameKind(a, b any) bool {
	return (isNum(a) && isNum(b)) || pyType(a) == pyType(b)
}

// pyEqual is == between two plain values of the same kind.
func pyEqual(a, b any) bool {
	if isNum(a) && isNum(b) {
		return numCmp(a, b) == 0
	}
	return a == b
}

func holds(c cond, row any) bool {
	switch x := c.(type) {
	case *andCond:
		return holds(x.left, row) && holds(x.right, row)
	case *orCond:
		return holds(x.left, row) || holds(x.right, row)
	case *notCond:
		return !holds(x.inner, row)
	case *pathCond:
		switch x.kind {
		case "null":
			return flat(row, x.path) == nil
		case "not null":
			return flat(row, x.path) != nil
		}
		o, ok := row.(*jdogo.Object)
		if len(x.path) != 1 || !ok {
			skip("nested path")
		}
		if x.kind == "missing" {
			return !o.Has(x.path[0])
		}
		return o.Has(x.path[0])
	case *inCond:
		v := flat(row, x.path)
		if v == nil {
			return false
		}
		for _, t := range x.values {
			if !sameKind(v, t) {
				skip("mixed types")
			}
			if pyEqual(v, t) {
				return true
			}
		}
		return false
	case *compareCond:
		v, t := flat(row, x.path), x.value
		if v == nil || t == nil {
			both := v == nil && t == nil
			switch x.op {
			case "=":
				return both
			case "!=":
				return !both
			}
			return false
		}
		_, isBool := v.(bool)
		if !sameKind(v, t) || (isBool && x.op != "=" && x.op != "!=") {
			skip("mixed types")
		}
		switch vv := v.(type) {
		case string:
			return strOp(vv, x.op, t.(string))
		case bool:
			return (x.op == "=") == (vv == t.(bool))
		}
		return numOp(v, x.op, t)
	}
	skip(fmt.Sprintf("%T", c))
	return false
}

// writtenTotal adds the values as the decimals they print as (0.001 + 1e14 - 1e14 is 0.001), apart from
// Run's exact sum.
func writtenTotal(values []any) *big.Rat {
	total := new(big.Rat)
	for _, v := range values {
		switch x := v.(type) {
		case int64:
			total.Add(total, new(big.Rat).SetInt64(x))
		case *big.Int:
			total.Add(total, new(big.Rat).SetInt(x))
		default:
			r, _ := new(big.Rat).SetString(strconv.FormatFloat(toFloat(v), 'g', -1, 64))
			total.Add(total, r)
		}
	}
	return total
}

func recompute(q *query, data []any) any {
	switch a := q.agg.(type) {
	case *ratio:
		num := recompute(a.num, data)
		var den any = int64(len(data))
		if a.den != nil {
			den = recompute(a.den, data)
		}
		if !isNum(num) || !isNum(den) || numCmp(den, int64(0)) == 0 {
			skip("ratio part is not a number")
		}
		v := divide(num, den)
		if a.percent {
			v *= 100
		}
		return v
	case *groupBy:
		skip("group-by")
	}
	a := q.agg.(*agg)
	var rows []any
	for _, r := range data {
		if q.cond == nil || holds(q.cond, r) {
			rows = append(rows, r)
		}
	}
	if a.name == "count" {
		return int64(len(rows))
	}
	var values []any
	for _, r := range rows {
		if v := flat(r, a.path); v != nil {
			values = append(values, v)
		}
	}
	if a.name == "count_distinct" {
		hasBool, hasNum := false, false
		for _, v := range values {
			_, b := v.(bool)
			hasBool = hasBool || b
			hasNum = hasNum || isNum(v)
		}
		if hasBool && hasNum {
			skip("mixed types")
		}
		seen := map[string]bool{}
		for _, v := range values {
			if isNum(v) {
				seen["n:"+strconv.FormatFloat(toFloat(v), 'g', -1, 64)] = true
			} else {
				seen[pyType(v)+":"+pyStr(v)] = true
			}
		}
		return int64(len(seen))
	}
	if (a.name == "min" || a.name == "max") && len(values) > 0 {
		allText := true
		for _, v := range values {
			if _, ok := v.(string); !ok {
				allText = false
				break
			}
		}
		if allText {
			best := values[0].(string)
			for _, v := range values[1:] {
				s := v.(string)
				if (a.name == "min" && s < best) || (a.name == "max" && s > best) {
					best = s
				}
			}
			return best
		}
	}
	for _, v := range values {
		if !isNum(v) {
			skip("non-numeric values")
		}
	}
	for _, v := range values {
		if nonFinite(v) {
			skip("value out of range")
		}
	}
	if a.name == "sum" {
		// whole numbers are recounted exactly (a float whole number as the integer it prints as), so a
		// total past 2^53 cannot agree with a rounded one
		whole := true
		for _, v := range values {
			if f, ok := v.(float64); ok && f != math.Trunc(f) {
				whole = false
				break
			}
		}
		if whole {
			total := new(big.Int)
			for _, v := range values {
				total.Add(total, asWritten(v).Num())
			}
			return intValue(total)
		}
		f, _ := writtenTotal(values).Float64()
		return f
	}
	if len(values) == 0 {
		return nil
	}
	switch a.name {
	case "avg":
		total := writtenTotal(values)
		f, _ := total.Quo(total, new(big.Rat).SetInt64(int64(len(values)))).Float64()
		return f
	case "min", "max":
		best := values[0]
		for _, v := range values[1:] {
			if c := numCmp(v, best); (a.name == "min" && c < 0) || (a.name == "max" && c > 0) {
				best = v
			}
		}
		return best
	case "median":
		s := append([]any(nil), values...)
		sort.SliceStable(s, func(i, j int) bool { return numCmp(s[i], s[j]) < 0 })
		m := len(s) / 2
		if len(s)%2 == 1 {
			return s[m]
		}
		if isInt(s[m-1]) && isInt(s[m]) {
			return divide(new(big.Int).Add(toBigInt(s[m-1]), toBigInt(s[m])), int64(2))
		}
		return (toFloat(s[m-1]) + toFloat(s[m])) / 2
	}
	skip(a.name)
	return nil
}

var (
	wholeText   = regexp.MustCompile(`^-?[0-9]+$`)
	decimalText = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
	two53       = new(big.Float).SetFloat64(1 << 53)
)

func absAbove2p53(v any) bool {
	return new(big.Float).Abs(bigFloat(v)).Cmp(two53) > 0
}

func isWholeFloat(v any) bool {
	f, ok := v.(float64)
	return ok && !math.IsInf(f, 0) && f == math.Trunc(f)
}

// agrees reports whether a result agrees with the recount: whole numbers exactly, decimals within 1e-9.
func agrees(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	as, aStr := a.(string)
	bs, bStr := b.(string)
	if aStr && bStr {
		return as == bs
	}
	if aStr || bStr {
		// an exact total given as digits against a number: whole numbers must match exactly, decimals
		// within tolerance
		text, num := as, b
		if bStr {
			text, num = bs, a
		}
		if !isNum(num) {
			return false
		}
		if wholeText.MatchString(text) {
			want, _ := new(big.Int).SetString(text, 10)
			if isInt(num) {
				return toBigInt(num).Cmp(want) == 0
			}
			if isWholeFloat(num) {
				return new(big.Float).SetInt(want).Cmp(bigFloat(num)) == 0
			}
			return false
		}
		if !decimalText.MatchString(text) {
			return false
		}
		f, _ := strconv.ParseFloat(text, 64)
		a, b = f, num
	}
	if !isNum(a) || !isNum(b) {
		return false
	}
	if isInt(a) && isInt(b) {
		return numCmp(a, b) == 0 // whole numbers: exact, so a rounded total is a mismatch
	}
	if isInt(a) != isInt(b) && (absAbove2p53(a) || absAbove2p53(b)) {
		x, y := a, b
		if !isInt(a) {
			x, y = b, a
		}
		return isWholeFloat(y) && numCmp(x, y) == 0
	}
	x, y := toFloat(a), toFloat(b)
	return math.Abs(x-y) <= 1e-9*math.Max(1, math.Max(math.Abs(x), math.Abs(y)))
}

// Verify recomputes expr over data with a second, simpler evaluator than Run's and compares the result
// with value. It returns "passed", "mismatch: ..." or "not checked: <reason>" for queries outside the
// simple evaluator (nested paths, list fields, group-by, mixed types). It never panics.
//
// Whole sums are recounted exactly, so a total rounded past 2^53 is a mismatch.
func Verify(expr string, data any, value any) (status string) {
	defer func() {
		if r := recover(); r != nil {
			if nc, ok := r.(*notCheckable); ok {
				status = "not checked: " + nc.reason
				return
			}
			status = fmt.Sprintf("not checked: %v", r)
		}
	}()
	model, err := toModel(data)
	if err != nil {
		return "not checked: data cannot be read"
	}
	var rows []any
	switch x := model.(type) {
	case []any:
		rows = x
	case *jdogo.Object:
		rows = []any{x}
	default:
		return "not checked: data is not a list of records"
	}
	q, err := parseExpression(expr)
	if err != nil {
		return "not checked: ParseError"
	}
	resolveQuery(q, rows)
	expected := recompute(q, rows)
	v, err := toModel(value)
	if err != nil {
		return "not checked: non-numeric result"
	}
	if _, isBool := v.(bool); isBool {
		return "not checked: non-numeric result"
	}
	if _, isStr := v.(string); v != nil && !isNum(v) && !isStr {
		return "not checked: non-numeric result"
	}
	if agrees(v, expected) {
		return "passed"
	}
	return fmt.Sprintf("mismatch: compute=%s, recount=%s", pyRepr(v), pyRepr(expected))
}
