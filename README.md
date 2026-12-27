<p align="center">
  <a href="https://jdogo.dev">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://jdogo.dev/assets/readme/hero-dark.svg">
      <source media="(prefers-color-scheme: light)" srcset="https://jdogo.dev/assets/readme/hero-light.svg">
      <img alt="JDogo: 67 tokens vs TOON 83 and JSON 121 for the same five records" src="https://jdogo.dev/assets/readme/hero.svg" width="100%">
    </picture>
  </a>
</p>

<p align="center">
  <a href="https://pkg.go.dev/github.com/jdogo-dev/jdogo-go/v3"><img src="https://raw.githubusercontent.com/jdogo-dev/jdogo/main/docs/images/readme/badges/go-pkg.svg" alt="pkg.go.dev v3.1.1"></a>
  <a href="https://go.dev"><img src="https://raw.githubusercontent.com/jdogo-dev/jdogo/main/docs/images/readme/badges/go-ver.svg" alt="Go 1.26+"></a>
  <a href="https://github.com/jdogo-dev/jdogo-spec"><img src="https://raw.githubusercontent.com/jdogo-dev/jdogo/main/docs/images/readme/badges/spec.svg" alt="Spec 2.3.2"></a>
  <a href="https://www.apache.org/licenses/LICENSE-2.0"><img src="https://raw.githubusercontent.com/jdogo-dev/jdogo/main/docs/images/readme/badges/license.svg" alt="Apache-2.0"></a>
  <a href="https://jdogo.dev/docs/sdk/go"><img src="https://raw.githubusercontent.com/jdogo-dev/jdogo/main/docs/images/readme/badges/docs.svg" alt="Docs"></a>
  <a href="https://youtu.be/r4_eN3yPzdk"><img src="https://raw.githubusercontent.com/jdogo-dev/jdogo/main/docs/images/readme/badges/youtube.svg" alt="Watch Official Film"></a>
</p>

<p align="center">
  <strong>JDogo for Go</strong> — Fast, zero-dependency Spec 2.3.2 codec for LLM prompts, APIs, Kafka, and logs.<br>
  Decodes faster than <code>encoding/json</code> · Byte-identical across 11 languages · Go 1.26+.
</p>

<p align="center">
  <a href="https://jdogo.dev/playground"><strong>Playground</strong></a> ·
  <a href="https://jdogo.dev/docs/sdk/go">Go Docs</a> ·
  <a href="https://jdogo.dev/benchmarks">Benchmarks</a> ·
  <a href="https://jdogo.dev/docs/sdks">All 11 Languages</a>
</p>


<p align="center">
  <a href="https://youtu.be/r4_eN3yPzdk">
    <img src="https://raw.githubusercontent.com/jdogo-dev/jdogo/main/docs/images/readme/launch-film-thumb.jpg" alt="Watch JDogo 3.0 Official Launch Film on YouTube (−53.6% tokens, smaller than Avro, zero code changes)" width="85%">
  </a><br>
  <sub><a href="https://youtu.be/r4_eN3yPzdk">▶ Watch the official JDogo 3.0 launch film on YouTube (1:47)</a></sub>
</p>

---

## Install & Quick Start

```bash
go get github.com/jdogo-dev/jdogo-go/v3
```

```go
import "github.com/jdogo-dev/jdogo-go/v3"

type Order struct {
	ID     int     `json:"id"`
	Status string  `json:"status"`
	Total  float64 `json:"total"`
}

text, err := jdogo.Encode([]Order{{1001, "shipped", 20}, {1002, "pending", 25.5}})
// "@id,status,total\n1001,shipped,20\n1002,pending,25.5"

var back []Order
err = jdogo.Unmarshal(text, &back) // equals the original slice
```

For untyped payloads, `jdogo.Decode(text)` returns ordered `*jdogo.Object` values (preserving exact key order and `*big.Int` precision).

---

## Why Go services use JDogo

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://jdogo.dev/assets/readme/wire-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="https://jdogo.dev/assets/readme/wire-light.svg">
    <img alt="Wire size after gzip across 200 payloads: JDogo 332 KB vs Avro 417 KB vs JSON 480 KB" src="https://jdogo.dev/assets/readme/wire.svg" width="100%">
  </picture>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://jdogo.dev/assets/readme/sdk-speed-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="https://jdogo.dev/assets/readme/sdk-speed-light.svg">
    <img alt="JDogo 3.0.1 codec throughput across all 10 SDKs" src="https://jdogo.dev/assets/readme/sdk-speed.svg" width="100%">
  </picture>
