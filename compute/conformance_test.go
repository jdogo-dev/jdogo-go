package compute

import (
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	jdogo "github.com/jdogo-dev/jdogo-go/v3"
)

// Every case in jdogo-spec/fixtures/compute_vectors.json, compared as the Python and Java conformance
// tests compare them. The fixtures come from the 'spec' git submodule, or from the directory
// JDOGO_SPEC_DIR names.

func fixture(t *testing.T, name string) any {
	t.Helper()
	dir := os.Getenv("JDOGO_SPEC_DIR")
	if dir == "" {
		dir = filepath.Join("..", "spec")
	}
	data, err := os.ReadFile(filepath.Join(dir, "fixtures", name))
	if err != nil {
		t.Fatalf("read fixture (run 'git submodule update --init' or set JDOGO_SPEC_DIR): %v", err)
	}
	v, err := jdogo.FromJSON(data)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return v
}

func field(o *jdogo.Object, k string) any {
	v, _ := o.Get(k)
	return v
}

func str(o *jdogo.Object, k string) string {
	s, _ := field(o, k).(string)
	return s
}

// exactRat reads a result as an exact decimal: an integer, a float as the digits it prints as, or digits.
func exactRat(v any) (*big.Rat, bool) {
	switch x := v.(type) {
	case int64:
		return new(big.Rat).SetInt64(x), true
	case *big.Int:
		return new(big.Rat).SetInt(x), true
	case float64:
		return new(big.Rat).SetString(strconv.FormatFloat(x, 'g', -1, 64))
	case string:
		return new(big.Rat).SetString(x)
	}
	return nil, false
}

func TestComputeVectors(t *testing.T) {
	cases := fixture(t, "compute_vectors.json").([]any)
	if len(cases) < 210 {
		t.Fatalf("expected at least 210 compute vectors, got %d", len(cases))
	}
	passed := 0
	for _, c := range cases {
		v := c.(*jdogo.Object)
		name, typ := str(v, "name"), str(v, "type")
		ok := t.Run(name, func(t *testing.T) {
			switch typ {
			case "eval":
				checkEval(t, v)
			case "check":
				status := Verify(str(v, "expression"), field(v, "data"), field(v, "value"))
				want := str(field(v, "expected").(*jdogo.Object), "check_status")
				if !strings.HasPrefix(status, want) {
					t.Errorf("check gave %q, want %q", status, want)
				}
			case "schema_card":
				if got, want := SchemaCard(field(v, "data")), str(v, "expected_card"); got != want {
					t.Errorf("schema card must be byte-identical\n got: %q\nwant: %q", got, want)
				}
			case "compute_question":
				if got, want := Question(str(v, "question")), str(v, "expected_question"); got != want {
					t.Errorf("question cleanup: got %q, want %q", got, want)
				}
			case "parse_answer":
				got, ok := ParseAnswer(str(v, "text"))
				want, wantOK := field(v, "expected_expression").(string)
				if ok != wantOK || got != want {
					t.Errorf("answer parsing of %q: got %q (%v), want %q (%v)", str(v, "text"), got, ok, want, wantOK)
				}
			default:
				t.Fatalf("unknown case type %q", typ)
			}
		})
		if ok {
			passed++
		}
	}
	t.Logf("%d of %d compute vectors passed", passed, len(cases))
}

func checkEval(t *testing.T, v *jdogo.Object) {
	expr := str(v, "expression")
	exp := field(v, "expected").(*jdogo.Object)
	var opts []Option
	if field(v, "with_refs") == true {
		opts = append(opts, WithRowRefs())
	}
	res := Run(expr, field(v, "data"), opts...)
	wantOK := field(exp, "ok") == true
	if res.OK != wantOK {
		t.Fatalf("ok mismatch on %s: got %v (error %q)", expr, res.OK, res.Error)
	}
	if !wantOK {
		if res.Error == "" {
			t.Fatalf("expected an error on %s", expr)
		}
		if want, _ := field(exp, "error_contains").(string); want != "" &&
			!strings.Contains(strings.ToLower(res.Error), strings.ToLower(want)) {
			t.Errorf("error on %s: got %q, want it to contain %q", expr, res.Error, want)
		}
		return
	}
	if digits, ok := field(exp, "exact_value").(string); ok {
		got, ok := exactRat(res.Value)
		want, _ := new(big.Rat).SetString(digits)
		if !ok || got.Cmp(want) != 0 {
			t.Errorf("exact value on %s: got %#v, want %s", expr, res.Value, digits)
		}
	} else {
		want := field(exp, "value")
		switch {
		case want == nil:
			if res.Value != nil {
				t.Errorf("value on %s: got %#v, want nil", expr, res.Value)
			}
		case isNum(want):
			if !isNum(res.Value) || math.Abs(toFloat(res.Value)-toFloat(want)) >= 5e-6 {
				t.Errorf("value on %s: got %#v, want %v", expr, res.Value, want)
			}
		default:
			if !jdogo.Equal(res.Value, want) {
				t.Errorf("value on %s: got %#v, want %#v", expr, res.Value, want)
			}
		}
	}
	if want, ok := exp.Get("matched_rows"); ok && !jdogo.Equal(res.MatchedRows, want) {
		t.Errorf("matched_rows: got %d, want %v", res.MatchedRows, want)
	}
	if want, ok := exp.Get("row_refs"); ok && !jdogo.Equal(res.RowRefs, want) {
		t.Errorf("row_refs: got %v, want %v", res.RowRefs, want)
	}
	if want, ok := exp.Get("row_refs_capped"); ok && res.RowRefsCapped != want {
		t.Errorf("row_refs_capped: got %v, want %v", res.RowRefsCapped, want)
	}
}

// The instruction text is byte-identical in every SDK: each checks its own constants against the spec.
func TestInstructionsMatchSpec(t *testing.T) {
	texts := map[string]string{}
	for _, c := range field(fixture(t, "instruction_vectors.json").(*jdogo.Object), "cases").([]any) {
		o := c.(*jdogo.Object)
		texts[str(o, "constant")] = str(o, "text")
	}
	if RoutingInstruction != texts["COMPUTE_ROUTING_INSTRUCTION"] {
		t.Errorf("RoutingInstruction differs from the spec:\n got: %q\nwant: %q", RoutingInstruction, texts["COMPUTE_ROUTING_INSTRUCTION"])
	}
	if Instruction != texts["COMPUTE_INSTRUCTION"] {
		t.Errorf("Instruction differs from the spec:\n got: %q\nwant: %q", Instruction, texts["COMPUTE_INSTRUCTION"])
	}
}
