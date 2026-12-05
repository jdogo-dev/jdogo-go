package jdogo

import (
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The readable encoder (Java DocCodec.encodeLegibleKeys, Python encode_readable, TypeScript
// encodeReadable): full key names and values, no differences, dictionaries or ditto marks. Columns may
// still hoist a shared prefix or suffix, and wide sparse rows use '@:' record lines (spec 2.3 rule 3.2).
// Every reader decodes it.

const (
	sparseMinColumns      = 8
	sparseMaxFill         = 0.5
	promptMissingShare    = 0.2
	promptHybridMaxGrowth = 1.5
	uniformSampleRows     = 64
)

var (
	isoDateTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:\d{2})?)?$`)
	hybridName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.\-]*$`)
	numberToken = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
)

type readableOpts struct {
	nest      bool
	question  string
	sawNested bool
}

// ------------------------------------------------------------------ values

func readableInline(v any, inWrap, top bool) string {
	var b strings.Builder
	appendReadable(&b, v, inWrap, top)
	return b.String()
}

func appendReadable(b *strings.Builder, v any, inWrap, top bool) {
	switch x := v.(type) {
	case float64:
		b.WriteString(javaDouble(x))
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			appendReadable(b, e, inWrap, false)
		}
		b.WriteByte(']')
	case *Object:
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(writeKey(k))
			b.WriteByte(':')
			appendReadable(b, x.vals[k], inWrap, false)
		}
		b.WriteByte('}')
	default: // null, booleans, integers and strings are written as in compact documents
		appendInline(b, v, inWrap, top)
	}
}

// javaType names a value's type as Jackson would parse it, so equality follows Java's Objects.equals.
func javaType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case int64, *big.Int:
		return "int"
	case float64:
		return "float"
	case string:
		return "str"
	case []any:
		return "list"
	case *Object:
		return "map"
	}
	return "other"
}

// javaEquals is java.util.Objects.equals for parsed JSON: 1 and 1.0 differ, NaN equals NaN, 0.0 and
// -0.0 differ, and objects compare by keys regardless of order.
func javaEquals(a, b any) bool {
	if javaType(a) != javaType(b) {
		return false
	}
	switch x := a.(type) {
	case float64:
		y := b.(float64)
		if math.IsNaN(x) {
			return math.IsNaN(y)
		}
		return x == y && math.Signbit(x) == math.Signbit(y)
	case *big.Int, int64:
		return compareNumbers(a, b) == 0
	case []any:
		y := b.([]any)
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if !javaEquals(x[i], y[i]) {
				return false
			}
		}
		return true
	case *Object:
		y := b.(*Object)
		if x.Len() != y.Len() {
			return false
		}
		for _, k := range x.keys {
			yv, ok := y.vals[k]
			if !ok || !javaEquals(x.vals[k], yv) {
				return false
			}
		}
		return true
	}
	return a == b
}

// ------------------------------------------------------------------ shape

// keyShape returns the column order and whether every row has exactly those keys in that order.
func keyShape(maps []*Object) (keys []string, uniform, ok bool) {
	if len(maps) == 0 {
		return nil, true, true
	}
	first := maps[0].keys
	uniform = true
	for _, m := range maps[1:] {
		if !equalKeys(m.keys, first) {
			uniform = false
			break
		}
	}
	if uniform {
		return first, true, true
	}
	keys, ok = columnOrder(maps)
	return keys, false, ok
}

