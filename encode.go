package jdogo

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// The compact encoder: the lossless document format, byte for byte the same as the Java, Python and
// TypeScript SDKs write it (spec 2.3).

type kind int

const (
	kindAny   kind = iota
	kindObj        // nested object: name{...} or name?{...} (wrapped)
	kindArr        // list of objects: name[]{...} or name[]?{...} (wrapped)
	kindConst      // name=value: the same value in every row
	kindDict       // name@a;b;c: rows hold indexes
	kindAffix      // name^prefix$suffix, with '+' when the middle is an integer difference
	kindDelta      // name+: integer differences
	kindTime       // name+t / name+t3: timestamp differences (spec 2.2)
)

type field struct {
	name      string
	kind      kind
	sub       []*field
	wrapped   bool
	constVal  any
	dict      []string
	dictIndex map[string]int
	prefix    string
	suffix    string
	delta     bool
	timeUnit  int
	// Readable encoder: write whole floats in this column as integers.
	trimIntegral bool

	// Running state while a table is written or read.
	prev    int64
	hasPrev bool
	prevVal any

	// Copy sizes (spec 2.3.2 rule 8.1): the text as written of the constant, each dictionary entry, the
	// prefix plus suffix, and the cell that a '^' repeats.
	constSize int
	dictSizes []int
	affixSize int
	prevSize  int
}

func (f *field) reset() {
	f.prev, f.hasPrev, f.prevVal = 0, false, nil
}

// nextDiff returns the difference from the previous running value (the value itself on the first row).
func (f *field) nextDiff(cur int64) int64 {
	diff := cur
	if f.hasPrev {
		diff = cur - f.prev
	}
	f.prev, f.hasPrev = cur, true
	return diff
}

type encodeOpts struct {
	nest       bool
	timeDeltas bool
	sawNested  bool
}

// ------------------------------------------------------------------ inline values

func writeInline(v any, inWrap, top bool) string {
	var b strings.Builder
	appendInline(&b, v, inWrap, top)
	return b.String()
}

func appendInline(b *strings.Builder, v any, inWrap, top bool) {
	switch x := v.(type) {
	case nil:
		b.WriteByte('~')
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case *big.Int:
		b.WriteString(x.String())
	case float64:
		b.WriteString(compactFloat(x))
	case string:
		b.WriteString(writeString(x, inWrap, top))
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			appendInline(b, e, inWrap, false)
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
			appendInline(b, x.vals[k], inWrap, false)
		}
		b.WriteByte('}')
	}
}

// ------------------------------------------------------------------ equality as the Java codec sees it

// sameValue: same type and same value. 0 and 0.0 differ, as do 0.0 and -0.0; NaN equals nothing.
func sameValue(a, b any) bool {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && x == y && math.Signbit(x) == math.Signbit(y)
	case *big.Int:
		y, ok := b.(*big.Int)
		return ok && x.Cmp(y) == 0
	case []any, *Object:
		return false
	default:
		return a == b
	}
}

// deepSame: sameValue for lists and objects too, with keys in the same order.
func deepSame(a, b any) bool {
	switch x := a.(type) {
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !deepSame(x[i], y[i]) {
				return false
			}
		}
		return true
	case *Object:
		y, ok := b.(*Object)
		if !ok || len(x.keys) != len(y.keys) {
			return false
		}
		for i, k := range x.keys {
			if y.keys[i] != k || !deepSame(x.vals[k], y.vals[k]) {
				return false
			}
		}
		return true
	default:
		return sameValue(a, b)
	}
}

// ------------------------------------------------------------------ schema builder

func cellCount(fields []*field) int {
	n := 0
	for _, f := range fields {
		switch {
		case f.kind == kindConst:
		case f.kind == kindObj && !f.wrapped:
			n += cellCount(f.sub)
		default:
			n++
		}
	}
	return n
}

