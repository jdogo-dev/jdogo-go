package compute

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	jdogo "github.com/jdogo-dev/jdogo-go/v3"
)

// evalError is a type or path error met while evaluating. The evaluator raises it with panic and
// recovers it at its entry points, as the reference implementations raise and catch an exception.
type evalError struct{ msg string }

func (e *evalError) Error() string { return e.msg }

func fail(format string, args ...any) {
	panic(&evalError{fmt.Sprintf(format, args...)})
}

// catchEval runs f and returns the evalError it raised, if any.
func catchEval(f func()) (err *evalError) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(*evalError)
			if !ok {
				panic(r)
			}
			err = e
		}
	}()
	f()
	return nil
}

func isLengthWord(s string) bool {
	l := strings.ToLower(s)
	return l == "length" || l == "size"
}

// ------------------------------------------------------------------ path resolution

// resolvePath completes, in place, a leaf name that is not a top-level column but sits under exactly
// one nested object or list ("city" for "customer.city"). Anything else is left for validation.
func resolvePath(p *[]string, rows []any) {
	if p == nil || len(*p) == 0 || len(rows) == 0 {
		return
	}
	head := (*p)[0]
	if isLengthWord(head) {
		return
	}
	var sample []*jdogo.Object
	for i, r := range rows {
		if i >= 200 {
			break
		}
		if o, ok := r.(*jdogo.Object); ok {
			sample = append(sample, o)
		}
	}
	for _, r := range sample {
		if r.Has(head) {
			return
		}
	}
	parents := map[string]bool{}
	for _, r := range sample {
		for _, k := range r.Keys() {
			v, _ := r.Get(k)
			switch x := v.(type) {
			case *jdogo.Object:
				if x.Has(head) {
					parents[k] = true
				}
			case []any:
				for _, item := range x {
					if o, ok := item.(*jdogo.Object); ok && o.Has(head) {
						parents[k] = true
						break
					}
				}
			}
		}
	}
	if len(parents) == 1 {
		for k := range parents {
			*p = append([]string{k}, *p...)
		}
	}
}

func condPaths(c cond) []*[]string {
	switch x := c.(type) {
	case *compareCond:
		return []*[]string{&x.path}
	case *inCond:
		return []*[]string{&x.path}
	case *pathCond:
		return []*[]string{&x.path}
	case *andCond:
		return append(condPaths(x.left), condPaths(x.right)...)
	case *orCond:
		return append(condPaths(x.left), condPaths(x.right)...)
	case *notCond:
		return condPaths(x.inner)
	}
	return nil
}

func resolveQuery(q *query, rows []any) {
	switch a := q.agg.(type) {
	case *ratio:
		resolveQuery(a.num, rows)
		if a.den != nil {
			resolveQuery(a.den, rows)
		}
	case *groupBy:
		resolvePath(&a.groupPath, rows)
		resolvePath(&a.agg.path, rows)
	case *agg:
		resolvePath(&a.path, rows)
	}
	if q.cond != nil {
		for _, p := range condPaths(q.cond) {
			resolvePath(p, rows)
		}
	}
}

func validatePath(path []string, rows []any) {
	if len(path) == 0 || len(rows) == 0 {
		return
	}
	level := rows
	for _, curr := range path {
		var next []any
		found := false
		for _, obj := range level {
			switch x := obj.(type) {
			case *jdogo.Object:
				if v, ok := x.Get(curr); ok {
					found = true
					next = append(next, v)
				}
			case []any:
				if isLengthWord(curr) {
					found = true
				}
				for _, item := range x {
					if o, ok := item.(*jdogo.Object); ok {
						if v, ok := o.Get(curr); ok {
							found = true
							next = append(next, v)
						}
					}
				}
			}
		}
		if !found {
			fail("Unknown column '%s'", curr)
		}
		level = next
	}
}

// ------------------------------------------------------------------ evaluation

// eachValue calls f with each leaf value pathValues would return, without building the list for the
// common case of a top-level field; it stops when f returns true and reports whether one did.
func eachValue(obj any, path []string, f func(any) bool) bool {
	if o, ok := obj.(*jdogo.Object); ok && len(path) == 1 {
		v, _ := o.Get(path[0])
		return f(v)
	}
	for _, v := range pathValues(obj, path) {
		if f(v) {
			return true
		}
	}
	return false
}