func equalKeys(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func readableFields(maps []*Object, o *readableOpts) []*field {
	keys, uniform, ok := keyShape(maps)
	if !ok {
		return nil
	}
	return readableFieldsShape(maps, o, keys, uniform)
}

func readableFieldsShape(maps []*Object, o *readableOpts, keys []string, uniform bool) []*field {
	if len(keys) == 0 {
		return nil
	}
	n := len(maps)
	rows := maps
	if uniform && n > uniformSampleRows {
		rows = maps[:uniformSampleRows] // uniform rows: column forms come from a sample, then are checked
	}
	out := make([]*field, 0, len(keys))
	for i, k := range keys {
		col := make([]any, len(rows))
		absent := make([]bool, len(rows))
		for r, m := range rows {
			v, ok := m.Get(k)
			col[r], absent[r] = v, !ok
		}
		f := readableField(k, col, absent, o, i == 0)
		for _, m := range maps[len(rows):] {
			v, _ := m.Get(k)
			if f.kind == kindConst && !javaEquals(f.constVal, v) {
				f.kind, f.constVal = kindAny, nil
				break
			}
			if f.kind == kindAffix {
				s, isStr := v.(string)
				if !isStr || !strings.HasPrefix(s, f.prefix) || !strings.HasSuffix(s, f.suffix) {
					f.kind, f.prefix, f.suffix = kindAny, "", ""
					break
				}
			}
		}
		out = append(out, f)
	}
	collapseGuard(out, keys, maps, false)
	return out
}

func readableField(name string, vals []any, absent []bool, o *readableOpts, isFirst bool) *field {
	hasAbsent, hasNull, complexVal, seen := false, false, false, false
	var present, nonNull []any
	for i, v := range vals {
		switch {
		case absent[i]:
			hasAbsent = true
			continue
		case v == nil:
			hasNull = true
		case !seen:
			seen = true
			switch v.(type) {
			case []any, *Object:
				complexVal = true
			}
		}
		present = append(present, v)
		if v != nil {
			nonNull = append(nonNull, v)
		}
	}
	f := &field{name: name}
	if !complexVal && o.nest {
		if !hasAbsent && len(vals) >= 2 {
			optimizeReadable(f, vals, o, isFirst)
		}
		return f
	}
	if o.nest && len(nonNull) > 0 {
		if objs, ok := allObjects(nonNull); ok {
			if sub := readableFields(objs, o); len(sub) > 0 {
				f.kind, f.sub, f.wrapped = kindObj, sub, hasAbsent || hasNull
				o.sawNested = true
				return f
			}
		} else if items, nullItem, ok := objectItems(nonNull); ok && len(items) > 0 {
			if sub := readableFields(items, o); len(sub) > 0 {
				f.kind, f.sub, f.wrapped = kindArr, sub, nullItem || cellCount(sub) <= 1
				o.sawNested = true
				return f
			}
		}
	}
	if !hasAbsent && len(present) >= 2 {
		optimizeReadable(f, present, o, isFirst)
	}
	return f
}

// objectItems collects the objects of lists whose items are all objects or null.
func objectItems(vals []any) (items []*Object, nullItem, ok bool) {
	for _, v := range vals {
		list, isList := v.([]any)
		if !isList {
			return nil, false, false
		}
		for _, e := range list {
			switch x := e.(type) {
			case nil:
				nullItem = true
			case *Object:
				items = append(items, x)
			default:
				return nil, false, false
			}
		}
	}
	return items, nullItem, true
}

// ------------------------------------------------------------------ prefixes and suffixes

func readableTokens(s string) int {
	if s == "" {
		return 0
	}
	return max(1, tokenEstimate(s))
}

func readableStringCost(s string) int {
	if s == "" {
		return 1
	}
	cost := readableTokens(s)
	if needsQuoteRaw(s, false, false) {
		cost += 2
	}
	return cost
}

func isIdentifierColumn(name string, vals []string, isFirst bool) bool {
	lower := strings.ToLower(name)
	switch lower {
	case "id", "key", "uuid", "ref", "sku":
		return true
	}
	for _, sfx := range []string{"_id", "_key", "_uuid", "_ref"} {
		if strings.HasSuffix(lower, sfx) {
			return true
		}
	}
	if !isFirst || len(vals) == 0 {
		return false
	}
	seen := make(map[string]bool, len(vals))
	for _, v := range vals {
		if seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

// letterOrDigitRune is Java's Character.isLetterOrDigit on one UTF-16 unit: false outside the BMP.
func letterOrDigitRune(r rune) bool {
	return r <= 0xFFFF && (isLetter16(uint16(r)) || isDigit16(uint16(r)))
}

// quotedByQuestion: whether the question quotes one of the values as a whole word; such columns stay
// verbatim so a model can match them.
func quotedByQuestion(vals []string, question string) bool {
	if question == "" {
		return false
	}
	seen := map[string]bool{}
	for _, s := range vals {
		if len16(s) < 2 || seen[s] {
			continue
		}
		seen[s] = true
		for from := 0; from <= len(question); {
			at := strings.Index(question[from:], s)
			if at < 0 {
				break
			}
			at += from
			end := at + len(s)
			before, _ := utf8.DecodeLastRuneInString(question[:at])
			after, _ := utf8.DecodeRuneInString(question[end:])
			leftOK := at == 0 || !letterOrDigitRune(before)
			rightOK := end == len(question) || !letterOrDigitRune(after)
			if leftOK && rightOK {
				return true
			}
			_, size := utf8.DecodeRuneInString(question[at:])
			from = at + size
		}
		if len(seen) > 2000 {
			break
		}
	}
	return false
}

func isBareNumber(s string) bool {
	digit := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case isAsciiDigit(c):
			digit = true
		case c != '.' && c != '-' && c != '+':
			return false
		}
	}
	return digit
}

// strippingLeavesBareNumbers: whether removing the affixes leaves a bare number in at least half the
// values. Models then read the column as numbers, so the affix is not hoisted.
func strippingLeavesBareNumbers(vals []string, pfx, sfx string) bool {
	numeric, need := 0, len16(pfx)+len16(sfx)
	for _, s := range vals {
		if len16(s) >= need && isBareNumber(s[len(pfx):len(s)-len(sfx)]) {
			numeric++
		}
	}
	return len(vals) > 0 && numeric*2 >= len(vals)
}

func optimizeReadable(f *field, vals []any, o *readableOpts, isFirst bool) {
	f.trimIntegral = true
	first := vals[0]
	allSame := true
	for _, v := range vals[1:] {
		if !javaEquals(first, v) {
			allSame = false
			break
		}
	}
	if allSame {
		f.kind, f.constVal = kindConst, first
		return
	}
	strs, ok := stringValues(vals)
	if !ok {
		return
	}
	ident := isIdentifierColumn(f.name, strs, isFirst) || quotedByQuestion(strs, o.question) || allISODates(strs)
	if ident || len(strs) < 3 {
		return
	}
	pfx := snapPrefix(strs)
	sfx := snapSuffix(strs, len16(pfx))
	if (pfx != "" || sfx != "") && strippingLeavesBareNumbers(strs, pfx, sfx) {
		switch {
		case sfx != "" && !strippingLeavesBareNumbers(strs, "", sfx):
			pfx = ""
		case pfx != "" && sfx != "" && !strippingLeavesBareNumbers(strs, pfx, ""):
			sfx = ""
		default:
			pfx, sfx = "", ""
		}
	}
	if len16(pfx) < 2 && len16(sfx) < 2 {
		return
	}
	plain, cost := 0, 0
	if pfx != "" {
		cost += readableTokens(writeAffix(pfx)) + 1
	}
	if sfx != "" {
		cost += readableTokens(writeAffix(sfx)) + 1
	}
	for _, s := range strs {
		plain += readableStringCost(s)
		cost += readableStringCost(s[len(pfx) : len(s)-len(sfx)])
	}
	if float64(cost) < float64(plain)*0.95 {
		f.kind, f.prefix, f.suffix = kindAffix, pfx, sfx
	}
}

// allISODates: dates and timestamps stay whole, so a model can compare them with the times a question
// names (spec 2.3 rule 3.1).
func allISODates(strs []string) bool {
	for _, s := range strs {
		if !isoDateTime.MatchString(s) {
			return false
		}
	}
	return true
}

// ------------------------------------------------------------------ writers

func writeReadableSpecs(b *strings.Builder, fields []*field) {
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(writeKey(f.name))
		switch f.kind {
		case kindObj, kindArr:
			if f.kind == kindArr {
				b.WriteString("[]")
			}
			if f.wrapped {
				b.WriteByte('?')
			}
			b.WriteByte('{')
			writeReadableSpecs(b, f.sub)
			b.WriteByte('}')
		case kindConst:
			b.WriteByte('=')
			appendReadable(b, f.constVal, false, false)
		case kindAffix:
			if f.prefix != "" {
				b.WriteString("^" + writeAffix(f.prefix))
			}
			if f.suffix != "" {
				b.WriteString("$" + writeAffix(f.suffix))
			}
		}
	}
}

