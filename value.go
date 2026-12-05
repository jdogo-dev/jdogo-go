package jdogo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Object is a JSON object that keeps its keys in insertion order. JDogo is lossless, so a decoded
// object comes back with its keys in the order they were written; Go maps cannot keep that order.
//
// The zero value is an empty object ready to use.
type Object struct {
	keys []string
	vals map[string]any
}

// NewObject returns an object holding the given key and value pairs, in order:
//
//	jdogo.NewObject("id", 1, "name", "Ana")
//
// It panics if a key is not a string or the arguments are not in pairs.
func NewObject(pairs ...any) *Object {
	if len(pairs)%2 != 0 {
		panic("jdogo.NewObject: arguments must be key and value pairs")
	}
	o := &Object{}
	for i := 0; i < len(pairs); i += 2 {
		k, ok := pairs[i].(string)
		if !ok {
			panic(fmt.Sprintf("jdogo.NewObject: key %v is not a string", pairs[i]))
		}
		o.Set(k, pairs[i+1])
	}
	return o
}

// Set stores v under key k. A new key goes last; an existing key keeps its position.
func (o *Object) Set(k string, v any) {
	if o.vals == nil {
		o.vals = make(map[string]any)
	}
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

// Get returns the value stored under k and whether the key is present.
func (o *Object) Get(k string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.vals[k]
	return v, ok
}

// Has reports whether k is present (its value may be nil).
func (o *Object) Has(k string) bool {
	_, ok := o.Get(k)
	return ok
}

// Len returns the number of keys.
func (o *Object) Len() int {
	if o == nil {
		return 0
	}
	return len(o.keys)
}

// Keys returns the keys in order. The slice is a copy.
func (o *Object) Keys() []string {
	if o == nil {
		return nil
	}
	return append([]string(nil), o.keys...)
}

// MarshalJSON writes the object as JSON with its keys in order.
func (o *Object) MarshalJSON() ([]byte, error) {
	return ToJSON(o)
}

// ------------------------------------------------------------------ the value model

// The values this package reads and writes:
//
//	nil                         null
//	bool                        true, false
//	string                      text
//	int64                       an integer that fits in 64 bits
//	*big.Int                    any larger integer, kept exactly
//	float64                     any other number
//	[]any                       a list
//	*Object                     an object, keys in order
//
// The encoders also accept the other Go integer and float types, json.Number, map[string]any (keys
// sorted, as encoding/json sorts them) and anything else encoding/json can marshal, such as structs
// (fields in declaration order).

// normalize converts an encoder input to the value model.
func normalize(v any, depth, limit int) (any, error) {
	switch v.(type) {
	case []any, *Object, map[string]any:
		if depth >= limit { // the encoders never write text that a reader would reject
			return nil, &LimitError{fmt.Sprintf("Maximum recursion depth exceeded: %d > %d", depth+1, limit)}
		}
	}
	switch x := v.(type) {
	case string:
		return validText(x), nil
	case nil, bool, int64, float64:
		return x, nil
	case int:
		return int64(x), nil
	case int8:
		return int64(x), nil
	case int16:
		return int64(x), nil
	case int32:
		return int64(x), nil
	case uint8:
		return int64(x), nil
	case uint16:
		return int64(x), nil
	case uint32:
		return int64(x), nil
	case uint:
		return uintValue(uint64(x)), nil
	case uint64:
		return uintValue(x), nil
	case float32:
		// The float32's own shortest digits, as encoding/json writes it (float64(0.1f) is 0.10000000149...).
		f, _ := strconv.ParseFloat(strconv.FormatFloat(float64(x), 'g', -1, 32), 64)
		return f, nil
	case *big.Int:
		if x == nil {
			return nil, nil
		}
		return bigValue(x), nil
	case big.Int:
		return bigValue(&x), nil
	case json.Number:
		return numberValue(string(x))
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			n, err := normalize(e, depth+1, limit)
			if err != nil {
				return nil, err
			}
			out[i] = n
		}
		return out, nil
	case *Object:
		if x == nil {
			return nil, nil
		}
		out := &Object{keys: make([]string, 0, len(x.keys)), vals: make(map[string]any, len(x.keys))}
		for _, k := range x.keys {
			n, err := normalize(x.vals[k], depth+1, limit)
			if err != nil {
				return nil, err
			}
			out.Set(validText(k), n)
		}
		return out, nil
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := &Object{keys: make([]string, 0, len(x)), vals: make(map[string]any, len(x))}
		for _, k := range keys {
			n, err := normalize(x[k], depth+1, limit)
			if err != nil {
				return nil, err
			}
			out.Set(validText(k), n)
		}
		return out, nil
	default:
		data, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("jdogo: cannot encode %T: %w", v, err)
		}
		parsed, err := FromJSON(data)
		if err != nil {
			return nil, err
		}
		return normalize(parsed, depth, limit)
	}
}

// maxJSONDepth bounds FromJSON; the encoders then apply MaxDepth.
const maxJSONDepth = 1000

// validText replaces invalid UTF-8 with U+FFFD, as encoding/json does: JDogo text is UTF-8 (spec 2.1
// section 4), so a string that is not could not be written and read back unchanged.
func validText(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}

func uintValue(x uint64) any {
	if x <= math.MaxInt64 {
		return int64(x)
	}
	return new(big.Int).SetUint64(x)
}

// bigValue returns an int64 when the integer fits, so every integer has one representation.
func bigValue(x *big.Int) any {
	if x.IsInt64() {
		return x.Int64()
	}
	return new(big.Int).Set(x)
}