// columnOrder returns one column order that keeps every row's own key order, as the Java codec does: a
// topological sort of "a comes before b" taken from each row, ties broken by first appearance. ok is
// false when rows disagree.
func columnOrder(maps []*Object) (order []string, ok bool) {
	firstSeen := map[string]int{}
	succ := map[string]map[string]bool{}
	indeg := map[string]int{}
	var seen []string
	for _, m := range maps {
		prev, hasPrev := "", false
		for _, k := range m.keys {
			if _, known := firstSeen[k]; !known {
				firstSeen[k] = len(firstSeen)
				indeg[k] = 0
				seen = append(seen, k)
			}
			if hasPrev {
				next := succ[prev]
				if next == nil {
					next = map[string]bool{}
					succ[prev] = next
				}
				if !next[k] {
					next[k] = true
					indeg[k]++
				}
			}
			prev, hasPrev = k, true
		}
	}
	var ready []string
	for _, k := range seen {
		if indeg[k] == 0 {
			ready = append(ready, k)
		}
	}
	for len(ready) > 0 {
		best := 0
		for i := 1; i < len(ready); i++ {
			if firstSeen[ready[i]] < firstSeen[ready[best]] {
				best = i
			}
		}
		k := ready[best]
		ready = append(ready[:best], ready[best+1:]...)
		order = append(order, k)
		for _, nx := range seen { // in first-seen order, so the result never depends on map order
			if succ[k][nx] {
				if indeg[nx]--; indeg[nx] == 0 {
					ready = append(ready, nx)
				}
			}
		}
	}
	return order, len(order) == len(seen)
}

func buildFields(maps []*Object, o *encodeOpts) []*field {
	keys, ok := columnOrder(maps)
	if !ok || len(keys) == 0 {
		return nil
	}
	fields := make([]*field, 0, len(keys))
	for _, k := range keys {
		f := &field{name: k}
		var present, nonNull []any
		hasAbsent, hasNull := false, false
		for _, m := range maps {
			v, ok := m.vals[k]
			switch {
			case !ok:
				hasAbsent = true
			case v == nil:
				hasNull = true
				present = append(present, v)
			default:
				present = append(present, v)
				nonNull = append(nonNull, v)
			}
		}
		handled := false
		if o.nest && len(nonNull) > 0 {
			handled = buildNested(f, nonNull, hasAbsent || hasNull, o)
		}
		if !handled && !hasAbsent && len(maps) >= 2 {
			optimizeLeaf(f, present, o)
		}
		fields = append(fields, f)
	}
	collapseGuard(fields, keys, maps, true)
	return fields
}

// buildNested makes f a nested object or list-of-objects column when every non-null value allows it.
func buildNested(f *field, nonNull []any, absentOrNull bool, o *encodeOpts) bool {
	if objs, ok := allObjects(nonNull); ok {
		if sub := buildFields(objs, o); sub != nil && cellCount(sub) > 0 {
			f.kind, f.sub, f.wrapped = kindObj, sub, absentOrNull
			o.sawNested = true
			return true
		}
		return false
	}
	var items []*Object
	nullItem := false
	for _, v := range nonNull {
		list, ok := v.([]any)
		if !ok {
			return false
		}
		for _, e := range list {
			switch x := e.(type) {
			case nil:
				nullItem = true
			case *Object:
				items = append(items, x)
			default:
				return false
			}
		}
	}
	if len(items) == 0 {
		return false
	}
	sub := buildFields(items, o)
	if sub == nil || cellCount(sub) == 0 {
		return false
	}
	// Items with one cell or less are wrapped as (..), or an empty object would vanish.
	f.kind, f.sub, f.wrapped = kindArr, sub, nullItem || cellCount(sub) <= 1
	o.sawNested = true
	return true
}

func allObjects(vals []any) ([]*Object, bool) {
	out := make([]*Object, len(vals))
	for i, v := range vals {
		o, ok := v.(*Object)
		if !ok {
			return nil, false
		}
		out[i] = o
	}
	return out, true
}

// ------------------------------------------------------------------ column forms (the Java codec's optimizeLeaf)