func writeReadableLeaf(f *field, v any, inWrap bool) string {
	if f.kind == kindAffix {
		s, ok := v.(string)
		if !ok {
			return "~"
		}
		if len(f.prefix)+len(f.suffix) > len(s) {
			return writeRawString(s, inWrap)
		}
		mid := s[len(f.prefix) : len(s)-len(f.suffix)]
		if strings.HasPrefix(mid, "~") || strings.HasPrefix(mid, "^") {
			return quote(mid) // a bare leading '~' or '^' reads as null or ditto (spec 2.3 rule 7.2)
		}
		return writeRawString(mid, inWrap)
	}
	if x, ok := v.(float64); ok && f.trimIntegral && !math.IsInf(x, 0) && wholeUnder1e15(x) && !(x == 0 && math.Signbit(x)) {
		return strconv.FormatInt(int64(x), 10)
	}
	return readableInline(v, inWrap, false)
}

func writeReadableFields(b *strings.Builder, fields []*field, m *Object, started, inWrap bool) bool {
	for _, f := range fields {
		if f.kind == kindConst {
			continue
		}
		v, present := m.Get(f.name)
		if f.kind == kindObj && !f.wrapped {
			sub, _ := v.(*Object)
			started = writeReadableFields(b, f.sub, sub, started, inWrap)
			continue
		}
		if started {
			b.WriteByte(',')
		}
		started = true
		if !present {
			continue
		}
		switch f.kind {
		case kindObj:
			if v == nil {
				b.WriteByte('~')
				continue
			}
			b.WriteByte('(')
			writeReadableFields(b, f.sub, v.(*Object), false, true)
			b.WriteByte(')')
		case kindArr:
			if v == nil {
				b.WriteByte('~')
				continue
			}
			b.WriteByte('[')
			for i, e := range v.([]any) {
				if i > 0 {
					b.WriteByte(';')
				}
				obj, _ := e.(*Object)
				switch {
				case !f.wrapped:
					writeReadableFields(b, f.sub, obj, false, inWrap)
				case obj == nil:
					b.WriteByte('~')
				default:
					b.WriteByte('(')
					writeReadableFields(b, f.sub, obj, false, true)
					b.WriteByte(')')
				}
			}
			b.WriteByte(']')
		default:
			b.WriteString(writeReadableLeaf(f, v, inWrap))
		}
	}
	return started
}

