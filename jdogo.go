// Package jdogo reads and writes JDogo, a compact, lossless text format for JSON-like data, aimed at
// LLM prompts and APIs. It implements JDogo spec 2.3.2 and writes the same bytes as the Python,
// TypeScript and Java SDKs on every shared conformance vector.
//
// A list of objects becomes a table whose structure appears once, in a header:
//
//	rows := []any{
//		jdogo.NewObject("id", 1, "name", "Ana", "city", "Paris"),
//		jdogo.NewObject("id", 2, "name", "Bo", "city", "Oslo"),
//	}
//	text, _ := jdogo.Encode(rows) // "@id,name,city\n1,Ana,Paris\n2,Bo,Oslo"
//	back, _ := jdogo.Decode(text) // the same rows
//
// The 3.0 names are the same in every JDogo SDK: Encode with a mode (WithMode(ModeReadable),
// WithMode(ModeTyped)) and Decode, which reads compact, readable and typed text, any JSON, and JDogo 1.x.
//
// Decoded values use this model: nil, bool, string, int64, *big.Int (integers beyond 64 bits),
// float64, []any and *Object (an object that keeps its key order). The encoders also accept Go
// numbers, map[string]any (keys sorted) and anything encoding/json can marshal, such as structs.
package jdogo

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// SpecVersion is the JDogo specification this package implements.
const SpecVersion = "2.3.2"

// MaxDepth and MaxCollection are the default limits of the readers, the same in every SDK: documents
// nested deeper than 64 levels or holding more than 100,000 items in one list are refused. The
// encoders refuse values nested deeper than MaxDepth, so they never write text a reader would reject.
const (
	MaxDepth      = 64
	MaxCollection = 100_000
	// MaxExpansion is the default number of characters a document may copy through column constants,
	// dictionaries, prefixes, suffixes and '^' cells (spec 2.3.2 section 8).
	MaxExpansion = 50_000_000
)

// ------------------------------------------------------------------ writing

// EncodeOption configures Encode.
type EncodeOption func(*encodeConfig)

type encodeConfig struct {
	timeDeltas bool
	mode       Mode
}

// Mode is the form Encode writes, the same three in every JDogo SDK.
type Mode int

const (
	// ModeCompact is the smallest lossless text (the default).
	ModeCompact Mode = iota
	// ModeReadable writes full key names and values, for logs and prompts (EncodeReadable).
	ModeReadable
	// ModeTyped writes the compact text after a '!JDOGO/2 @doc' line.
	ModeTyped
)

func (m Mode) String() string {
	switch m {
	case ModeCompact:
		return "compact"
	case ModeReadable:
		return "readable"
	case ModeTyped:
		return "typed"
	}
	return fmt.Sprintf("Mode(%d)", int(m))
}

// WithMode picks the form Encode writes: ModeCompact (default), ModeReadable or ModeTyped.
func WithMode(m Mode) EncodeOption { return func(c *encodeConfig) { c.mode = m } }

// WithTimeDeltas writes columns of canonical UTC timestamps ('2026-11-01T08:05:51Z', or with exactly
// three fraction digits) as '+t' / '+t3' differences (spec 2.2), in ModeCompact only. Readers that only
// know spec 2.1 reject such documents, so turn it on once every reader is on 2.2.
func WithTimeDeltas() EncodeOption { return func(c *encodeConfig) { c.timeDeltas = true } }

// ErrInvalidArgument is wrapped by the errors Encode returns for an invalid option: an unknown Mode, or
// WithTimeDeltas outside ModeCompact.
var ErrInvalidArgument error = &sentinel{"jdogo: invalid argument"}

// ErrJDogo matches, with errors.Is, every error this package returns: a *SyntaxError, a *LimitError and
// ErrInvalidArgument. ErrSyntax and ErrLimit match one kind.
var (
	ErrJDogo  error = &sentinel{"jdogo"}
	ErrSyntax error = &sentinel{"jdogo: invalid text"}
	ErrLimit  error = &sentinel{"jdogo: limit exceeded"}
)

type sentinel struct{ msg string }

func (e *sentinel) Error() string { return e.msg }

// Is makes every sentinel of this package match ErrJDogo too.
func (e *sentinel) Is(target error) bool { return target == ErrJDogo }

