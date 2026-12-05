package jdogo

import (
	"errors"
	"os"
	"testing"
)

// The shared 3.0 API vectors (spec fixtures/api_vectors.json): the same encode and decode results in
// every JDogo SDK.

type apiCase struct {
	name, text, mode, errKind string
	value, expected           any
	timeDeltas                bool
	nest                      int
}

func apiVectors(t *testing.T) map[string][]apiCase {
	t.Helper()
	data, err := os.ReadFile("spec/fixtures/api_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	root, err := FromJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]apiCase{}
	for _, section := range []string{"encode", "encodeErrors", "decode", "decodeErrors"} {
		list, _ := root.(*Object).Get(section)
		items, _ := list.([]any)
		if len(items) == 0 {
			t.Fatalf("section %s is empty", section)
		}
		for _, it := range items {
			o := it.(*Object)
			str := func(k string) string { v, _ := o.Get(k); s, _ := v.(string); return s }
			c := apiCase{name: str("name"), text: str("text"), mode: str("mode"), errKind: str("error")}
			c.value, _ = o.Get("value")
			c.expected, _ = o.Get("expected")
			if v, ok := o.Get("timeDeltas"); ok {
				c.timeDeltas, _ = v.(bool)
			}
			if v, ok := o.Get("nest"); ok {
				c.nest = int(v.(int64))
			}
			out[section] = append(out[section], c)
		}
	}
	return out
}

func apiOptions(c apiCase) []EncodeOption {
	modes := map[string]Mode{"compact": ModeCompact, "readable": ModeReadable, "typed": ModeTyped}
	m, ok := modes[c.mode]
	if !ok {
		m = Mode(99) // an unknown mode, such as "v1"
	}
	opts := []EncodeOption{WithMode(m)}
	if c.timeDeltas {
		opts = append(opts, WithTimeDeltas())
	}
	return opts
}

func apiErrorIs(err error, kind string) bool {
	var syn *SyntaxError
	var lim *LimitError
	switch kind {
	case "decode":
		return errors.As(err, &syn)
	case "limit":
		return errors.As(err, &lim)
	case "argument":
		return errors.Is(err, ErrInvalidArgument)
	}
	return false
}

func TestAPIVectors(t *testing.T) {
	v := apiVectors(t)
	for _, c := range v["encode"] {
		got, err := Encode(c.value, apiOptions(c)...)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got != c.expected {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.expected)
		}
		back, err := Decode(got)
		if err != nil || !Equal(back, c.value) {
			t.Errorf("%s: decode gives %v (%v)", c.name, back, err)
		}
	}
	for _, c := range v["encodeErrors"] {
		value := c.value
		if c.nest > 0 {
			var x any = int64(1)
			for i := 0; i < c.nest; i++ {
				x = []any{x}
			}
			value = x
		}
		if _, err := Encode(value, apiOptions(c)...); !apiErrorIs(err, c.errKind) {
			t.Errorf("%s: want a %s error, got %v", c.name, c.errKind, err)
		}
	}
	for _, c := range v["decode"] {
		got, err := Decode(c.text)
		if err != nil || !Equal(got, c.expected) {
			t.Errorf("%s: got %v (%v), want %v", c.name, got, err, c.expected)
		}
	}
	for _, c := range v["decodeErrors"] {
		if _, err := Decode(c.text); !apiErrorIs(err, c.errKind) {
			t.Errorf("%s: want a %s error, got %v", c.name, c.errKind, err)
		}
	}
}

func TestDocumentOnly(t *testing.T) {
	typed, _ := Encode(NewObject("a", int64(1)), WithMode(ModeTyped))
	for _, text := range []string{typed, "@id,name\n1|Ana", "@"} {
		if _, err := Decode(text); err != nil {
			t.Errorf("Decode(%q): %v", text, err)
		}
		var syn *SyntaxError
		if _, err := Decode(text, DocumentOnly()); !errors.As(err, &syn) {
			t.Errorf("Decode(%q, DocumentOnly()): want a *SyntaxError, got %v", text, err)
		}
	}
	if v, err := Decode("@id\n1", DocumentOnly()); err != nil || !Equal(v, []any{NewObject("id", int64(1))}) {
		t.Errorf("a document reads with DocumentOnly: %v %v", v, err)
	}
}
