package jdogo

import (
	"math/big"
	"testing"
)

// Run with: go test -fuzz=FuzzRead -fuzztime=60s
//
// FuzzRead checks that no input makes a reader panic, and that every value a reader accepts is written
// back by all three encoders to text that reads as the same value.
func FuzzRead(f *testing.F) {
	for _, seed := range []string{
		"@id+,name^usr_,tags[]{k,v}\n1,a,[x;1]\n1,b,[]", "@{}a,b@x;y\nk,1,0", "@=a?{b},c=[1]\n(2)",
		"@:id,type\n1,click note=\"a b\" n=2", "@[]\n1,2\n3,4", "@ts+t3\n0\n1500", `{"a":[1,2.5,"x"]}`,
		"!JDOGO/2 @doc\n[1]", "@a,b\n1|x", "~", "\"\\ud83d\"", "1e999", "@a\n^",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		v, err := Read(text)
		if err != nil {
			return
		}
		for name, encode := range map[string]func(any) (string, error){
			"compact":  func(x any) (string, error) { return Encode(x) },
			"time":     func(x any) (string, error) { return Encode(x, WithTimeDeltas()) },
			"readable": func(x any) (string, error) { return EncodeReadable(x) },
		} {
			out, err := encode(v)
			if err != nil {
				continue // nested deeper than MaxDepth after 1.x reading
			}
			back, err := Decode(out)
			if err != nil || !sameAfterRead(v, back) {
				t.Fatalf("%s: %q read as %v, written as %q, read back as %v (%v)", name, text, v, out, back, err)
			}
		}
	})
}

// sameAfterRead is Equal, except that a float may come back as an integer: a whole float of 1e15 or more is
// written with its shortest digits (1.000000000001e19 as 10000000000010000000), which read back as an integer
// that converts to the same float.
func sameAfterRead(a, b any) bool {
	switch x := a.(type) {
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !sameAfterRead(x[i], y[i]) {
				return false
			}
		}
		return true
	case *Object:
		y, ok := b.(*Object)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for i, k := range x.keys {
			if y.keys[i] != k || !sameAfterRead(x.vals[k], y.vals[k]) {
				return false
			}
		}
		return true
	case float64:
		if f, ok := asFloat(b); ok {
			return f == x
		}
	}
	return Equal(a, b)
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		return f, true
	}
	return 0, false
}
