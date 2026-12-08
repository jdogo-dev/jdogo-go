# Changelog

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