// numberValue reads a JSON number: an integer of any size, or a float64.
func numberValue(tok string) (any, error) {
	if isIntegerToken(tok) {
		return integerValue(tok), nil
	}
	f, err := strconv.ParseFloat(tok, 64)
	if err != nil || math.IsInf(f, 0) {
		return nil, fmt.Errorf("jdogo: number out of range: %.40s", tok)
	}
	return f, nil
}

// integerValue reads '-?[0-9]+' (already checked) as int64, or as *big.Int when it does not fit.
func integerValue(tok string) any {
	if n, err := strconv.ParseInt(tok, 10, 64); err == nil {
		return n
	}
	b, _ := new(big.Int).SetString(tok, 10)
	return bigValue(b)
}

func isIntegerToken(s string) bool {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	if i == len(s) {
		return false
	}
	for ; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ------------------------------------------------------------------ JSON bridge

// FromJSON reads JSON text into the value model, keeping object keys in order. Integers of any size
// are kept exactly. Use it to turn the output of json.Marshal (for example a struct) into a value
// whose keys keep their declared order.
func FromJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := readJSON(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err == nil {
		return nil, fmt.Errorf("jdogo: unexpected data after the JSON value")
	}
	return v, nil
}

func readJSON(dec *json.Decoder, depth int) (any, error) {
	if depth > maxJSONDepth {
		return nil, fmt.Errorf("jdogo: JSON nested deeper than %d levels", maxJSONDepth)
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '[':
			list := []any{}
			for dec.More() {
				v, err := readJSON(dec, depth+1)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token()
			return list, err
		case '{':
			obj := &Object{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := readJSON(dec, depth+1)
				if err != nil {
					return nil, err
				}
				obj.Set(kt.(string), v)
			}
			_, err := dec.Token()
			return obj, err
		}
		return nil, fmt.Errorf("jdogo: unexpected %v in JSON", t)
	case json.Number:
		return numberValue(string(t))
	default: // nil, bool, string
		return t, nil
	}
}

// ToJSON writes a value as compact JSON, object keys in order. NaN and infinities are written as
// null, as JSON.stringify writes them.
func ToJSON(v any) ([]byte, error) {
	n, err := normalize(v, 0, maxJSONDepth)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	writeJSON(&buf, n)
	return buf.Bytes(), nil
}

func writeJSON(buf *bytes.Buffer, v any) {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		buf.WriteString(strconv.FormatBool(x))
	case string:
		b, _ := json.Marshal(x)
		buf.Write(b)
	case int64:
		buf.WriteString(strconv.FormatInt(x, 10))
	case *big.Int:
		buf.WriteString(x.String())
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			buf.WriteString("null")
		} else {
			buf.WriteString(esNumber(x))
		}
	case []any:
		buf.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJSON(buf, e)
		}
		buf.WriteByte(']')
	case *Object:
		buf.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			b, _ := json.Marshal(k)
			buf.Write(b)
			buf.WriteByte(':')
			writeJSON(buf, x.vals[k])
		}
		buf.WriteByte('}')
	}
}

// ------------------------------------------------------------------ equality

// Equal reports whether a and b are the same JSON value: numbers are compared by value (5 and 5.0
// are equal, as spec 2.1 rule 5.2 says; an integer and a float are equal when the integer rounds to that
// float), objects by their keys in order and their values.
func Equal(a, b any) bool {
	na, err1 := normalize(a, 0, maxJSONDepth)
	nb, err2 := normalize(b, 0, maxJSONDepth)
	return err1 == nil && err2 == nil && equalValues(na, nb)
}

func equalValues(a, b any) bool {
	switch x := a.(type) {
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equalValues(x[i], y[i]) {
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
			if y.keys[i] != k || !equalValues(x.vals[k], y.vals[k]) {
				return false
			}
		}
		return true
	case int64, *big.Int, float64:
		return isNumber(b) && compareNumbers(a, b) == 0
	default:
		return a == b
	}
}

func isNumber(v any) bool {
	switch v.(type) {
	case int64, *big.Int, float64:
		return true
	}
	return false
}

// compareNumbers orders two numbers exactly; 2 when one is NaN.
func compareNumbers(a, b any) int {
	if fa, ok := a.(float64); ok && math.IsNaN(fa) {
		return 2
	}
	if fb, ok := b.(float64); ok && math.IsNaN(fb) {
		return 2
	}
	// An integer and a float compare as floats: the float 1.00000000000001e17 is written as the digits
	// 100000000000001000 (spec 2.3 rule 1.3), which read back as an integer that rounds to that same float.
	_, fa := a.(float64)
	_, fb := b.(float64)
	if fa != fb {
		for i, v := range []any{a, b} {
			if f, ok := v.(float64); ok && math.IsInf(f, 0) { // beyond every integer, even one too large for a float
				if (f > 0) == (i == 0) {
					return 1
				}
				return -1
			}
		}
		x, _ := bigFloat(a).Float64()
		y, _ := bigFloat(b).Float64()
		return big.NewFloat(x).Cmp(big.NewFloat(y))
	}
	return bigFloat(a).Cmp(bigFloat(b))
}

func bigFloat(v any) *big.Float {
	switch x := v.(type) {
	case int64:
		return new(big.Float).SetInt64(x)
	case *big.Int:
		return new(big.Float).SetInt(x)
	default:
		return big.NewFloat(v.(float64))
	}
}