// Encode returns the JDogo text for v, by default the compact document: the lossless default format,
// the same bytes the other SDKs write. WithMode(ModeReadable) and WithMode(ModeTyped) pick the other
// forms. Decode gives the value back.
func Encode(v any, opts ...EncodeOption) (string, error) {
	var cfg encodeConfig
	for _, o := range opts {
		o(&cfg)
	}
	switch cfg.mode {
	case ModeCompact:
	case ModeReadable, ModeTyped:
		if cfg.timeDeltas {
			return "", fmt.Errorf("%w: WithTimeDeltas works with ModeCompact only", ErrInvalidArgument)
		}
	default:
		return "", fmt.Errorf("%w: unknown mode %v: use ModeCompact, ModeReadable or ModeTyped", ErrInvalidArgument, cfg.mode)
	}
	n, err := normalize(v, 0, MaxDepth)
	if err != nil {
		return "", err
	}
	switch cfg.mode {
	case ModeReadable:
		return encodeReadable(n, "", false), nil
	case ModeTyped:
		if v == nil {
			return typedV1Header + "\nnull", nil
		}
		return typedDocMarker + "\n" + encodeCompact(n, false), nil
	}
	return encodeCompact(n, cfg.timeDeltas), nil
}

// EncodeTyped returns typed JDogo: the line '!JDOGO/2 @doc' followed by the compact document. null is
// written as '!JDOGO/2 @mode TYPED' and a line 'null', as Java writes it.
//
// Deprecated: use Encode(v, WithMode(ModeTyped)). Kept until 3.1.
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

type decodeConfig struct {
	maxDepth, maxCollection int
	maxExpansion            int64
	documentOnly            bool
}

// WithMaxDepth changes how deeply a document may nest (default MaxDepth).
func WithMaxDepth(n int) DecodeOption { return func(c *decodeConfig) { c.maxDepth = n } }

// DocumentOnly makes Decode read compact and readable documents and JSON only, as Decode did in 2.x:
// typed ('!JDOGO/2') and JDogo 1.x text return a *SyntaxError instead of being read. Use it for input
// that must be a document.
func DocumentOnly() DecodeOption { return func(c *decodeConfig) { c.documentOnly = true } }

// WithMaxCollection changes how many items one list or table may hold (default MaxCollection).
func WithMaxCollection(n int) DecodeOption { return func(c *decodeConfig) { c.maxCollection = n } }

// WithMaxExpansion changes how many characters a document may copy through column constants,
// dictionaries, prefixes, suffixes and '^' cells (default MaxExpansion, spec 2.3.2 section 8).
func WithMaxExpansion(n int64) DecodeOption { return func(c *decodeConfig) { c.maxExpansion = n } }

func decodeLimits(opts []DecodeOption) decodeConfig {
	cfg := decodeConfig{maxDepth: MaxDepth, maxCollection: MaxCollection, maxExpansion: MaxExpansion}
	for _, o := range opts {
		o(&cfg)
	}
	return cfg
}

// Decode reads JDogo text, the same in every JDogo SDK: compact, readable and typed ('!JDOGO/2') text,
// any JSON, and text written by JDogo 1.x when it is not a valid document and carries a 1.x marker
// (spec 2.1 section 10). A byte-order mark is ignored and empty or whitespace-only text reads as nil.
// Invalid text returns a *SyntaxError, a limit a *LimitError; Decode never makes up values.
func Decode(text string, opts ...DecodeOption) (any, error) {
	cfg := decodeLimits(opts)
	if cfg.documentOnly {
		return decodeDocument(text, cfg.maxDepth, cfg.maxCollection, cfg.maxExpansion)
	}
	text = strings.TrimPrefix(validText(text), "\uFEFF")
	legacy := legacyReader{maxDepth: cfg.maxDepth, maxCollection: cfg.maxCollection, maxExpansion: cfg.maxExpansion}
	if strings.HasPrefix(strings.TrimSpace(text), "!JDOGO/2") {
		return legacy.decodeTyped(text)
	}
	v, err := decodeDocument(text, cfg.maxDepth, cfg.maxCollection, cfg.maxExpansion)
	var syntax *SyntaxError
	if errors.As(err, &syntax) && looksV1(text) { // a limit is the answer, not a sign of 1.x text
		return legacy.decodeV1(text)
	}
	return v, err
}

// Read is Decode.
//
// Deprecated: use Decode, which reads the same text since 3.0. Kept until 3.1.
func Read(text string, opts ...DecodeOption) (any, error) { return Decode(text, opts...) }

// Unmarshal reads text as Read does and stores the result in the value out points to, as
// json.Unmarshal would store the equivalent JSON (so struct tags apply).
func Unmarshal(text string, out any, opts ...DecodeOption) error {
	v, err := Decode(text, opts...)
	if err != nil {
		return err
	}
	data, err := ToJSON(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