// pathValues walks obj along path and returns the leaf values it reaches; a missing key gives nil.
func pathValues(obj any, path []string) []any {
	if obj == nil {
		return []any{nil}
	}
	if len(path) == 0 {
		return []any{obj}
	}
	curr, rest := path[0], path[1:]
	switch x := obj.(type) {
	case *jdogo.Object:
		v, ok := x.Get(curr)
		if !ok {
			return []any{nil}
		}
		if len(rest) == 0 {
			return []any{v}
		}
		return pathValues(v, rest)
	case []any:
		if len(path) == 1 && isLengthWord(curr) {
			first, _ := firstObject(x)
			if first == nil || !first.Has(curr) {
				return []any{int64(len(x))}
			}
		}
		var res []any
		for _, item := range x {
			res = append(res, pathValues(item, path)...)
		}
		return res
	}
	fail("Cannot traverse path '%s' on non-object %s", curr, pyType(obj))
	return nil
}

// firstObject returns the list's first item when it is an object.
func firstObject(list []any) (*jdogo.Object, bool) {
	if len(list) == 0 {
		return nil, false
	}
	o, ok := list[0].(*jdogo.Object)
	return o, ok
}

// fieldPresent reports, for each place the path leads to, whether its last field is there (null counts).
func fieldPresent(obj any, path []string) []bool {
	if len(path) == 0 {
		return []bool{true}
	}
	if list, ok := obj.([]any); ok {
		var res []bool
		for _, item := range list {
			res = append(res, fieldPresent(item, path)...)
		}
		return res
	}
	o, ok := obj.(*jdogo.Object)
	if !ok {
		return []bool{false}
	}
	next, ok := o.Get(path[0])
	if !ok {
		return []bool{false}
	}
	if len(path) == 1 {
		return []bool{true}
	}
	if next == nil {
		return []bool{false}
	}
	return fieldPresent(next, path[1:])
}

func anyTrue(bs []bool) bool {
	for _, b := range bs {
		if b {
			return true
		}
	}
	return false
}

func compareValues(a any, op string, b any) bool {
	if a == nil || b == nil {
		switch op {
		case "=":
			return a == nil && b == nil
		case "!=":
			return !(a == nil && b == nil)
		}
		return false
	}
	aNum, bNum := isNum(a), isNum(b)
	if aNum != bNum {
		fail("Type mismatch: cannot compare %s with %s", pyType(a), pyType(b))
	}
	ab, aBool := a.(bool)
	bb, bBool := b.(bool)
	if aBool || bBool {
		if !(aBool && bBool) {
			fail("Type mismatch: cannot compare boolean with %s", pyType(b))
		}
		switch op {
		case "=":
			return ab == bb
		case "!=":
			return ab != bb
		}
		fail("Unsupported operator '%s' for booleans", op)
	}
	as, aStr := a.(string)
	bs, bStr := b.(string)
	if aStr && bStr {
		return strOp(as, op, bs)
	}
	if aNum && bNum {
		return numOp(a, op, b)
	}
	fail("Unsupported comparison between %s and %s", pyType(a), pyType(b))
	return false
}

func flattenAnd(c cond) []cond {
	if a, ok := c.(*andCond); ok {
		return append(flattenAnd(a.left), flattenAnd(a.right)...)
	}
	return []cond{c}
}

func isItemCond(c cond, listName string) bool {
	paths := condPaths(c)
	if len(paths) == 0 {
		return false
	}
	for _, pp := range paths {
		p := *pp
		if len(p) < 2 || p[0] != listName {
			return false
		}
		if len(p) == 2 && (p[1] == "length" || p[1] == "size") {
			return false
		}
	}
	return true
}