</p>

- **−53.6% LLM prompt tokens** vs. minified JSON and **−30.9%** vs. TOON 4.4 (`o200k`).
- **30.8% smaller than gzipped JSON** and **20.5% smaller than gzipped Avro**, with **no schema registry**.
- **200/200 lossless round trips** and **zero migration** (any valid JSON is valid JDogo).
- **19.2 MB/s encode · 62.6 MB/s decode** (faster decode than `encoding/json`'s 49.6 MB/s on the 206-value suite).

---

## Modes, timestamps & security limits

```go
// Readable mode (full keys/values for LLM prompts or logs):
readable, err := jdogo.Encode(orders, jdogo.WithMode(jdogo.ModeReadable))

// Delta-encode UTC timestamps (+t / +t3) for telemetry and event batches:
logs, err := jdogo.Encode(events, jdogo.WithTimeDeltas())

// Safe by default (Spec 2.3.2): depth <= 64, collection <= 100k, expansion <= 50M chars
v, err := jdogo.Decode(untrusted, jdogo.WithMaxExpansion(50_000_000))
```

Full API, error types, and cross-language notes: **[jdogo.dev/docs/sdk/go](https://jdogo.dev/docs/sdk/go)**.

---

## Not in this release

This module is the codec plus compute (below). The other AI helpers of the other SDKs (`ask()`, the prompt builder, the optimizer, MCP, context sync), the streaming reader and writer, and writing JDogo 1.x text are not included.

### Compute: exact aggregates

Package `compute` answers counting and aggregate questions exactly: the model writes a one-line expression from a schema card, and Go evaluates it. Model text is never executed, and `Verify` recounts the answer independently.

```go
import "github.com/jdogo-dev/jdogo-go/v3/compute"

prompt := compute.FormatPrompt("How many orders shipped to Berlin?", rows) // send this to your model
expr, ok := compute.ParseAnswer(reply)                                     // count where city = "Berlin"
if ok {
	res := compute.Run(expr, rows) // res.Value: int64(2); res.Error explains a bad expression
	fmt.Println(res.Value, compute.Verify(expr, rows, res.Value)) // 2 passed
}
```

Sums are exact (0.1 + 0.2 is 0.3, totals past 2^53 keep every digit). The grammar, results and schema card match the Python, TypeScript and Java SDKs.

`compute.FormatFullPrompt(question, rows)` puts the data itself in the prompt, as readable JDogo, instead of the schema card (the `full` view of the other SDKs): more input tokens, but the model sees the values.

<details>
<summary><strong>Values and type mapping</strong></summary>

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

</details>

<details>
<summary><strong>Development & testing</strong></summary>

```bash
git clone --recurse-submodules https://github.com/jdogo-dev/jdogo-go
cd jdogo-go
go test ./...
```

</details>

## More from JDogo

This package is one part of JDogo. Around the same format:

- **MCP proxy, no code changes.** [`@jdogo/mcp-proxy`](https://github.com/jdogo-dev/jdogo-mcp-proxy) sits in front of any MCP server in Claude Code, Cursor or Codex: smaller tool results, big tables kept as handles the agent asks exact questions of, only the changes on later calls, exported files as handles (`lens`), and opt-in fresh answers in long sessions. Start with `npx -y @jdogo/mcp-proxy init --client codex` (or `claude`, `cursor`).
- **Exact answers.** The compute in this SDK is the same computation and check the proxy's `jdogo_ctx` and `lens` use: the model writes a query, JDogo computes it over every row and checks the result. See [grounded compute](https://jdogo.dev/docs/grounded-compute). Known issue in proxy 4.4.0: arithmetic between columns (`price * qty`) is done in floating point and can be off while the answer says checked; the fix is [in review](https://github.com/jdogo-dev/jdogo-mcp-proxy/pull/34).
- **Measured in long agent sessions.** With data that changed every turn, agents using the proxy's handles and refresh policy answered 316 of 432 questions correctly against 182 with raw JSON (Claude Haiku) and 90 of 96 against 76 (Codex); simulated workloads, limits on the [benchmarks page](https://jdogo.dev/benchmarks#lsTitle).
- **Try it** in the [playground](https://jdogo.dev/playground), or read the [docs](https://jdogo.dev/docs).

## License

[Apache-2.0](LICENSE)
