package compute

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strings"

	jdogo "github.com/jdogo-dev/jdogo-go/v3"
)

var isoTimestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})\n?\z`)

// SchemaCard describes a table for the compute prompt: its row count and, per column, the type, null
// and missing counts, and the range or the values. The text is byte for byte the same in every SDK.
// Data that is not a list of records gives "Table: 0 rows\nColumns:".
func SchemaCard(data any) string {
	model, err := toModel(data)
	rows, ok := model.([]any)
	if err != nil || !ok || len(rows) == 0 {
		return "Table: 0 rows\nColumns:"
	}
	lines := []string{fmt.Sprintf("Table: %d rows", len(rows)), "Columns:"}

	var cols []string
	seen := map[string]bool{}
	for i, r := range rows {
		if i >= 50 { // the first 50 rows name the columns
			break
		}
		for _, p := range explore(r, "") {
			if !seen[p] {
				seen[p] = true
				cols = append(cols, p)
			}
		}
	}

	for _, col := range cols {
		if base, ok := strings.CutSuffix(col, "[]"); ok {
			parts := strings.Split(base, ".")
			minL, maxL, haveLen, nulls := 0, 0, false, 0
			for _, r := range rows {
				list, ok := single(r, parts).([]any)
				if !ok {
					nulls++
					continue
				}
				if !haveLen || len(list) < minL {
					minL = len(list)
				}
				if !haveLen || len(list) > maxL {
					maxL = len(list)
				}
				haveLen = true
			}
			desc := fmt.Sprintf("list of %d..%d", minL, maxL)
			if nulls > 0 {
				desc += fmt.Sprintf(", nulls: %d", nulls)
			}
			lines = append(lines, fmt.Sprintf("- %s (%s)", col, desc))
			continue
		}

		parts := strings.Split(col, ".")
		var vals []any
		for _, r := range rows {
			vals = append(vals, cardValues(r, parts)...)
		}

		nulls, missing := 0, 0
		if idx := strings.Index(col, "[]"); idx >= 0 {
			listParts := strings.Split(col[:idx], ".")
			var subParts []string
			if idx+3 < len(col) {
				subParts = strings.Split(col[idx+3:], ".")
			}
			for _, r := range rows {
				objs := []any{r}
				for _, p := range listParts {
					var next []any
					for _, obj := range objs {
						if o, ok := obj.(*jdogo.Object); ok {
							if v, ok := o.Get(p); ok {
								next = append(next, v)
							}
						}
					}
					objs = next
				}
				for _, obj := range objs {
					list, ok := obj.([]any)
					if !ok {
						continue
					}
					for _, item := range list {
						if iv := cardValues(item, subParts); len(iv) == 0 || hasNil(iv) {
							nulls++
						}
					}
				}
			}
		} else {
			for _, r := range rows {
				if !anyTrue(fieldPresent(r, parts)) {
					missing++ // the field is not there at all
					continue
				}
				if rv := cardValues(r, parts); len(rv) == 0 || hasNil(rv) {
					nulls++
				}
			}
		}

		var nonNull []any
		for _, v := range vals {
			if v != nil {
				nonNull = append(nonNull, v)
			}
		}
		colType, desc := describe(nonNull)
		typeDesc := colType
		if nulls > 0 {
			typeDesc += fmt.Sprintf(", nulls: %d", nulls)
		}
		if missing > 0 {
			typeDesc += fmt.Sprintf(", missing: %d", missing)
		}
		lines = append(lines, fmt.Sprintf("- %s (%s): %s", col, typeDesc, desc))
	}
	return strings.Join(lines, "\n")
}

func describe(values []any) (string, string) {
	if len(values) == 0 {
		return "null", "null [all null]"
	}
	allBool, allNum := true, true
	for _, v := range values {
		_, b := v.(bool)
		allBool = allBool && b
		allNum = allNum && isNum(v)
	}
	switch {
	case allBool:
		hasFalse, hasTrue := false, false
		for _, v := range values {
			if v.(bool) {
				hasTrue = true
			} else {
				hasFalse = true
			}
		}
		var parts []string
		if hasFalse {
			parts = append(parts, "false")
		}
		if hasTrue {
			parts = append(parts, "true")
		}
		return "boolean", "[" + strings.Join(parts, ", ") + "]"
	case allNum:
		lo, hi := values[0], values[0]
		for _, v := range values[1:] {
			if numCmp(v, lo) < 0 {
				lo = v
			}
			if numCmp(v, hi) > 0 {
				hi = v
			}
		}
		var examples []string
		seen := map[string]bool{}
		for _, v := range values {
			s := cardNumber(v)
			if !seen[s] {
				seen[s] = true
				examples = append(examples, s)
				if len(examples) == 3 {
					break
				}
			}
		}
		return "number", fmt.Sprintf("%s..%s [e.g. %s]", cardNumber(lo), cardNumber(hi), strings.Join(examples, ", "))
	}
	var distinct []string
	seen := map[string]bool{}
	for _, v := range values {
		s := pyStr(v)
		if !seen[s] {
			seen[s] = true
			distinct = append(distinct, s)
		}
	}
	if len(distinct) <= 30 {
		sorted := append([]string(nil), distinct...)
		sort.Strings(sorted)
		return "string", pyJSONList(sorted)
	}
	allTS := true
	for _, s := range distinct {
		if !isoTimestamp.MatchString(s) {
			allTS = false
			break
		}
	}
	if allTS {
		lo, hi := distinct[0], distinct[0]
		for _, s := range distinct[1:] {
			lo, hi = min(lo, s), max(hi, s)
		}
		return "string", fmt.Sprintf("%d timestamps, %s..%s", len(distinct), lo, hi)
	}
	examples := make([]string, 3)
	for i := range examples {
		examples[i] = pyJSONString(distinct[i])
	}
	return "string", fmt.Sprintf("%d values [e.g. %s]", len(distinct), strings.Join(examples, ", "))
}

// cardNumber writes a whole number without a fraction (150000.0 as 150000).
func cardNumber(v any) string {
	if f, ok := v.(float64); ok && !math.IsInf(f, 0) && f == math.Trunc(f) {
		i, _ := new(big.Float).SetFloat64(f).Int(nil)
		return i.String()
	}
	return pyStr(v)
}

func hasNil(vs []any) bool {
	for _, v := range vs {
		if v == nil {
			return true
		}
	}
	return false
}

// explore lists a record's column paths: nested objects as a.b, lists as a[] and, for a list of
// objects, the fields of its first item as a[].b.
func explore(obj any, prefix string) []string {
	o, ok := obj.(*jdogo.Object)
	if !ok {
		return nil
	}
	var paths []string
	for _, k := range o.Keys() {
		v, _ := o.Get(k)
		p := k
		if prefix != "" {
			p = prefix + "." + k
		}
		switch x := v.(type) {
		case *jdogo.Object:
			paths = append(paths, explore(x, p)...)
		case []any:
			listCol := p + "[]"
			paths = append(paths, listCol)
			if first, ok := firstObject(x); ok {
				paths = append(paths, explore(first, listCol)...)
			}
		default:
			paths = append(paths, p)
		}
	}
	return paths
}

func single(r any, parts []string) any {
	if r == nil || len(parts) == 0 {
		return r
	}
	curr := strings.TrimSuffix(parts[0], "[]")
	if o, ok := r.(*jdogo.Object); ok {
		v, _ := o.Get(curr)
		return single(v, parts[1:])
	}
	return nil
}

func cardValues(r any, parts []string) []any {
	if r == nil || len(parts) == 0 {
		return nil
	}
	curr, rest := parts[0], parts[1:]
	o, ok := r.(*jdogo.Object)
	if !ok {
		return nil
	}
	if base, isList := strings.CutSuffix(curr, "[]"); isList {
		v, _ := o.Get(base)
		list, ok := v.([]any)
		if !ok {
			return nil
		}
		var res []any
		for _, item := range list {
			if len(rest) > 0 {
				res = append(res, cardValues(item, rest)...)
			} else {
				res = append(res, item)
			}
		}
		return res
	}
	v, _ := o.Get(curr)
	if len(rest) == 0 {
		if v == nil {
			return nil
		}
		return []any{v}
	}
	return cardValues(v, rest)
}