func evalCond(c cond, row any) bool {
	switch x := c.(type) {
	case *orCond:
		return evalCond(x.left, row) || evalCond(x.right, row)
	case *andCond:
		if x.conjuncts == nil {
			x.conjuncts = flattenAnd(x)
		}
		conjuncts := x.conjuncts
		var handled map[cond]bool
		if o, ok := row.(*jdogo.Object); ok {
			// Conditions on the same list must hold for one item together, not for different items.
			for _, lk := range o.Keys() {
				lv, _ := o.Get(lk)
				items, ok := lv.([]any)
				if !ok {
					continue
				}
				var itemConds []cond
				for _, cj := range conjuncts {
					if isItemCond(cj, lk) {
						itemConds = append(itemConds, cj)
					}
				}
				if len(itemConds) <= 1 {
					continue
				}
				matched := false
				for _, item := range items {
					env := jdogo.NewObject(lk, []any{item})
					all := true
					for _, ic := range itemConds {
						if !evalCond(ic, env) {
							all = false
							break
						}
					}
					if all {
						matched = true
						break
					}
				}
				if !matched {
					return false
				}
				if handled == nil {
					handled = map[cond]bool{}
				}
				for _, ic := range itemConds {
					handled[ic] = true
				}
			}
		}
		for _, cj := range conjuncts {
			if !handled[cj] && !evalCond(cj, row) {
				return false
			}
		}
		return true
	case *notCond:
		return !evalCond(x.inner, row)
	case *compareCond:
		return eachValue(row, x.path, func(v any) bool { return compareValues(v, x.op, x.value) })
	case *inCond:
		return eachValue(row, x.path, func(v any) bool {
			if v == nil {
				return false
			}
			for _, t := range x.values {
				if compareValues(v, "=", t) {
					return true
				}
			}
			return false
		})
	case *pathCond:
		switch x.kind {
		case "null":
			return eachValue(row, x.path, func(v any) bool { return v == nil })
		case "not null":
			return eachValue(row, x.path, func(v any) bool { return v != nil })
		case "missing":
			return !anyTrue(fieldPresent(row, x.path))
		default: // present
			return anyTrue(fieldPresent(row, x.path))
		}
	}
	fail("Unknown condition type: %T", c)
	return false
}

// aggregateValues extracts an aggregate's values from a row. When the path goes through a list of
// objects, only the items that satisfy the condition on their own are counted.
func aggregateValues(row any, path []string, c cond) []any {
	if o, ok := row.(*jdogo.Object); ok {
		if v, _ := o.Get(path[0]); v != nil {
			if items, ok := v.([]any); ok {
				var res []any
				for _, item := range items {
					matches := true
					if c != nil {
						env := jdogo.NewObject(path[0], []any{item})
						if err := catchEval(func() { matches = evalCond(c, env) }); err != nil {
							matches = true // the condition reads fields outside this item
						}
					}
					if matches {
						res = append(res, pathValues(item, path[1:])...)
					}
				}
				return res
			}
		}
	}
	return pathValues(row, path)
}

// eachAggregateValue calls f with each of aggregateValues' values, without building the list for a
// top-level field that is not a list.
func eachAggregateValue(row any, path []string, c cond, f func(any)) {
	if o, ok := row.(*jdogo.Object); ok && len(path) == 1 {
		v, _ := o.Get(path[0])
		if _, isList := v.([]any); !isList {
			f(v)
			return
		}
	}
	for _, v := range aggregateValues(row, path, c) {
		f(v)
	}
}

// findIDColumn returns the first column named like an ID (id, *_id, *Id) whose values are all present
// and unique, or "".
func findIDColumn(data []any) string {
	if len(data) == 0 {
		return ""
	}
	first, ok := data[0].(*jdogo.Object)
	if !ok {
		return ""
	}
	for _, c := range first.Keys() {
		lower := strings.ToLower(c)
		if !(lower == "id" || strings.HasSuffix(lower, "_id") || strings.HasSuffix(c, "Id")) {
			continue
		}
		seen := make(map[string]bool, len(data))
		usable := true
		for _, row := range data {
			var v any
			if o, ok := row.(*jdogo.Object); ok {
				v, _ = o.Get(c)
			}
			if v == nil || v == "" || isNaN(v) {
				usable = false
				break
			}
			seen[pyStr(v)] = true
		}
		if usable && len(seen) == len(data) {
			return c
		}
	}
	return ""
}

