# Changelog

## Unreleased

Spec 2.3.1 (round trips), with Java, Python and TypeScript:
- Record lines (`@:`) read a list or object followed by another field (`a=[1] b=2` failed), and write a fraction with its leading zero (`b=-0.25`; `-.25` read back as text).
- The readable encoder quotes a prefix/suffix middle that starts with `~` or `^` (it read back as null or a ditto mark).
- A top-level string that starts with U+FEFF or `!JDOGO/` is quoted (the BOM was dropped; `"!JDOGO/2 @mode TYPED"` read back as null).
- Tests run the spec's `round_trip_vectors.json`; the fuzz test accepts a large whole float read back as the equal integer.

## v2.4.0 (2026-12-05)

First release, in step with JDogo 2.4.0 for Python and TypeScript and 2.4.1 for Java.

- The codec for JDogo spec 2.3.0: `Encode` (compact, with `WithTimeDeltas` for spec 2.2 time columns), `EncodeReadable`, `EncodeTyped`, `EncodeValue`, `Decode`, `Read` (typed JDogo and the JDogo 1.x reader as the spec requires) and `Unmarshal`.
- Passes every codec vector in jdogo-spec byte for byte: `conformance_encode_vectors` (206 values, 251 readable variants), `conformance_tests`, `conformance_wire_vectors`, `value_vectors`, `number_vectors`, `read_vectors`, `time_vectors` and the 63 shared reader edge cases in `read_edge_cases`.
