package jdogo

import (
	"errors"
	"strings"
	"testing"
)

// Spec 2.3.2 section 8: the expansion limit (expansion_vectors.json), and the error sentinels.
func TestExpansionVectors(t *testing.T) {
	cs := cases(fixture(t, "expansion_vectors.json"), "cases")
	if len(cs) < 30 {
		t.Fatalf("expected 30+ cases, got %d", len(cs))
	}
	for _, c := range cs {
		name, text := str(c, "name"), str(c, "text")
		if rep, ok := get(c, "repeat").(*Object); ok {
			line, _ := rep.Get("line")
			count, _ := rep.Get("count")
			text += strings.Repeat("\n"+line.(string), int(count.(int64)))
		}
		limit := int64(MaxExpansion)
		if o, ok := get(c, "options").(*Object); ok {
			n, _ := o.Get("maxExpansion")
			limit = n.(int64)
		}
		got, err := Decode(text, WithMaxExpansion(limit))
		if exp := get(c, "expected"); exp != nil || hasKey(c, "expected") {
			if err != nil || !Equal(exp, got) {
				t.Errorf("%s: want %v, got %v (%v)", name, exp, got, err)
			}
			continue
		}
		var le *LimitError
		if !errors.As(err, &le) || !strings.Contains(err.Error(), "expansion") {
			t.Errorf("%s: want an expansion LimitError, got %v", name, err)
		}
	}
}

func hasKey(v any, key string) bool { _, ok := v.(*Object).Get(key); return ok }

func TestLimitsAndSentinels(t *testing.T) {
	big := "@a" + strings.Repeat("\n1", 150_000)
	if _, err := Decode(big); !errors.Is(err, ErrLimit) || !errors.Is(err, ErrJDogo) {
		t.Fatalf("150,000 rows: want ErrLimit, got %v", err)
	}
	if v, err := Decode(big, WithMaxCollection(200_000)); err != nil || len(v.([]any)) != 150_000 {
		t.Fatalf("raised limit: %v", err)
	}
	if _, err := Decode("{a:"); !errors.Is(err, ErrSyntax) || !errors.Is(err, ErrJDogo) || errors.Is(err, ErrLimit) {
		t.Fatalf("syntax error: %v", err)
	}
	if _, err := Encode(1, WithMode(Mode(99))); !errors.Is(err, ErrInvalidArgument) || !errors.Is(err, ErrJDogo) {
		t.Fatalf("invalid argument: %v", err)
	}
	// A limit is not retried as 1.x text.
	if _, err := Decode("@a,b\n"+strings.Repeat("1|x\n", 5), WithMaxCollection(2)); !errors.Is(err, ErrLimit) && !errors.Is(err, ErrSyntax) {
		t.Fatalf("1.x text over the limit: %v", err)
	}
}
