package jdogo

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"strings"
	"testing"
)

func TestGoTypesAreAccepted(t *testing.T) {
	type item struct {
		SKU   string  `json:"sku"`
		Qty   int     `json:"qty"`
		Price float32 `json:"price"`
	}
	type order struct {
		ID    int    `json:"id"`
		Items []item `json:"items"`
	}
	text, err := Encode(order{ID: 7, Items: []item{{"A-1", 2, 0.1}, {"A-2", 1, 2.5}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "@=id,items[]{sku,qty,price}\n7,[A-1,2,.1;A-2,1,2.5]"; text != want {
		t.Errorf("struct fields keep their order and float32 its digits:\nwant %q\ngot  %q", want, text)
	}
	var back order
	if err := Unmarshal(text, &back); err != nil || back.Items[1].SKU != "A-2" || back.Items[0].Price != 0.1 {
		t.Errorf("Unmarshal: %+v (%v)", back, err)
	}

	m, _ := Encode(map[string]any{"b": 1, "a": uint64(math.MaxUint64)})
	if m != "{a:18446744073709551615,b:1}" {
		t.Errorf("maps are written with sorted keys: %q", m)
	}
}

func TestNumbers(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{5.0, "5"}, {math.Copysign(0, -1), "0"}, {0.5, ".5"}, {-0.25, "-.25"}, {1e21, "1e+21"},
		{1e-7, "1e-7"}, {1.5e300, "1.5e+300"}, {123456789012345.0, "123456789012345"},
		{1e15, "1000000000000000"}, {0.000001, ".000001"}, {5e-324, "5e-324"},
		{new(big.Int).Lsh(big.NewInt(1), 70), "1180591620717411303424"},
	} {
		if got, _ := EncodeValue(c.in); got != c.want {
			t.Errorf("EncodeValue(%v) = %q, want %q", c.in, got, c.want)
		}
	}
	if got, _ := EncodeReadable([]any{0.5, 5.0, 1e7}); got != "[0.5,5.0,1.0E7]" {
		t.Errorf("readable numbers follow Java's Double.toString: %q", got)
	}
	v, _ := Decode("[1e-400,9223372036854775808,-9223372036854775808,007]")
	if want := []any{0.0, new(big.Int).Lsh(big.NewInt(1), 63), int64(math.MinInt64), int64(7)}; !Equal(want, v) {
		t.Errorf("decoded numbers: %#v", v)
	}
	if _, ok := v.([]any)[2].(int64); !ok {
		t.Errorf("integers that fit stay int64")
	}
}

func TestStringsRoundTrip(t *testing.T) {
	for _, s := range []string{"", " x", "x ", "true", "~", "^", "@x", "007", "1e5", "a,b", "[x]", "{a:1}",
		"line\nbreak", "\b\f\x01", "é東😀", "a\\b", `"q"`, "x=y", "$ref"} {
		rows := []any{NewObject("v", s), NewObject("v", s), NewObject("v", "other")}
		for _, enc := range []func(any) (string, error){
			func(v any) (string, error) { return Encode(v) },
			func(v any) (string, error) { return EncodeReadable(v) },
			EncodeValue,
		} {
			text, _ := enc(rows)
			back, err := Decode(text)
			if err != nil || !Equal(rows, back) {
				t.Errorf("%q: %q read back as %v (%v)", s, text, back, err)
			}
		}
	}
}

func TestSurrogateEscapes(t *testing.T) {
	v, err := Decode(`"😀 \ud83d x"`)
	if err != nil || v != "😀 � x" {
		t.Errorf("a pair joins, a lone surrogate becomes U+FFFD: %q (%v)", v, err)
	}
}

func TestDittoAndDifferences(t *testing.T) {
	cities := []string{"Berlin", "Paris", "Rome"}
	var rows []any
	for i := 0; i < 7; i++ {
		n := 42
		if i >= 5 {
			n = 7
		}
		rows = append(rows, NewObject("id", 1000+i, "city", cities[i%3]+strings.Repeat("x", i), "n", n))
	}
	text, _ := Encode(rows)
	want := "@id+,city,n\n1000,Berlin,42\n1,Parisx,^\n1,Romexx,^\n1,Berlinxxx,^\n1,Parisxxxx,^\n1,Romexxxxx,7\n1,Berlinxxxxxx,7"
	if text != want {
		t.Errorf("same bytes as the Python SDK:\nwant %q\ngot  %q", want, text)
	}
	back, _ := Decode(text)
	if !Equal(rows, back) {
		t.Errorf("round trip failed:\n%s", text)
	}
}

func TestErrors(t *testing.T) {
	_, err := Decode("@a,b\n1")
	var syntax *SyntaxError
	if !errors.As(err, &syntax) || !strings.Contains(err.Error(), "Invalid JDogo document at offset") {
		t.Errorf("want a *SyntaxError, got %v", err)
	}
	_, err = Decode(strings.Repeat("[", 65) + strings.Repeat("]", 65))
	var limit *LimitError
	if !errors.As(err, &limit) {
		t.Errorf("want a *LimitError for depth, got %v", err)
	}
	if _, err = Decode("[1,2,3]", WithMaxCollection(2)); !errors.As(err, &limit) {
		t.Errorf("want a *LimitError for size, got %v", err)
	}
	deep := any("x")
	for i := 0; i < 65; i++ {
		deep = []any{deep}
	}
	if _, err = Encode(deep); !errors.As(err, &limit) {
		t.Errorf("the encoder refuses what readers would refuse, got %v", err)
	}
	if _, err = Encode(make(chan int)); err == nil {
		t.Errorf("unsupported types are an error")
	}
}

func TestValueHelpers(t *testing.T) {
	big := new(big.Int).Lsh(big.NewInt(1), 63)
	for _, c := range []struct {
		a, b any
		want bool
	}{
		{5, 5.0, true}, {5, 5.5, false}, {big, 9223372036854775808.0, true}, {big, int64(math.MaxInt64), false},
		{math.NaN(), math.NaN(), false}, {math.Inf(1), big, false}, {"1", 1, false}, {nil, nil, true},
		{[]any{1, "x"}, []any{1.0, "x"}, true}, {int64(100000000000001000), 100000000000001000.0, true},
		{math.Inf(1), integerValue("1" + strings.Repeat("0", 400)), false}, {math.Inf(-1), int64(-5), false}, {NewObject("a", 1, "b", 2), NewObject("b", 2, "a", 1), false},
	} {
		if got := Equal(c.a, c.b); got != c.want {
			t.Errorf("Equal(%v, %v) = %v", c.a, c.b, got)
		}
	}
	if _, err := Decode("[[1]]", WithMaxDepth(1)); err == nil {
		t.Errorf("WithMaxDepth(1) refuses a nested list")
	}
	var syntax *SyntaxError
	if _, err := Decode("[1,"); !errors.As(err, &syntax) || syntax.Offset != 3 {
		t.Errorf("offset of the error: %v", err)
	}
	for _, bad := range []string{"[1,", "01", "1 2", "{\"a\":}"} {
		if _, err := FromJSON([]byte(bad)); err == nil {
			t.Errorf("FromJSON(%q) should fail", bad)
		}
	}
	if s, _ := EncodeValue([]any{int8(-1), uint16(2), uint(3), int32(4), json.Number("5.5"), big}); s != "[-1,2,3,4,5.5,9223372036854775808]" {
		t.Errorf("Go number types: %q", s)
	}
}

func TestTyped(t *testing.T) {
	if s, _ := EncodeTyped(nil); s != "!JDOGO/2 @mode TYPED\nnull" {
		t.Errorf("typed null: %q", s)
	}
	s, _ := EncodeTyped(NewObject("a", 1))
	if s != "!JDOGO/2 @doc\n{a:1}" {
		t.Errorf("typed: %q", s)
	}
	old := "!JDOGO/2 @mode TYPED\n@fields id:int32,name:string\n1|Ana\n2|B\\|o"
	v, err := Read(old)
	want := []any{NewObject("id", 1, "name", "Ana"), NewObject("id", 2, "name", "B|o")}
	if err != nil || !Equal(want, v) {
		t.Errorf("old typed layout: %v (%v)", v, err)
	}
}

func TestObject(t *testing.T) {
	o := NewObject("b", 1, "a", 2)
	o.Set("b", 3)
	o.Set("c", nil)
	if strings.Join(o.Keys(), ",") != "b,a,c" || !o.Has("c") || o.Len() != 3 {
		t.Errorf("keys keep insertion order: %v", o.Keys())
	}
	data, _ := o.MarshalJSON()
	if string(data) != `{"b":3,"a":2,"c":null}` {
		t.Errorf("MarshalJSON: %s", data)
	}
	var zero Object
	zero.Set("x", true)
	if zero.Len() != 1 {
		t.Errorf("the zero Object is usable")
	}
}

// Column choices that match the Java codec byte for byte (expected strings are Java's own output): a letter
// before a prefix digit is one UTF-16 unit (never half of 𝐀), the digit is any Unicode Nd ('٣', not '²'), a
// no-break space is not whitespace, and a non-empty value costs at least one token.
func TestColumnChoicesMatchJava(t *testing.T) {
	cases := []struct {
		col  []string
		want string
	}{
		{[]string{"𝐀1", "𝐀2", "𝐀3"}, "@c\n𝐀1\n𝐀2\n𝐀3"},
		{[]string{"ab٣", "ab٤", "ab٥"}, "@c^ab\n٣\n٤\n٥"},
		{[]string{"xé²1", "xé²2", "xé²3"}, "@c\nxé²1\nxé²2\nxé²3"},
		{[]string{"é-", "é-", "é-\u00a0"}, "@c^é-\n\"\"\n\"\"\n\u00a0"},
		{[]string{" é_", " é_", " ", " "}, "@c@\" é_\";\" \"\n0\n0\n1\n1"},
	}
	for _, c := range cases {
		rows := make([]any, len(c.col))
		for i, s := range c.col {
			rows[i] = map[string]any{"c": s}
		}
		got, err := Encode(rows)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%q: got %q, want %q", c.col, got, c.want)
		}
		back, err := Decode(got)
		if err != nil {
			t.Fatal(err)
		}
		bj, _ := json.Marshal(back)
		rj, _ := json.Marshal(rows)
		if string(bj) != string(rj) {
			t.Errorf("%q: decoded %s", c.col, bj)
		}
	}
}