// distinctKey identifies a value for count distinct: a whole float counts as its integer.
func distinctKey(v any) string {
	switch x := v.(type) {
	case bool:
		return "b:" + strconv.FormatBool(x)
	case string:
		return "s:" + x
	case int64:
		return "i:" + strconv.FormatInt(x, 10)
	case *big.Int:
		return "i:" + x.String()
	case float64:
		if !math.IsInf(x, 0) && !math.IsNaN(x) && x == math.Trunc(x) {
			i, _ := new(big.Float).SetFloat64(x).Int(nil)
			return "i:" + i.String()
		}
		return "f:" + pyFloat(x)
	}
	fail("Evaluation error: unhashable type: '%s'", pyType(v))
	return ""
}

// groupKey identifies a group: equal numbers (and true/1, false/0) share a group, as in the reference.
func groupKey(v any) string {
	if b, ok := v.(bool); ok {
		if b {
			return "i:1"
		}
		return "i:0"
	}
	return distinctKey(v)
}

func exactSum(values []any) any {
	allInt := true
	for _, v := range values {
		if !isInt(v) {
			allInt = false
			break
		}
	}
	if allInt {
		var small int64 // added in int64 until a value or the total does not fit
		total := new(big.Int)
		for _, v := range values {
			if x, ok := v.(int64); ok {
				if s := small + x; (x >= 0) == (s >= small) {
					small = s
					continue
				}
			}
			total.Add(total, toBigInt(v))
		}
		return intValue(total.Add(total, big.NewInt(small)))
	}
	total := new(big.Rat)
	digits := 0
	for _, v := range values {
		total.Add(total, asWritten(v))
		if f, ok := v.(float64); ok {
			digits = max(digits, fracDigits(f))
		}
	}
	if f, _ := total.Float64(); !math.IsInf(f, 0) && asWritten(f).Cmp(total) == 0 {
		return f // a float holds the total exactly (1.5 + 2.5 is 4.0)
	}
	if total.IsInt() {
		return intValue(new(big.Int).Set(total.Num())) // a whole total too large for a float to hold exactly
	}
	return plainDecimal(total, digits)
}

func exactAvg(values []any) float64 {
	total := new(big.Rat)
	for _, v := range values {
		total.Add(total, asWritten(v))
	}
	f, _ := total.Quo(total, new(big.Rat).SetInt64(int64(len(values)))).Float64()
	return f
}

type groupScore struct {
	score float64
	idx   int
	key   any
}

func okResult(value any, matched int, refs []any, capped bool) Result {
	return Result{OK: true, Value: value, MatchedRows: matched, RowRefs: refs, RowRefsCapped: capped}
}

func failResult(msg string) Result {
	return Result{Error: msg, RowRefs: []any{}}
}

func evaluate(q *query, data []any, withRefs bool) (res Result) {
	if r, ok := q.agg.(*ratio); ok {
		return evaluateRatio(r, data, withRefs)
	}
	if err := catchEval(func() { res = evaluateAgg(q, data, withRefs) }); err != nil {
		return failResult(err.msg)
	}
	return res
}