func readableTable(lead string, fields []*field, rows []*Object, keys []string, uniform bool) (string, bool) {
	var b strings.Builder
	b.WriteString(lead)
	writeReadableSpecs(&b, fields)
	flat := true
	for _, f := range fields {
		if f.kind == kindObj || f.kind == kindArr {
			flat = false
		}
	}
	if flat && keys == nil && uniform {
		for _, m := range rows {
			b.WriteByte('\n')
			first := true
			for _, f := range fields {
				if f.kind == kindConst {
					continue
				}
				if !first {
					b.WriteByte(',')
				}
				first = false
				v, _ := m.Get(f.name)
				b.WriteString(writeReadableLeaf(f, v, false))
			}
		}
		return b.String(), true
	}
	for r, m := range rows {
		b.WriteByte('\n')
		mark := b.Len()
		started := false
		if keys != nil {
			b.WriteString(writeRawString(keys[r], false))
			started = true
		}
		writeReadableFields(&b, fields, m, started, false)
		if b.Len() == mark {
			return "", false
		}
	}
	return b.String(), true
}

func readableMatrix(rows []any) (string, bool) {
	var b strings.Builder
	b.WriteString("@[]")
	for _, r := range rows {
		row := r.([]any)
		if len(row) == 0 {
			return "", false
		}
		b.WriteByte('\n')
		for i, x := range row {
			switch x.(type) {
			case []any, *Object:
				return "", false
			}
			if i > 0 {
				b.WriteByte(',')
			}
			appendReadable(&b, x, false, false)
		}
	}
	return b.String(), true
}

func readableWith(v any, o *readableOpts) (string, bool) {
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			return "", false
		}
		if maps, ok := allObjects(x); ok {
			keys, uniform, ok := keyShape(maps)
			if !ok || len(keys) == 0 {
				return "", false
			}
			fields := readableFieldsShape(maps, o, keys, uniform)
			if fields == nil || cellCount(fields) == 0 {
				return "", false
			}
			return readableTable("@", fields, maps, nil, uniform)
		}
		if len(x) >= 2 {
			for _, e := range x {
				if _, ok := e.([]any); !ok {
					return "", false
				}
			}
			return readableMatrix(x)
		}
		return "", false
	case *Object:
		if x.Len() == 0 {
			return "", false
		}
		if x.Len() >= 2 {
			if maps, ok := allObjects(objectValues(x)); ok {
				if keys, uniform, ok := keyShape(maps); ok && len(keys) > 0 {
					fields := readableFieldsShape(maps, o, keys, uniform)
					if fields != nil && cellCount(fields) > 0 {
						return readableTable("@{}", fields, maps, x.keys, uniform)
					}
				}
			}
		}
		one := []*Object{x}
		keys, uniform, ok := keyShape(one)
		if !ok || len(keys) == 0 {
			return "", false
		}
		fields := readableFieldsShape(one, o, keys, uniform)
		if fields == nil || cellCount(fields) == 0 {
			return "", false
		}
		return readableTable("@=", fields, one, nil, uniform)
	}
	return "", false
}

// ------------------------------------------------------------------ record lines ('@:')

func isHybridScalar(v any) bool {
	switch v.(type) {
	case nil, string, int64, *big.Int, float64, bool:
		return true
	}
	return false
}

