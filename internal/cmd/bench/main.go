// Command bench is the Go side of the cross-language codec benchmark in the jdogo hub
// (scripts/bench_codecs.py). Every SDK's bench program does the same:
//
//	bench <conformance_encode_vectors.json> <out.json>
//
// It reads the 206 shared values, checks that its compact output equals the shared bytes, then times one
// pass over all values for each operation: compact encode, decode of the compact documents, readable
// encode, and the language's standard JSON encode and decode as a baseline. Each time is the median of 11
// batches of at least 200 ms, after 1 s of warm-up. It writes nanoseconds per pass.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/jdogo-dev/jdogo-go/v3"
)

var sink any

func median(op func()) float64 {
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		op()
	}
	start := time.Now()
	op()
	per := max(1, int(200*time.Millisecond/max(time.Since(start), time.Microsecond)))
	batches := make([]float64, 11)
	for b := range batches {
		start := time.Now()
		for i := 0; i < per; i++ {
			op()
		}
		batches[b] = float64(time.Since(start).Nanoseconds()) / float64(per)
	}
	sort.Float64s(batches)
	return batches[5]
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: bench <conformance_encode_vectors.json> <out.json>")
		os.Exit(2)
	}
	raw, err := os.ReadFile(os.Args[1])
	check(err)
	parsed, err := jdogo.FromJSON(raw)
	check(err)
	var plain []map[string]any // the same values as encoding/json reads them, for the baseline
	check(json.Unmarshal(raw, &plain))

	var values, plainValues []any
	var compact []string
	var jsonTexts [][]byte
	for i, v := range parsed.([]any) {
		vec := v.(*jdogo.Object)
		data, _ := vec.Get("data")
		c, _ := vec.Get("compact")
		values = append(values, data)
		compact = append(compact, c.(string))
		plainValues = append(plainValues, plain[i]["data"])
		text, _ := json.Marshal(plain[i]["data"])
		jsonTexts = append(jsonTexts, text)
	}
	mismatches := 0
	for i, v := range values {
		if text, _ := jdogo.Encode(v); text != compact[i] {
			mismatches++
		}
	}

	results := map[string]any{
		"sdk":        "go",
		"values":     len(values),
		"mismatches": mismatches,
		"ns": map[string]float64{
			"encode": median(func() {
				for _, v := range values {
					sink, _ = jdogo.Encode(v)
				}
			}),
			"decode": median(func() {
				for _, c := range compact {
					sink, _ = jdogo.Decode(c)
				}
			}),
			"readable": median(func() {
				for _, v := range values {
					sink, _ = jdogo.EncodeReadable(v)
				}
			}),
			"json_encode": median(func() {
				for _, v := range plainValues {
					sink, _ = json.Marshal(v)
				}
			}),
			"json_decode": median(func() {
				for _, t := range jsonTexts {
					var v any
					_ = json.Unmarshal(t, &v)
					sink = v
				}
			}),
		},
	}
	out, err := json.Marshal(results)
	check(err)
	check(os.WriteFile(os.Args[2], out, 0o644))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