func digitCost(x int64) int { return (len(strconv.FormatInt(x, 10)) + 2) / 3 }

func stringCost(s string) int {
	if s == "" {
		return 1
	}
	cost := tokenEstimate(s)
	if needsQuoteRaw(s, false, false) {
		cost += 2
	}
	return cost
}

func canonicalInt(s string) bool {
	if len(s) == 0 || len(s) > 17 || (len(s) > 1 && s[0] == '0') {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isAsciiDigit(s[i]) {
			return false
		}
	}
	return true
}

// integerDiffs returns the running differences of int64 values, or ok false if one overflows.
func integerDiffs(vals []int64) (diffs []int64, ok bool) {
	diffs = make([]int64, len(vals))
	var prev int64
	for i, x := range vals {
		d := x - prev
		if (x >= 0) != (prev >= 0) && (d >= 0) != (x >= 0) { // overflow
			return nil, false
		}
		diffs[i], prev = d, x
	}
	return diffs, true
}

// optimizeLeaf chooses a column form exactly as the Java codec does; vals holds every row's value.
func optimizeLeaf(f *field, vals []any, o *encodeOpts) {
	first := vals[0]
	allSame := true
	for _, v := range vals[1:] {
		if !deepSame(v, first) {
			allSame = false
			break
		}
	}
	if allSame {
		f.kind, f.constVal = kindConst, first
		return
	}
	if o.timeDeltas {
		if unit, _, ok := timeColumn(vals); ok {
			f.kind, f.timeUnit, f.delta = kindTime, unit, true
			return
		}
	}
	n := len(vals)
	if ints, isInts := integerValues(vals); isInts {
		if n < 4 || ints == nil {
			return
		}
		diffs, ok := integerDiffs(ints)
		if !ok {
			return
		}
		plain, dc := 0, 0
		for i := range ints {
			plain += digitCost(ints[i])
			dc += digitCost(diffs[i])
		}
		if float64(dc) <= float64(plain)*0.85 {
			f.kind, f.delta = kindDelta, true
		}
		return
	}
	strs, ok := stringValues(vals)
	if !ok {
		return
	}
	optimizeStrings(f, strs)
}

// integerValues: isInts reports that every value is an integer; ints is nil when one is beyond 64 bits.
func integerValues(vals []any) (ints []int64, isInts bool) {
	ints = make([]int64, len(vals))
	for i, v := range vals {
		switch x := v.(type) {
		case int64:
			if ints != nil {
				ints[i] = x
			}
		case *big.Int:
			ints = nil
		default:
			return nil, false
		}
	}
	return ints, true
}

