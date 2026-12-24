# Changelog

## v3.1.1 (2026-12-25)

All 11 JDogo SDKs are released together as 3.1.1, on jdogo-spec `471a217`. The only code change is in jdogo-js (TypeScript / JavaScript).

- No changes in this SDK; it is released so every SDK keeps one version.

## v3.1.0 (2026-12-24)

All 11 JDogo SDKs are released together as 3.1.0, on jdogo-spec `471a217` (218 shared compute cases).

- **New package `github.com/jdogo-dev/jdogo-go/v3/compute`**: exact answers to counting and aggregate questions, ported from the Python, TypeScript and Java SDKs. A model writes a short expression from a schema card (`count where status = "SHIPPED"`, `sum(total) where customer.city = "Berlin"`, `top 3 group by dept with avg(salary)`) and `compute.Run` evaluates it over the data; model text is never executed. `compute.Verify` recomputes the answer with a second, simpler evaluator and returns `passed`, `mismatch: ...` or `not checked: ...`, so a wrong answer is caught. Also `SchemaCard`, `FormatPrompt`, `FormatRoutingPrompt`, `ParseAnswer`, `Question`, `IsNeedRows`, `IsGroupByQuery` and the `Instruction` and `RoutingInstruction` texts. This module has no `ask()`, so compute is its own package: call your model between `FormatPrompt` and `Run`.
- **Exact sums:** `sum` adds each value as the decimal it is written as, so whole totals past 2^53 are exact and 0.1 + 0.2 is 0.3. The result is a number when it holds the total exactly (`int64`, `*big.Int` or `float64`), else the exact digits as a string (`"10000000000000000.5"`). `avg` divides the exact total, `median` takes the midpoint without overflow, and an infinite or NaN value in an aggregate is an error that says "out of range". `Verify` recounts whole sums exactly, so a rounded total is a mismatch.
- **Exact group-by scores:** `top`/`bottom`/`rank` group by `sum` or `avg` rank groups by their exact totals (A with 1e14 + 0.001 - 1e14 beats B with 0.0005), and ties compare exactly; `Verify` recounts decimal sums and averages from the values as written, so a total of 0.001 after cancellation is `passed`.
- **Full-data compute prompt:** `compute.FormatFullPrompt(question, data)` builds the compute prompt with the data itself, as readable JDogo with its row count and the instruction that explains it (rows numbered from 20 rows), instead of the schema card. The text is byte for byte the `full` view of Python's `format_compute_prompt` and of TypeScript's and Java's `formatComputePrompt`; tests compare it with 19 prompts written by Python.
- Tests run the shared vectors of spec commit `471a217`: all 218 compute cases (`spec/fixtures/compute_vectors.json`) and the instruction texts.

## v3.0.2 (2026-12-08)

Spec 2.3.2. No output changes: every document is written with the same bytes as 3.0.1.

- **Go 1.26 or later** (`go 1.26` in `go.mod`, was 1.22): the oldest Go the Go team still supports. With Go 1.21 or later, an older `go` command downloads the toolchain by itself; with `GOTOOLCHAIN=local` it needs Go 1.26. CI runs Go 1.26 and 1.27.
- Tests run the shared vectors of spec commit `89e5317` (6 new API cases).

## v3.0.1 (2026-12-06)

Spec 2.3.2. No output changes: every document is written with the same bytes as v3.0.0.

- **Security: expansion limit (spec 2.3.2 section 8).** Column constants, dictionary entries, prefixes, suffixes and `^` cells let a short document stand for far more data: 0.3 MB could read as 10 GB, and `Decode` copied each repeated list or object. `Decode` now counts what these copy and returns a `*LimitError` past 50,000,000 characters (`WithMaxExpansion`, `MaxExpansion`).
- **Error sentinels for `errors.Is`:** `ErrJDogo` matches every error the package returns, `ErrSyntax` a `*SyntaxError` and `ErrLimit` a `*LimitError`; `ErrInvalidArgument` matches `ErrJDogo` too.
- A limit error is no longer retried as 1.x text.

## v3.0.0 (2026-12-05)

The 3.0 names, the same in every JDogo SDK. The format does not change: the bytes are those of 2.4.0 (spec 2.3.1).

- **Module path `github.com/jdogo-dev/jdogo-go/v3`** (Go's rule for a major version). Change the import; nothing else is required.
- **`Encode` takes a mode:** `Encode(v, WithMode(ModeReadable))`, `Encode(v, WithMode(ModeTyped))`; `ModeCompact` is the default. An unknown mode, or `WithTimeDeltas` outside `ModeCompact`, returns an error wrapping the new `ErrInvalidArgument`.
- **`Decode` reads everything** (typed JDogo, documents, any JSON, and JDogo 1.x when the text carries a 1.x marker), as `Read` did and as `decode` does in every SDK. In 2.x it read documents and JSON only. `Unmarshal` uses it.
- **`DocumentOnly()`** keeps 2.x `Decode`: documents and JSON only, typed and 1.x text are a `*SyntaxError`.
- **Deprecated until 3.1:** `Read` (now `Decode`) and `EncodeTyped` (`Encode` with `ModeTyped`). `EncodeReadable` stays for its `ForQuestion` and `DenseRows` options.
- Tests run the shared 3.0 API vectors (`spec/fixtures/api_vectors.json`, 56 cases).

## v2.4.0 (2026-12-05)

First release, in step with JDogo 2.4.0 for Python and TypeScript and 2.4.1 for Java.

- The codec for JDogo spec 2.3.1: `Encode` (compact, with `WithTimeDeltas` for spec 2.2 time columns), `EncodeReadable`, `EncodeTyped`, `EncodeValue`, `Decode`, `Read` (typed JDogo and the JDogo 1.x reader as the spec requires) and `Unmarshal`.
- Passes every codec vector in jdogo-spec byte for byte: `conformance_encode_vectors` (206 values, 251 readable variants), `conformance_tests`, `conformance_wire_vectors`, `value_vectors`, `number_vectors`, `read_vectors`, `time_vectors` and the 63 shared reader edge cases in `read_edge_cases`.
- Spec 2.3.1 round trips, with Java, Python and TypeScript:
  - Record lines (`@:`) read a list or object followed by another field (`a=[1] b=2` failed), and write a fraction with its leading zero (`b=-0.25`; `-.25` read back as text).
  - The readable encoder quotes a prefix/suffix middle that starts with `~` or `^` (it read back as null or a ditto mark).
  - A top-level string that starts with U+FEFF or `!JDOGO/` is quoted (the BOM was dropped; `"!JDOGO/2 @mode TYPED"` read back as null).
  - Tests run the spec's `round_trip_vectors.json`.
