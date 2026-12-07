<p align="center"><a href="https://jdogo.dev"><img src="https://jdogo.dev/assets/readme/hero.svg" alt="The same five records cost 121 tokens as JSON, 83 as TOON and 67 as JDogo" width="100%"></a></p>

# JDogo for Go

[![Go Reference](https://pkg.go.dev/badge/github.com/jdogo-dev/jdogo-go/v3.svg)](https://pkg.go.dev/github.com/jdogo-dev/jdogo-go/v3)
[![License](https://img.shields.io/badge/license-Apache--2.0-green.svg)](https://www.apache.org/licenses/LICENSE-2.0)
[![Spec](https://img.shields.io/badge/spec-2.3.2-2e44d6.svg)](https://github.com/jdogo-dev/jdogo-spec)
[![Docs](https://img.shields.io/badge/docs-jdogo.dev-orange.svg)](https://jdogo.dev/docs/sdks)

JDogo is a compact, lossless text format for JSON-like data, made for LLM prompts and APIs. A list of objects becomes a table whose structure appears once, in a header, and the rows hold only values:

```text
@id+,customer,status,total
1001,Customer 0,shipped,20
1,Customer 1,pending,25
1,Customer 2,shipped,30
```

`id+` stores each id as the difference from the one above.

This module implements **JDogo spec 2.3.2**. It writes the same bytes as the [Java](https://github.com/jdogo-dev/jdogo-java), [Python](https://github.com/jdogo-dev/jdogo-python), [TypeScript](https://github.com/jdogo-dev/jdogo-js), [Rust](https://github.com/jdogo-dev/jdogo-rust), [C#](https://github.com/jdogo-dev/jdogo-csharp), [Dart](https://github.com/jdogo-dev/jdogo-dart), [Swift](https://github.com/jdogo-dev/jdogo-swift), [PHP](https://github.com/jdogo-dev/jdogo-php) and [Ruby](https://github.com/jdogo-dev/jdogo-ruby) SDKs on every shared vector in [jdogo-spec](https://github.com/jdogo-dev/jdogo-spec), and reads everything they write.

**[Try it on your own data in the playground →](https://jdogo.dev/playground)** · [Docs for Go](https://jdogo.dev/docs/sdk/go) · [Benchmarks](https://jdogo.dev/benchmarks) · [Every SDK](https://jdogo.dev/docs/sdks)

## Why JDogo

| | Measured |
|---|---|
| **Fewer tokens** | −53% prompt tokens against JSON, −30% against TOON 4.4, on 60 production payloads (o200k) |
| **Smaller on the wire** | 66% fewer bytes than minified JSON on 200 test payloads, 31% fewer after gzip and 21% smaller than Avro after gzip |
| **Lossless** | 200 of 200 round trips exact: key order, integers beyond 64 bits, every decimal digit, `null` kept apart from a missing value |
| **No schema to share** | Each document carries its own header, so a new field is a new column; Avro with an inferred schema kept 161 of the same 200 |
| **Same accuracy for models** | Five current models answered table questions about as well from JDogo as from JSON (364 vs 369 of 370, not a significant difference), with 40% fewer input tokens |
| **One format, eleven languages** | Every SDK writes the same bytes and reads every other's output, checked by shared vectors and cross-language fuzzing on every build |
| **Safe to adopt** | Any JSON is valid JDogo, so a reader accepts both and you can switch one service at a time |

## Where it fits

- **LLM prompts and agent tool results.** Encode rows before they go into a prompt: the model reads them as accurately as JSON, for about half the tokens.
- **APIs between services.** Send the body as `Content-Type: application/jdogo` to clients that ask for it with `Accept: application/jdogo`, and keep JSON for the rest. A Go service can talk to Python, TypeScript, Java or any other JDogo SDK.
- **Queues, logs and files.** Event batches, telemetry and exports shrink the most: in the benchmark, a Kafka batch is 88% smaller than JSON and a 500-point time series 85% smaller, still 50% and 59% smaller after gzip.

## Install

```bash
go get github.com/jdogo-dev/jdogo-go/v3
```

Go 1.22 or newer. No dependencies outside the standard library.

## Quick start

```go
import "github.com/jdogo-dev/jdogo-go/v3"

type Order struct {
	ID     int     `json:"id"`
	Status string  `json:"status"`
	Total  float64 `json:"total"`
}

text, err := jdogo.Encode([]Order{{1001, "shipped", 20}, {1002, "pending", 25.5}})
// text: "@id,status,total\n1001,shipped,20\n1002,pending,25.5"

var back []Order
err = jdogo.Unmarshal(text, &back) // back equals the original orders
```

`Encode` accepts anything `encoding/json` can marshal; struct fields keep their declared order. To read without a target type, use `Decode`:

```go
v, err := jdogo.Decode(text)
for _, row := range v.([]any) {
	order := row.(*jdogo.Object)
	id, _ := order.Get("id") // int64(1001)
}
```

## Modes

| Function | Writes | Spec |
|---|---|---|
| `Encode(v)` | The compact document: column differences (`id+`), dictionaries (`status@a;b`), shared prefixes and suffixes (`email$@example.com`), constants (`n=42`), ditto marks (`^`). The default, lossless format. | 2.0, 2.3 |
| `Encode(v, jdogo.WithTimeDeltas())` | The same, with columns of UTC timestamps stored as differences (`ts+t`, `ts+t3`). Readers on spec 2.1 reject them, so turn it on once every reader is on 2.2. | 2.2 |
| `Encode(v, jdogo.WithMode(jdogo.ModeReadable))` | Readable JDogo: full keys and values, no differences or dictionaries; wide sparse rows as `@:` record lines. Larger, but easy to read in logs and prompts. `EncodeReadable(v, ForQuestion(q))` and `DenseRows()` match the other SDKs' prompt encoder. | 2.3 §3 |
| `Encode(v, jdogo.WithMode(jdogo.ModeTyped))` | Typed JDogo: a line `!JDOGO/2 @doc`, then the compact document. | 2.0 §8 |
| `EncodeValue(v)` | One value on one line, readable on its own (a context value, a tool payload). | 2.1 §2 |

| Function | Reads |
|---|---|
| `Decode(text)` | Everything, as in every JDogo SDK (spec 2.1 §10): ignores a byte-order mark, reads compact, readable and typed JDogo and any JSON, and falls back to the JDogo 1.x reader only when the text is not a valid document and carries a 1.x marker. |
| `Unmarshal(text, &out)` | `Decode`, then stores the result as `json.Unmarshal` would. |

The 3.0 names are the same in every JDogo SDK: `Encode` with a mode and `Decode`. `Read` and `EncodeTyped` still work but are deprecated until 3.1 (`Read` is now `Decode`). In 2.x `Decode` read documents and JSON only; it now also reads typed and 1.x text, and `Decode(text, jdogo.DocumentOnly())` keeps the 2.x behaviour.

An invalid option (an unknown `Mode`, or `WithTimeDeltas` outside `ModeCompact`) returns an error wrapping `jdogo.ErrInvalidArgument`.

Malformed text returns a `*jdogo.SyntaxError` with the byte offset; readers never invent values such as nulls for missing cells. Documents nested deeper than 64 levels or with more than 100,000 items in one list return a `*jdogo.LimitError` (change the limits with `WithMaxDepth` and `WithMaxCollection`). The encoders refuse values nested deeper than 64 levels, so they never write text a reader would reject.

## Values

Decoded values use this model:

| JSON | Go |
|---|---|
| null | `nil` |
| true, false | `bool` |
| string | `string` |
| integer | `int64`, or `*big.Int` beyond 64 bits (kept exactly) |
| other number | `float64` |
| list | `[]any` |
| object | `*jdogo.Object`, which keeps its keys in order |

Encoders also take the other Go integer and float types, `json.Number`, `map[string]any` (keys sorted, as `encoding/json` sorts them) and any type `encoding/json` can marshal. `jdogo.FromJSON` and `jdogo.ToJSON` convert between JSON text and this model with key order kept, and `jdogo.Equal` compares two values (5 and 5.0 are equal, spec 2.1 rule 5.2).

Numbers follow the spec: a whole float below 10^15 is written as an integer, other floats with the shortest digits in ECMAScript layout (`.5`, `1e-7`, `1e+21`), NaN and infinities as `null`, and a number too large for a 64-bit float (`1e999`) is a parse error. JDogo text is UTF-8: invalid UTF-8 in strings or in text being read becomes U+FFFD, as `encoding/json` does.

## Not in this release

This module is the codec. The AI helpers of the other SDKs (`ask()` and compute, the prompt builder and its instructions, the optimizer, MCP, context sync), the streaming reader and writer, and writing JDogo 1.x text are not included.

## Learn more

- [Go on jdogo.dev](https://jdogo.dev/docs/sdk/go): install, types, options, limits and errors
- [Service-to-service transfer](https://jdogo.dev/docs/use-transfer): measurements, setup and rollout
- [Format guide](https://jdogo.dev/docs/format) and the [specification](https://github.com/jdogo-dev/jdogo-spec)
- [Benchmarks](https://jdogo.dev/benchmarks): every payload, format and model, from recorded runs
- [Playground](https://jdogo.dev/playground): paste your own data and compare formats

## Development

```bash
git submodule update --init   # the shared fixtures, in spec/
go test ./...                 # every codec vector in spec/fixtures, byte for byte
go test -run '^$' -fuzz=FuzzRead -fuzztime=60s
```

`JDOGO_SPEC_DIR` points the tests at another checkout of jdogo-spec. `internal/cmd/bench` and `internal/cmd/fuzzbridge` are the Go sides of the cross-language benchmark (`scripts/bench_codecs.py`) and of the cross-language fuzzers in the jdogo hub (`scripts/fuzz_codecs.py --sdks java,py,ts,go`).

## License

Apache 2.0