func evaluateAgg(q *query, data []any, withRefs bool) Result {
	if len(data) == 0 {
		switch a := q.agg.(type) {
		case *groupBy:
			if a.rankAll || a.having != nil || a.limit > 1 {
				return okResult([]any{}, 0, []any{}, false)
			}
			return okResult(nil, 0, []any{}, false)
		case *agg:
			switch a.name {
			case "count", "count_distinct", "sum":
				return okResult(int64(0), 0, []any{}, false)
			}
			return okResult(nil, 0, []any{}, false)
		}
	}

	var paths [][]string
	switch a := q.agg.(type) {
	case *groupBy:
		paths = append(paths, a.groupPath)
		if len(a.agg.path) > 0 {
			paths = append(paths, a.agg.path)
		}
	case *agg:
		if len(a.path) > 0 {
			paths = append(paths, a.path)
		}
	}
	if q.cond != nil {
		for _, p := range condPaths(q.cond) {
			paths = append(paths, *p)
		}
	}
	for _, p := range paths {
		validatePath(p, data)
	}

	matching := data
	if q.cond != nil {
		matching = nil
		for _, row := range data {
			if evalCond(q.cond, row) {
				matching = append(matching, row)
			}
		}
	}
	matched := len(matching)
	refs := []any{}
	if withRefs {
		idCol := findIDColumn(data)
		for idx, row := range data {
			if len(refs) >= RowRefsCap {
				break
			}
			if q.cond == nil || evalCond(q.cond, row) {
				var ref any = idx
				if o, ok := row.(*jdogo.Object); ok && idCol != "" {
					if v, ok := o.Get(idCol); ok {
						ref = v
					}
				}
				refs = append(refs, ref)
			}
		}
	}
	capped := withRefs && matched > RowRefsCap
	done := func(v any) Result { return okResult(v, matched, refs, capped) }

	if g, ok := q.agg.(*groupBy); ok {
		return evaluateGroupBy(g, q.cond, matching, done)
	}
	a := q.agg.(*agg)
	switch a.name {
	case "count":
		return done(int64(matched))
	case "count_distinct":
		if len(a.path) == 0 {
			return failResult("count distinct requires column path")
		}
		unique := map[string]bool{}
		for _, r := range matching {
			for _, v := range aggregateValues(r, a.path, q.cond) {
				if v != nil {
					unique[distinctKey(v)] = true
				}
			}
		}
		return done(int64(len(unique)))
	}

	if len(a.path) == 0 {
		return failResult(fmt.Sprintf("Aggregate '%s' requires path", a.name))
	}
	var values []any
	nText := 0
	var bad any
	for _, r := range matching {
		eachAggregateValue(r, a.path, q.cond, func(v any) {
			if v == nil || bad != nil {
				return
			}
			if _, ok := v.(string); ok && (a.name == "min" || a.name == "max") {
				values = append(values, v) // text and ISO timestamps compare as text
				nText++
				return
			}
			if !isNum(v) {
				bad = v
				return
			}
			values = append(values, v)
		})
		if bad != nil {
			return failResult(fmt.Sprintf("Non-numeric value in %s: %s", a.name, pyStr(bad)))
		}
	}
	if nText > 0 && nText < len(values) {
		return failResult(fmt.Sprintf("Mixed text and numbers in %s", a.name))
	}
	for _, v := range values {
		if nonFinite(v) {
			return failResult(fmt.Sprintf("Value out of range in %s: a value is not a finite number", a.name))
		}
	}
	if a.name == "sum" {
		if len(values) == 0 {
			return done(int64(0))
		}
		return done(exactSum(values))
	}
	if len(values) == 0 {
		switch a.name {
		case "avg", "min", "max", "median":
			return done(nil)
		}
	}
	switch a.name {
	case "avg":
		avg := exactAvg(values)
		if math.IsInf(avg, 0) || math.IsNaN(avg) {
			return failResult("Value out of range in avg: the result is not a finite number")
		}
		return done(avg)
	case "min", "max":
		best := values[0]
		for _, v := range values[1:] {
			if c := orderValues(v, best); (a.name == "min" && c < 0) || (a.name == "max" && c > 0) {
				best = v
			}
		}
		return done(best)
	case "median":
		ordered := append([]any(nil), values...)
		sort.SliceStable(ordered, func(i, j int) bool { return numCmp(ordered[i], ordered[j]) < 0 })
		mid := len(ordered) / 2
		if len(ordered)%2 == 1 {
			return done(ordered[mid])
		}
		// halve each first: the midpoint of two huge values must not overflow
		return done(divide(ordered[mid-1], int64(2)) + divide(ordered[mid], int64(2)))
	}
	return failResult("Unknown aggregate " + a.name)
}

// orderValues compares two numbers, or two strings.
func orderValues(a, b any) int {
	if as, ok := a.(string); ok {
		return strings.Compare(as, b.(string))
	}
	return numCmp(a, b)
}

