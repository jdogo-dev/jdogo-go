package jdogo

import (
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every shared vector in jdogo-spec/fixtures that applies to the codec. A case one SDK fails is a bug
// in that SDK or in the spec, never something to skip. The fixtures come from the 'spec' git submodule,
// or from the directory JDOGO_SPEC_DIR names.

func fixture(t *testing.T, name string) any {
	t.Helper()
	dir := os.Getenv("JDOGO_SPEC_DIR")
	if dir == "" {
		dir = "spec"
	}
	data, err := os.ReadFile(filepath.Join(dir, "fixtures", name))
	if err != nil {
		t.Fatalf("read fixture (run 'git submodule update --init' or set JDOGO_SPEC_DIR): %v", err)
	}
	v, err := FromJSON(data)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return v
}

func get(v any, key string) any {
	x, _ := v.(*Object).Get(key)
	return x
}

func str(v any, key string) string {
	s, _ := get(v, key).(string)
	return s
}

func cases(v any, key string) []any {
	if key != "" {
		v = get(v, key)
	}
	return v.([]any)
}

func mustDecode(t *testing.T, id, text string) any {
	t.Helper()
	v, err := Decode(text)
	if err != nil {
		t.Fatalf("%s: decode: %v", id, err)
	}
	return v
}

func checkEqual(t *testing.T, id string, want, got any) {
	t.Helper()
	if !Equal(want, got) {
		w, _ := ToJSON(want)
		g, _ := ToJSON(got)
		t.Errorf("%s:\nwant %.300s\ngot  %.300s", id, w, g)
	}
}

func TestEncodeVectors(t *testing.T) {
	vectors := cases(fixture(t, "conformance_encode_vectors.json"), "")
	if len(vectors) < 200 {
		t.Fatalf("expected 200+ vectors, got %d", len(vectors))
	}
	for _, vec := range vectors {
		id, data := str(vec, "id"), get(vec, "data")
		compact, err := Encode(data)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if want := str(vec, "compact"); compact != want {
			t.Errorf("%s: compact bytes differ\nwant %.200q\ngot  %.200q", id, want, compact)
		}
		checkEqual(t, id+" (decode compact)", data, mustDecode(t, id, str(vec, "compact")))
		for _, variant := range cases(vec, "variants") {
			var opts []ReadableOption
			if q, ok := get(variant, "question").(string); ok {
				opts = append(opts, ForQuestion(q))
			}
			readable, _ := EncodeReadable(data, opts...)
			if want := str(variant, "legible_keys"); readable != want {
				t.Errorf("%s: readable bytes differ (question %v)\nwant %.200q\ngot  %.200q", id, get(variant, "question"), want, readable)
			}
			dense, _ := EncodeReadable(data, append(opts, DenseRows())...)
			if want := str(variant, "dense"); dense != want {
				t.Errorf("%s: dense bytes differ\nwant %.200q\ngot  %.200q", id, want, dense)
			}
			checkEqual(t, id+" (decode readable)", data, mustDecode(t, id, str(variant, "legible_keys")))
		}
	}
}

func TestConformanceRoundTrip(t *testing.T) {
	for _, vec := range cases(fixture(t, "conformance_tests.json"), "") {
		id, data := str(vec, "id"), get(vec, "data")
		text, err := Encode(data)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		checkEqual(t, id, data, mustDecode(t, id, text))
		typed, _ := Encode(data, WithMode(ModeTyped))
		back, err := Decode(typed)
		if err != nil {
			t.Fatalf("%s: typed: %v", id, err)
		}
		checkEqual(t, id+" (typed)", data, back)
	}
}

func TestWireVectors(t *testing.T) {
	for _, vec := range cases(fixture(t, "conformance_wire_vectors.json"), "") {
		id := str(vec, "id")
		checkEqual(t, id, get(vec, "data"), mustDecode(t, id, str(vec, "wire")))
	}
}

func TestValueVectors(t *testing.T) {
	f := fixture(t, "value_vectors.json")
	for _, c := range cases(f, "standalone") {
		got, err := EncodeValue(get(c, "value"))
		if err != nil || got != str(c, "standalone") {
			t.Errorf("%s: want %q, got %q (%v)", str(c, "name"), str(c, "standalone"), got, err)
		}
		checkEqual(t, str(c, "name")+" (read back)", get(c, "value"), mustDecode(t, str(c, "name"), got))
	}
	for _, c := range cases(f, "decode") {
		checkEqual(t, str(c, "name"), get(c, "expected"), mustDecode(t, str(c, "name"), str(c, "text")))
	}
}

// special turns {"$num": "NaN"} and the like into the float JSON cannot hold.
func special(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = special(e)
		}
		return out
	case *Object:
		if x.Len() == 1 && x.Has("$num") {
			switch str(x, "$num") {
			case "NaN":
				return math.NaN()
			case "Infinity":
				return math.Inf(1)
			case "-Infinity":
				return math.Inf(-1)
			}
		}
		out := &Object{}
		for _, k := range x.Keys() {
			out.Set(k, special(get(x, k)))
		}
		return out
	}
	return v
}