func stringValues(vals []any) ([]string, bool) {
	out := make([]string, len(vals))
	for i, v := range vals {
		s, ok := v.(string)
		if !ok {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

func optimizeStrings(f *field, strs []string) {
	n := len(strs)
	var distinct []string
	index := map[string]int{}
	for _, s := range strs {
		if _, ok := index[s]; !ok {
			index[s] = len(distinct)
			distinct = append(distinct, s)
		}
	}
	pfx := snapPrefix(strs)
	sfx := snapSuffix(strs, len16(pfx))
	canDict := n >= 4 && len(distinct) <= 99 && len(distinct)*2 <= n
	canAffix := n >= 3 && (len16(pfx) >= 2 || len16(sfx) >= 2)
	if !canDict && !canAffix {
		return
	}
	plain := 0
	for _, s := range strs {
		plain += stringCost(s)
	}
	bestCost := float64(plain) * 0.95
	best := ""
	if canDict {
		dc := n
		for _, k := range distinct {
			dc += stringCost(k) + 1
		}
		if float64(dc) < bestCost {
			bestCost, best = float64(dc), "dict"
		}
	}
	prefixDelta := false
	if canAffix {
		inner := make([]string, n)
		pc := 0
		if pfx != "" {
			pc += tokenEstimate(writeAffix(pfx)) + 1
		}
		if sfx != "" {
			pc += tokenEstimate(writeAffix(sfx)) + 1
		}
		allInts := pfx != "" && sfx == ""
		for i, s := range strs {
			inner[i] = s[len(pfx) : len(s)-len(sfx)]
			pc += stringCost(inner[i])
			allInts = allInts && canonicalInt(inner[i])
		}
		pd := math.Inf(1)
		if allInts {
			cost, prev := tokenEstimate(writeAffix(pfx))+2, int64(0)
			for _, x := range inner {
				cur, _ := strconv.ParseInt(x, 10, 64)
				cost += digitCost(cur - prev)
				prev = cur
			}
			pd = float64(cost)
		}
		if pd < float64(pc) && pd < bestCost {
			best, prefixDelta = "affix", true
		} else if float64(pc) < bestCost {
			best = "affix"
		}
	}
	switch best {
	case "dict":
		f.kind, f.dict, f.dictIndex = kindDict, distinct, index
	case "affix":
		f.kind, f.prefix, f.suffix, f.delta = kindAffix, pfx, sfx, prefixDelta
	}
}

// ------------------------------------------------------------------ collapse guard

const (
	collapseThreshold  = 0.5
	collapseSampleRows = 256
)

// scalarText is a value's text as Java's String.valueOf writes it; ok is false for null, absent, lists
// and objects.
func scalarText(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		return strconv.FormatBool(x), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case *big.Int:
		return x.String(), true
	case float64:
		return javaDouble(x), true
	}
	return "", false
}

// collapseGuard (Java applyCollapseGuard, spec 2.3 rule 2.2): a hoisted prefix or suffix must not leave a
// column printing the same cells as another column in half the rows or more (user_77 -> 77 next to id
// 77); models misread such columns. It tries prefix and suffix, then suffix only, then prefix only, and
// otherwise writes the values plainly. The compact encoder skips difference columns.
func collapseGuard(fields []*field, keys []string, maps []*Object, compact bool) {
	nRows := min(len(maps), collapseSampleRows)
	if nRows < 2 || len(fields) < 2 {
		return
	}
	type cell struct {
		text string
		ok   bool
	}
	raw := make([][]cell, len(keys))
	for i, k := range keys {
		raw[i] = make([]cell, nRows)
		for r := 0; r < nRows; r++ {
			v, _ := maps[r].Get(k)
			raw[i][r].text, raw[i][r].ok = scalarText(v)
		}
	}
	limit := int(math.Ceil(float64(nRows) * collapseThreshold))
	strip := func(c cell, pfx, sfx string) (string, bool) {
		if !c.ok {
			return "", false
		}
		return stripAffix(c.text, pfx, sfx)
	}
	compared := func(g *field) bool {
		if compact && g.kind == kindAffix && g.delta {
			return false
		}
		return g.kind == kindAny || g.kind == kindAffix
	}
	collides := func(k int, pfx, sfx string) bool {
		for j, g := range fields {
			if j == k || !compared(g) {
				continue
			}
			hits := 0
			for r := 0; r < nRows; r++ {
				mine, ok := strip(raw[k][r], pfx, sfx)
				if !ok {
					continue
				}
				theirs, ok := raw[j][r].text, raw[j][r].ok
				if g.kind == kindAffix {
					theirs, ok = strip(raw[j][r], g.prefix, g.suffix)
				}
				if ok && mine == theirs {
					if hits++; hits >= limit {
						return true
					}
				}
			}
		}
		return false
	}
	for k, f := range fields {
		if f.kind != kindAffix || (compact && f.delta) {
			continue
		}
		candidates := [][2]string{{f.prefix, f.suffix}}
		if f.prefix != "" && f.suffix != "" {
			candidates = append(candidates, [2]string{"", f.suffix}, [2]string{f.prefix, ""})
		}
		chosen := false
		for _, c := range candidates {
			if !collides(k, c[0], c[1]) {
				f.prefix, f.suffix, chosen = c[0], c[1], true
				break
			}
		}
		if !chosen {
			f.kind, f.prefix, f.suffix = kindAny, "", ""
		}
	}
}

// ------------------------------------------------------------------ table writer

func writeHeaderSpecs(b *strings.Builder, fields []*field) {
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(writeKey(f.name))
		switch f.kind {
		case kindConst:
			b.WriteByte('=')
			appendInline(b, f.constVal, false, false)
		case kindObj:
			if f.wrapped {
				b.WriteByte('?')
			}
			b.WriteByte('{')
			writeHeaderSpecs(b, f.sub)
			b.WriteByte('}')
		case kindArr:
			b.WriteString("[]")
			if f.wrapped {
				b.WriteByte('?')
			}
			b.WriteByte('{')
			writeHeaderSpecs(b, f.sub)
			b.WriteByte('}')
		case kindDict:
			b.WriteByte('@')
			for j, d := range f.dict {
				if j > 0 {
					b.WriteByte(';')
				}
				b.WriteString(writeRawString(d, false))
			}
		case kindAffix:
			if f.prefix != "" {
				b.WriteString("^" + writeAffix(f.prefix))
			}
			if f.suffix != "" {
				b.WriteString("$" + writeAffix(f.suffix))
			}
			if f.delta {
				b.WriteByte('+')
			}
		case kindDelta:
			b.WriteByte('+')
		case kindTime:
			if f.timeUnit == unitMillis {
				b.WriteString("+t3")
			} else {
				b.WriteString("+t")
			}
		}
	}
}

// writeFields writes one row's cells; started says whether a cell has been written on this line.
func writeFields(b *strings.Builder, fields []*field, m *Object, started *bool, inWrap bool) {
	for _, f := range fields {
		if f.kind == kindConst {
			continue
		}
		v, present := m.Get(f.name)
		if f.kind == kindObj && !f.wrapped {
			sub, _ := v.(*Object)
			writeFields(b, f.sub, sub, started, inWrap)
			continue
		}
		if *started {
			b.WriteByte(',')
		}
		*started = true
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
			writeFields(b, f.sub, v.(*Object), new(bool), true)
			b.WriteByte(')')
		case kindArr:
			if v == nil {
				b.WriteByte('~')
				continue
			}
			b.WriteByte('[')
			for i, item := range v.([]any) {
				if i > 0 {
					b.WriteByte(';')
				}
				obj, _ := item.(*Object)
				switch {
				case !f.wrapped:
					writeFields(b, f.sub, obj, new(bool), inWrap)
				case obj == nil:
					b.WriteByte('~')
				default:
					b.WriteByte('(')
					writeFields(b, f.sub, obj, new(bool), true)
					b.WriteByte(')')
				}
			}
			b.WriteByte(']')
		default:
			if !inWrap && f.kind == kindAny && f.prevVal != nil && sameValue(v, f.prevVal) && dittoIsShorter(v) {
				b.WriteByte('^')
			} else {
				b.WriteString(writeLeaf(f, v, inWrap))
				f.prevVal = v
			}
		}
	}
}