func evaluateGroupBy(g *groupBy, c cond, matching []any, done func(any) Result) Result {
	index := map[string]int{}
	var keys []any
	var members [][]any
	for _, r := range matching {
		for _, gv := range pathValues(r, g.groupPath) {
			if gv == nil {
				continue
			}
			k := groupKey(gv)
			i, ok := index[k]
			if !ok {
				i = len(keys)
				index[k] = i
				keys = append(keys, gv)
				members = append(members, nil)
			}
			members[i] = append(members[i], r)
		}
	}
	if len(keys) == 0 {
		return done(nil)
	}

	var scores []groupScore
	for gi, rows := range members {
		var score float64
		if g.agg.name == "count" {
			score = float64(len(rows))
		} else {
			var vals []any
			finite := true
			for _, r := range rows {
				for _, v := range aggregateValues(r, g.agg.path, c) {
					if v == nil {
						continue
					}
					if !isNum(v) {
						return failResult(fmt.Sprintf("Non-numeric value in %s: %s", g.agg.name, pyStr(v)))
					}
					vals = append(vals, v)
					finite = finite && !nonFinite(v)
				}
			}
			switch {
			case len(vals) == 0:
				if g.agg.name != "sum" {
					continue // an average of nothing: the group has no score
				}
				score = 0
			case !finite:
				for _, v := range vals {
					score += toFloat(v)
				}
				if g.agg.name == "avg" {
					score /= float64(len(vals))
				}
			case g.agg.name == "avg":
				score = exactAvg(vals)
			default:
				// the exact total, rounded once: groups rank by the totals they report
				total := new(big.Rat)
				for _, v := range vals {
					total.Add(total, asWritten(v))
				}
				score, _ = total.Float64()
			}
		}
		scores = append(scores, groupScore{score, gi, keys[gi]})
	}

	if g.having != nil {
		out := []any{}
		for _, s := range scores {
			if compareValues(s.score, g.having.op, g.having.bound) {
				out = append(out, s.key)
			}
		}
		return done(out)
	}
	keysOf := func(ss []groupScore) []any {
		out := make([]any, len(ss))
		for i, s := range ss {
			out[i] = s.key
		}
		return out
	}
	byScore := func(desc bool) []groupScore {
		ordered := append([]groupScore(nil), scores...)
		sort.SliceStable(ordered, func(i, j int) bool {
			if desc {
				return ordered[i].score > ordered[j].score
			}
			return ordered[i].score < ordered[j].score
		})
		return ordered
	}
	if g.rankAll {
		return done(keysOf(byScore(true)))
	}
	if g.limit > 1 {
		ordered := byScore(g.order == "top")
		if len(ordered) > g.limit && ordered[g.limit-1].score == ordered[g.limit].score {
			cut := ordered[g.limit-1].score
			var tied []string
			for _, s := range ordered {
				if s.score == cut {
					tied = append(tied, pyStr(s.key))
				}
			}
			return failResult(fmt.Sprintf("Tie at position %d between groups: %s", g.limit, strings.Join(tied, ", ")))
		}
		if len(ordered) > g.limit {
			ordered = ordered[:g.limit]
		}
		return done(keysOf(ordered))
	}
	if len(scores) == 0 {
		return done(nil)
	}
	ordered := byScore(g.order == "top")
	win := ordered[0].score
	var tied []groupScore
	for _, s := range ordered {
		if s.score == win {
			tied = append(tied, s)
		}
	}
	if len(tied) > 1 {
		sort.SliceStable(tied, func(i, j int) bool { return tied[i].idx < tied[j].idx })
		names := make([]string, len(tied))
		for i, s := range tied {
			names[i] = pyStr(s.key)
		}
		return failResult("Tie between groups: " + strings.Join(names, ", "))
	}
	return done(ordered[0].key)
}

func evaluateRatio(r *ratio, data []any, withRefs bool) Result {
	if a, ok := r.num.agg.(*agg); r.den == nil && (!ok || a.name != "count") {
		// percent(A) divides by the row count, which only makes sense when A counts rows
		return failResult(fmt.Sprintf("%s of %s needs a denominator, for example %s(%s, %s)",
			r.name(), r.num.agg, r.name(), r.num, r.num.agg))
	}
	num := evaluate(r.num, data, withRefs)
	if !num.OK {
		return num
	}
	var denValue any = int64(len(data))
	if r.den != nil {
		den := evaluate(r.den, data, false)
		if !den.OK {
			return den
		}
		denValue = den.Value
	}
	for _, v := range []any{num.Value, denValue} {
		if !isNum(v) {
			return failResult(fmt.Sprintf("%s needs numeric parts, got %s", r.name(), pyRepr(v)))
		}
	}
	if numCmp(denValue, int64(0)) == 0 {
		return failResult(r.name() + ": the denominator is 0")
	}
	value := divide(num.Value, denValue)
	if r.percent {
		value *= 100
	}
	return okResult(value, num.MatchedRows, num.RowRefs, num.RowRefsCapped)
}