func TestNumberVectors(t *testing.T) {
	f := fixture(t, "number_vectors.json")
	for _, c := range cases(f, "encode") {
		got, err := Encode(special(get(c, "value")))
		if err != nil || got != str(c, "expected") {
			t.Errorf("%s: want %q, got %q (%v)", str(c, "name"), str(c, "expected"), got, err)
		}
	}
	for _, c := range cases(f, "decode") {
		name, text := str(c, "name"), str(c, "text")
		got, err := Decode(text)
		switch {
		case get(c, "error") != nil:
			if err == nil || !strings.Contains(err.Error(), str(c, "error")) {
				t.Errorf("%s: want error %q, got %v (%v)", name, str(c, "error"), got, err)
			}
		case get(c, "exact") != nil:
			b, ok := got.(*big.Int)
			if err != nil || !ok || b.String() != str(c, "exact") {
				t.Errorf("%s: want exactly %s, got %#v (%v)", name, str(c, "exact"), got, err)
			}
		default:
			if err != nil || !Equal(get(c, "equals"), got) {
				t.Errorf("%s: want %v, got %v (%v)", name, get(c, "equals"), got, err)
			}
		}
	}
}

func TestReadVectors(t *testing.T) {
	for _, c := range cases(fixture(t, "read_vectors.json"), "cases") {
		name := str(c, "name")
		got, err := Decode(str(c, "text"))
		if get(c, "expected") == "error" {
			if err == nil {
				t.Errorf("%s: want an error, got %v", name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		checkEqual(t, name, get(c, "expected"), got)
	}
}

func TestTimeVectors(t *testing.T) {
	f := fixture(t, "time_vectors.json")
	for _, c := range cases(f, "encode") {
		name := str(c, "name")
		got, err := Encode(get(c, "value"), WithTimeDeltas())
		if err != nil || got != str(c, "expected") {
			t.Errorf("%s: want %q, got %q (%v)", name, str(c, "expected"), got, err)
		}
		checkEqual(t, name+" (decode)", get(c, "value"), mustDecode(t, name, got))
		plain, _ := Encode(get(c, "value"))
		if strings.Contains(plain, "+t") {
			t.Errorf("%s: time columns written without the option: %q", name, plain)
		}
	}
	for _, c := range cases(f, "decode") {
		checkEqual(t, str(c, "name"), get(c, "expected"), mustDecode(t, str(c, "name"), str(c, "text")))
	}
	for _, c := range cases(f, "invalid") {
		name := str(c, "name")
		got, err := Decode(str(c, "text"))
		if err == nil {
			t.Errorf("%s: want an error, got %v", name, got)
		} else if want := str(c, "error"); want != "" && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want error containing %q, got %v", name, want, err)
		}
	}
}

// TestReadEdgeCases reads the shared reader edge cases (spec fixtures/read_edge_cases.json: 1.x text, escapes,
// every document kind, CRLF, malformed input), then testdata/read_edge_cases_extra.json: cases where the spec
// leaves the result open and this SDK reads as Python and TypeScript do (typed text, 1.x details, 1e-400).
func TestReadEdgeCases(t *testing.T) {
	extra, err := os.ReadFile(filepath.Join("testdata", "read_edge_cases_extra.json"))
	if err != nil {
		t.Fatal(err)
	}
	local, err := FromJSON(extra)
	if err != nil {
		t.Fatal(err)
	}
	all := append(cases(fixture(t, "read_edge_cases.json"), "cases"), cases(local, "cases")...)
	if len(all) < 80 {
		t.Fatalf("expected 80 cases, got %d", len(all))
	}
	for _, c := range all {
		name := str(c, "name")
		got, err := Decode(str(c, "text"))
		if get(c, "error") == true {
			if err == nil {
				t.Errorf("%s: want an error, got %v", name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		checkEqual(t, name, get(c, "expected"), got)
	}
}

// TestRoundTripVectors: spec 2.3 section 7 (round_trip_vectors.json). Every SDK writes each value byte for byte
// and reads it back.
func TestRoundTripVectors(t *testing.T) {
	f := fixture(t, "round_trip_vectors.json")
	for _, c := range cases(f, "encode") {
		name, value := str(c, "name"), get(c, "value")
		var text string
		var err error
		switch str(c, "mode") {
		case "compact":
			text, err = Encode(value)
		case "readable":
			text, err = EncodeReadable(value)
		default:
			text, err = EncodeValue(value)
		}
		if err != nil || text != str(c, "expected") {
			t.Errorf("%s: want %q, got %q (%v)", name, str(c, "expected"), text, err)
			continue
		}
		back, err := Decode(text)
		if err != nil {
			t.Errorf("%s: read back: %v", name, err)
			continue
		}
		checkEqual(t, name+" (read back)", value, back)
	}
	for _, c := range cases(f, "decode") {
		got, err := Decode(str(c, "text"))
		if err != nil {
			t.Errorf("%s: %v", str(c, "name"), err)
			continue
		}
		checkEqual(t, str(c, "name"), get(c, "expected"), got)
	}
}