// dittoIsShorter: whether the ditto mark '^' is worth writing for a repeated value. Never for booleans
// (tokenizers merge ",true" into one token while ",^," splits). Integers, and whole floats written as
// integers, from two digits (spec 2.3 rule 2.5); other numbers always.
func dittoIsShorter(v any) bool {
	switch x := v.(type) {
	case string:
		return len16(x) > 1 || needsQuoteValue(x, false, false)
	case int64:
		return x <= -10 || x >= 10
	case *big.Int:
		return true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
		if wholeUnder1e15(x) {
			return x <= -10 || x >= 10
		}
		return true
	}
	return false
}

func writeLeaf(f *field, v any, inWrap bool) string {
	switch f.kind {
	case kindDict:
		return strconv.Itoa(f.dictIndex[v.(string)])
	case kindAffix:
		s := v.(string)
		mid := s[len(f.prefix) : len(s)-len(f.suffix)]
		if f.delta {
			cur, _ := strconv.ParseInt(mid, 10, 64)
			return strconv.FormatInt(f.nextDiff(cur), 10)
		}
		if strings.HasPrefix(mid, "~") || strings.HasPrefix(mid, "^") {
			return quote(mid) // readers take a leading '~' as null and a lone '^' as a ditto
		}
		return writeRawString(mid, inWrap)
	case kindDelta:
		return strconv.FormatInt(f.nextDiff(v.(int64)), 10)
	case kindTime:
		_, t, _ := parseTimestamp(v.(string)) // checked when the column form was chosen
		return strconv.FormatInt(f.nextDiff(t), 10)
	}
	return writeInline(v, inWrap, false)
}