func writeHybridScalar(v any) string {
	switch x := v.(type) {
	case nil:
		return "~"
	case bool:
		return strconv.FormatBool(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case *big.Int:
		return x.String()
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return "null"
		}
		if wholeUnder1e15(x) {
			return strconv.FormatInt(int64(x), 10)
		}
		return javaDouble(x) // a fraction keeps its leading zero: 0.5 reads as a number (spec 2.3 rule 7.4)
	}
	s := v.(string)
	bare := s != "" && s != "~" && s != "true" && s != "false" && !numberToken.MatchString(s) && s[0] != '{' && s[0] != '['
	if bare {
		bare = !strings.ContainsFunc(s, func(c rune) bool {
			return c <= ' ' || c == ',' || c == '=' || c == '"' || c == '\\'
		})
	}
	if bare {
		return s
	}
	return quote(s)
}

// isWideSparse: a list of objects whose union of keys is wide (8 or more) and mostly (over 50%) absent.
func isWideSparse(rows []*Object) bool {
	if len(rows) < 2 {
		return false
	}
	keys := map[string]bool{}
	present := 0
	for _, r := range rows {
		for _, k := range r.keys {
			keys[k] = true
		}
		present += r.Len()
	}
	if len(keys) < sparseMinColumns {
		return false
	}
	return float64(present) < sparseMaxFill*float64(len(keys))*float64(len(rows))
}

// hasMissingColumn: 5 or more objects, 3 or more field names, one missing from at least 20% of the rows.
func hasMissingColumn(rows []*Object) bool {
	if len(rows) < 5 {
		return false
	}
	counts := map[string]int{}
	for _, r := range rows {
		for _, k := range r.keys {
			counts[k]++
		}
	}
	if len(counts) < 3 {
		return false
	}
	for _, c := range counts {
		if float64(len(rows)-c) >= promptMissingShare*float64(len(rows)) {
			return true
		}
	}
	return false
}

// encodeHybrid writes '@:' and the leading fields every row has, then one row per line: those as CSV,
// every other field as ' name=value'.
func encodeHybrid(rows []*Object) (string, bool) {
	var dense []string
	denseSet := false
	for _, m := range rows {
		var prefix []string
		for _, k := range m.keys {
			if !hybridName.MatchString(k) {
				return "", false
			}
			if denseSet && len(prefix) >= len(dense) {
				continue
			}
			if denseSet && dense[len(prefix)] != k {
				break
			}
			if !isHybridScalar(m.vals[k]) {
				break
			}
			prefix = append(prefix, k)
		}
		if !denseSet {
			dense, denseSet = prefix, true
		} else if len(prefix) < len(dense) {
			dense = dense[:len(prefix)]
		}
	}
	for _, m := range rows {
		if len(dense) == 0 && m.Len() == 0 {
			return "", false
		}
		for _, k := range m.keys {
			if !hybridName.MatchString(k) {
				return "", false
			}
		}
	}
	var b strings.Builder
	b.WriteString("@:")
	b.WriteString(strings.Join(dense, ","))
	for _, m := range rows {
		b.WriteByte('\n')
		for i, k := range m.keys {
			val := m.vals[k]
			switch {
			case i < len(dense):
				if i > 0 {
					b.WriteByte(',')
				}
				b.WriteString(writeHybridScalar(val))
				continue
			case i > 0:
				b.WriteByte(' ')
			}
			b.WriteString(k + "=")
			if isHybridScalar(val) {
				b.WriteString(writeHybridScalar(val))
			} else {
				appendReadable(&b, val, false, false)
			}
		}
	}
	return b.String(), true
}

// ------------------------------------------------------------------ entry point

func encodeReadable(v any, question string, denseSparse bool) string {
	nested := &readableOpts{nest: true, question: question}
	res, ok := readableWith(v, nested)
	if !ok || nested.sawNested {
		if flat, fok := readableWith(v, &readableOpts{question: question}); fok && (!ok || len16(flat) <= len16(res)) {
			res, ok = flat, true
		}
	}
	list, isList := v.([]any)
	rows, allObjs := allObjects(list)
	if isList && allObjs && len(list) >= 2 && (!ok || (!denseSparse && strings.HasPrefix(res, "@") && isWideSparse(rows))) {
		if hybrid, hok := encodeHybrid(rows); hok {
			return hybrid
		}
	}
	if !denseSparse && ok && strings.HasPrefix(res, "@") && !strings.HasPrefix(res, "@:") && isList && allObjs && hasMissingColumn(rows) {
		if hybrid, hok := encodeHybrid(rows); hok && float64(len16(hybrid)) <= promptHybridMaxGrowth*float64(len16(res)) {
			return hybrid
		}
	}
	if ok {
		return res
	}
	return readableInline(v, false, true)
}
