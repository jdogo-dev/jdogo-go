// Command fuzzbridge is the Go side of the cross-language fuzzers in the jdogo hub
// (scripts/fuzz_codecs.py, scripts/fuzz_malformed.py). It speaks the same protocol as the other bridges:
//
//	fuzzbridge encode in.json out.json       in: JSON array of JSON texts;           out: [{ok, text | error}]
//	fuzzbridge timeencode                    the same, with spec 2.2 time columns turned on
//	fuzzbridge reencode                      in: documents; decode each and encode it again
//	fuzzbridge decode in.json out.json       in: JSON array of documents (or null);  out: [{ok, json | error}]
//	fuzzbridge typedencode / typeddecode     the same, for typed JDogo
//	fuzzbridge legacydecode                  decode with the default reader (1.x fallback)
//
// Each result also carries "ms", the time the call took.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jdogo-dev/jdogo-go/v3"
)

type result struct {
	OK        bool    `json:"ok"`
	Text      *string `json:"text,omitempty"`
	JSON      *string `json:"json,omitempty"`
	Error     string  `json:"error,omitempty"`
	ErrorType string  `json:"errorType,omitempty"`
	MS        float64 `json:"ms"`
}

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: fuzzbridge <mode> in.json out.json")
		os.Exit(2)
	}
	mode, inFile, outFile := os.Args[1], os.Args[2], os.Args[3]
	data, err := os.ReadFile(inFile)
	check(err)
	var items []*string
	check(json.Unmarshal(data, &items))

	out := make([]result, len(items))
	for i, item := range items {
		start := time.Now()
		out[i] = run(mode, item)
		out[i].MS = float64(time.Since(start).Microseconds()) / 1000
	}
	data, err = json.Marshal(out)
	check(err)
	check(os.WriteFile(outFile, data, 0o644))
}

func run(mode string, item *string) (r result) {
	defer func() {
		if p := recover(); p != nil { // a panic is a finding, reported like any other failure
			r = failure(fmt.Errorf("panic: %v", p))
		}
	}()
	if item == nil {
		return failure(errors.New("no input"))
	}
	var text string
	var err error
	switch mode {
	case "encode", "timeencode", "typedencode", "reencode":
		var v any
		if mode == "reencode" {
			v, err = jdogo.Decode(*item, jdogo.DocumentOnly())
		} else {
			v, err = jdogo.FromJSON([]byte(*item))
		}
		if err != nil {
			return failure(err)
		}
		switch mode {
		case "timeencode":
			text, err = jdogo.Encode(v, jdogo.WithTimeDeltas())
		case "typedencode":
			text, err = jdogo.Encode(v, jdogo.WithMode(jdogo.ModeTyped))
		default:
			text, err = jdogo.Encode(v)
		}
		if err != nil {
			return failure(err)
		}
		return result{OK: true, Text: &text}
	case "decode", "typeddecode", "legacydecode":
		var v any
		if mode == "decode" { // the document reader, as the other SDKs' bridges use
			v, err = jdogo.Decode(*item, jdogo.DocumentOnly())
		} else {
			v, err = jdogo.Decode(*item)
		}
		if err != nil {
			return failure(err)
		}
		data, err := jdogo.ToJSON(v)
		if err != nil {
			return failure(err)
		}
		text = string(data)
		return result{OK: true, JSON: &text}
	}
	return failure(fmt.Errorf("unknown mode %q", mode))
}

func failure(err error) result {
	typ := fmt.Sprintf("%T", err)
	typ = typ[strings.LastIndex(typ, ".")+1:]
	msg, _, _ := strings.Cut(err.Error(), "\n")
	return result{Error: typ + ": " + msg, ErrorType: typ}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