func resetFields(fields []*field) {
	for _, f := range fields {
		f.reset()
		resetFields(f.sub)
	}
}

func encodeTable(lead string, fields []*field, maps []*Object, keys []string) (string, bool) {
	resetFields(fields)
	var b strings.Builder
	b.WriteString(lead)
	writeHeaderSpecs(&b, fields)
	for i, m := range maps {
		b.WriteByte('\n')
		mark := b.Len()
		started := false
		if keys != nil {
			b.WriteString(writeRawString(keys[i], false))
			started = true
		}
		writeFields(&b, fields, m, &started, false)
		if b.Len() == mark {
			return "", false // a blank row would be ambiguous, as in Java
		}
	}
	return b.String(), true
}

func encodeMatrix(rows [][]any) (string, bool) {
	// Every row non-empty and scalar only, or the matrix form would lose data.
	for _, row := range rows {
		if len(row) == 0 {
			return "", false
		}
		for _, x := range row {
			switch x.(type) {
			case []any, *Object:
				return "", false
			}
		}
	}
	var b strings.Builder
	b.WriteString("@[]")
	for _, row := range rows {
		b.WriteByte('\n')
		for i, cell := range row {
			if i > 0 {
				b.WriteByte(',')
			}
			appendInline(&b, cell, false, false)
		}
	}
	return b.String(), true
}

func encodeWith(v any, o *encodeOpts) (string, bool) {
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			return "", false
		}
		if maps, ok := allObjects(x); ok {
			fields := buildFields(maps, o)
			if fields == nil || cellCount(fields) == 0 {
				return "", false
			}
			return encodeTable("@", fields, maps, nil)
		}
		if len(x) >= 2 {
			rows := make([][]any, len(x))
			for i, e := range x {
				row, ok := e.([]any)
				if !ok {
					return "", false
				}
				rows[i] = row
			}
			return encodeMatrix(rows)
		}
		return "", false
	case *Object:
		if x.Len() == 0 {
			return "", false
		}
		if x.Len() >= 2 {
			if maps, ok := allObjects(objectValues(x)); ok {
				if fields := buildFields(maps, o); fields != nil && cellCount(fields) > 0 {
					return encodeTable("@{}", fields, maps, x.keys)
				}
			}
		}
		one := []*Object{x}
		fields := buildFields(one, o)
		if fields == nil || cellCount(fields) == 0 {
			return "", false
		}
		return encodeTable("@=", fields, one, nil)
	}
	return "", false
}

func objectValues(o *Object) []any {
	out := make([]any, len(o.keys))
	for i, k := range o.keys {
		out[i] = o.vals[k]
	}
	return out
}

// encodeCompact picks the shortest of the nested table, the flat table and the inline value, as every
// SDK does (lengths in UTF-16 units).
func encodeCompact(v any, timeDeltas bool) string {
	o := &encodeOpts{nest: true, timeDeltas: timeDeltas}
	best, ok := encodeWith(v, o)
	if ok && o.sawNested {
		if flat, fok := encodeWith(v, &encodeOpts{timeDeltas: timeDeltas}); fok && len16(flat) < len16(best) {
			best = flat
		}
	}
	if !ok || len16(best) < 256 {
		if inline := writeInline(v, false, true); !ok || len16(inline) <= len16(best) {
			best = inline
		}
	}
	return best
}
