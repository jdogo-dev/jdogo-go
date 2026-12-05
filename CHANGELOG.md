# Changelog

## v2.4.0 (2026-12-05)

First release, in step with JDogo 2.4.0 for Python and TypeScript and 2.4.1 for Java.

- The codec for JDogo spec 2.3.0: `Encode` (compact, with `WithTimeDeltas` for spec 2.2 time columns), `EncodeReadable`, `EncodeTyped`, `EncodeValue`, `Decode`, `Read` (typed JDogo and the JDogo 1.x reader as the spec requires) and `Unmarshal`.
- Passes every codec vector in jdogo-spec byte for byte: `conformance_encode_vectors` (206 values, 251 readable variants), `conformance_tests`, `conformance_wire_vectors`, `value_vectors`, `number_vectors`, `read_vectors`, `time_vectors` and the 63 shared reader edge cases in `read_edge_cases`.
