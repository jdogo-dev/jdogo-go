// Package jdogo reads and writes JDogo, a compact, lossless text format for JSON-like data, aimed at
// LLM prompts and APIs. It implements JDogo spec 2.3.1 and writes the same bytes as the Python,
// TypeScript and Java SDKs on every shared conformance vector.
//
// A list of objects becomes a table whose structure appears once, in a header:
//
//	rows := []any{
//		jdogo.NewObject("id", 1, "name", "Ana", "city", "Paris"),
//		jdogo.NewObject("id", 2, "name", "Bo", "city", "Oslo"),
//	}
//	text, _ := jdogo.Encode(rows) // "@id,name,city\n1,Ana,Paris\n2,Bo,Oslo"
//	back, _ := jdogo.Read(text)   // the same rows
//
// Decoded values use this model: nil, bool, string, int64, *big.Int (integers beyond 64 bits),
// float64, []any and *Object (an object that keeps its key order). The encoders also accept Go
// numbers, map[string]any (keys sorted) and anything encoding/json can marshal, such as structs.
package jdogo

import (
	"encoding/json"
	"strings"
)

// SpecVersion is the JDogo specification this package implements.
const SpecVersion = "2.3.1"

// MaxDepth and MaxCollection are the default limits of the readers, the same in every SDK: documents
// nested deeper than 64 levels or holding more than 100,000 items in one list are refused. The
// encoders refuse values nested deeper than MaxDepth, so they never write text a reader would reject.
const (
	MaxDepth      = 64
	MaxCollection = 100_000
)

// ------------------------------------------------------------------ writing

// EncodeOption configures Encode and EncodeTyped.
type EncodeOption func(*encodeConfig)

type encodeConfig struct{ timeDeltas bool }

// WithTimeDeltas writes columns of canonical UTC timestamps ('2026-11-01T08:05:51Z', or with exactly
// three fraction digits) as '+t' / '+t3' differences (spec 2.2). Readers that only know spec 2.1
// reject such documents, so turn it on once every reader is on 2.2.
func WithTimeDeltas() EncodeOption { return func(c *encodeConfig) { c.timeDeltas = true } }

// Encode returns the compact JDogo document for v: the lossless default format, the same bytes the
// other SDKs write. Read or Decode gives the value back.
func Encode(v any, opts ...EncodeOption) (string, error) {
	var cfg encodeConfig
	for _, o := range opts {
		o(&cfg)
	}
	n, err := normalize(v, 0, MaxDepth)
	if err != nil {
		return "", err
	}
	return encodeCompact(n, cfg.timeDeltas), nil
}

// EncodeTyped returns typed JDogo: the line '!JDOGO/2 @doc' followed by the compact document. null is
// written as '!JDOGO/2 @mode TYPED' and a line 'null', as Java writes it.
func EncodeTyped(v any, opts ...EncodeOption) (string, error) {
	text, err := Encode(v, opts...)
	if err != nil {
		return "", err
	}
	if v == nil {
		return typedV1Header + "\nnull", nil
	}
	return typedDocMarker + "\n" + text, nil
}

// EncodeValue writes one value on one line, readable on its own (spec 2.1 section 2): a context value
// or a tool payload. A string that would start a document, or read as another type, is quoted.
func EncodeValue(v any) (string, error) {
	n, err := normalize(v, 0, MaxDepth)
	if err != nil {
		return "", err
	}
	return writeInline(n, false, true), nil
}

// ReadableOption configures EncodeReadable.
type ReadableOption func(*readableConfig)

type readableConfig struct {
	question string
	dense    bool
}

// ForQuestion keeps columns verbatim when the question quotes one of their values, so a model can
// match the text it was asked about.
func ForQuestion(question string) ReadableOption {
	return func(c *readableConfig) { c.question = question }
}

// DenseRows keeps wide sparse rows as one table instead of '@:' record lines.
func DenseRows() ReadableOption { return func(c *readableConfig) { c.dense = true } }

// EncodeReadable returns readable JDogo: full key names and values, with no differences, dictionaries
// or ditto marks. It is larger than Encode's output but easy to read in logs and prompts, and every
// reader decodes it. The output is the same as Java's DocCodec.encodeLegibleKeys, Python's
// encode_readable and TypeScript's encodeReadable.
func EncodeReadable(v any, opts ...ReadableOption) (string, error) {
	var cfg readableConfig
	for _, o := range opts {
		o(&cfg)
	}
	n, err := normalize(v, 0, MaxDepth)
	if err != nil {
		return "", err
	}
	return encodeReadable(n, cfg.question, cfg.dense), nil
}

// ------------------------------------------------------------------ reading

// DecodeOption configures Decode and Read.
type DecodeOption func(*decodeConfig)

type decodeConfig struct{ maxDepth, maxCollection int }

// WithMaxDepth changes how deeply a document may nest (default MaxDepth).
func WithMaxDepth(n int) DecodeOption { return func(c *decodeConfig) { c.maxDepth = n } }

// WithMaxCollection changes how many items one list or table may hold (default MaxCollection).
func WithMaxCollection(n int) DecodeOption { return func(c *decodeConfig) { c.maxCollection = n } }

func decodeLimits(opts []DecodeOption) decodeConfig {
	cfg := decodeConfig{maxDepth: MaxDepth, maxCollection: MaxCollection}
	for _, o := range opts {
		o(&cfg)
	}
	return cfg
}

// Decode reads a JDogo document, which includes any JSON text. Empty or whitespace-only text reads as
// nil. Text that is not a valid document returns a *SyntaxError; Decode never falls back to a looser
// reading. Use Read to also accept typed JDogo and text written by JDogo 1.x.
func Decode(text string, opts ...DecodeOption) (any, error) {
	cfg := decodeLimits(opts)
	return decodeDocument(text, cfg.maxDepth, cfg.maxCollection)
}

// Read is the default reader (spec 2.1 section 10): it ignores a byte-order mark, reads typed JDogo
// ('!JDOGO/2') and documents, and reads text as JDogo 1.x only when it is not a valid document and
// carries a 1.x marker. Anything else that does not parse returns the document reader's error.
func Read(text string, opts ...DecodeOption) (any, error) {
	cfg := decodeLimits(opts)
	text = strings.TrimPrefix(validText(text), "\uFEFF")
	legacy := legacyReader{maxDepth: cfg.maxDepth, maxCollection: cfg.maxCollection}
	if strings.HasPrefix(strings.TrimSpace(text), "!JDOGO/2") {
		return legacy.decodeTyped(text)
	}
	v, err := decodeDocument(text, cfg.maxDepth, cfg.maxCollection)
	if err != nil && looksV1(text) {
		return legacy.decodeV1(text)
	}
	return v, err
}

// Unmarshal reads text as Read does and stores the result in the value out points to, as
// json.Unmarshal would store the equivalent JSON (so struct tags apply).
func Unmarshal(text string, out any, opts ...DecodeOption) error {
	v, err := Read(text, opts...)
	if err != nil {
		return err
	}
	data, err := ToJSON(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
