package compute

import (
	"math"
	"math/big"
	"strings"
	"testing"
	"time"

	jdogo "github.com/jdogo-dev/jdogo-go/v3"
)

func rowsOf(vals ...any) []any {
	rows := make([]any, len(vals))
	for i, v := range vals {
		rows[i] = jdogo.NewObject("v", v)
	}
	return rows
}

// JSON cannot hold Infinity or NaN, so the shared vectors cannot test them: an aggregate over one is an
// error that says "out of range", never a NaN or infinite answer.
func TestNonFiniteValuesAreOutOfRange(t *testing.T) {
	for _, bad := range []float64{math.Inf(1), math.Inf(-1), math.NaN()} {
		for _, expr := range []string{"sum(v)", "avg(v)", "min(v)", "max(v)", "median(v)"} {
			res := Run(expr, rowsOf(1.5, bad, int64(2)))
			if res.OK || !strings.Contains(res.Error, "out of range") {
				t.Errorf("%s over %v: got ok=%v value=%v error=%q, want an out of range error", expr, bad, res.OK, res.Value, res.Error)
			}
		}
		if res := Run("count", rowsOf(bad)); !res.OK || res.Value != int64(1) {
			t.Errorf("count over %v: got %+v", bad, res)
		}
		if status := Verify("sum(v)", rowsOf(1.0, bad), 1.0); !strings.HasPrefix(status, "not checked") {
			t.Errorf("Verify over %v: got %q, want not checked", bad, status)
		}
	}
}

func TestAvgOverflowIsOutOfRange(t *testing.T) {
	// the exact total is finite as a decimal but the mean is still past the largest float
	res := Run("avg(v)", rowsOf(new(big.Int).Lsh(big.NewInt(1), 1100)))
	if res.OK || !strings.Contains(res.Error, "out of range") {
		t.Errorf("got %+v, want an out of range error", res)
	}
}

func TestExactSumResultTypes(t *testing.T) {
	cases := []struct {
		rows []any
		want any
	}{
		{rowsOf(int64(1), int64(2)), int64(3)},
		{rowsOf(0.1, 0.2), 0.3},
		{rowsOf(1.5, 2.5), 4.0},
		{rowsOf(1e16, 0.5), "10000000000000000.5"},
		{rowsOf(int64(math.MaxInt64), int64(1)), new(big.Int).Add(big.NewInt(math.MaxInt64), big.NewInt(1))},
		{rowsOf(-0.1, 0.1), 0.0},
	}
	for _, c := range cases {
		res := Run("sum(v)", c.rows)
		if !res.OK || !jdogo.Equal(res.Value, c.want) {
			t.Errorf("sum of %v: got %#v, want %#v", c.rows, res.Value, c.want)
		}
		if _, isStr := c.want.(string); isStr && res.Value != c.want {
			t.Errorf("sum of %v: got %#v, want the digits %q", c.rows, res.Value, c.want)
		}
	}
}

// Group scores are exact totals: A's 1e14 + 0.001 - 1e14 is 0.001, more than B's 0.0005.
func TestGroupByRanksExactTotals(t *testing.T) {
	rows := []any{
		jdogo.NewObject("team", "A", "v", int64(100000000000000)),
		jdogo.NewObject("team", "A", "v", 0.001),
		jdogo.NewObject("team", "A", "v", int64(-100000000000000)),
		jdogo.NewObject("team", "B", "v", 0.0005),
	}
	if res := Run("top group by team with sum(v)", rows); res.Value != "A" {
		t.Errorf("top: got %+v, want A", res)
	}
	if res := Run("bottom group by team with sum(v)", rows); res.Value != "B" {
		t.Errorf("bottom: got %+v, want B", res)
	}
	if got := Verify(`sum(v) where team = "A"`, rows, 0.001); got != "passed" {
		t.Errorf("Verify 0.001: got %q, want passed", got)
	}
	if got := Verify(`sum(v) where team = "A"`, rows, 0.0); !strings.HasPrefix(got, "mismatch") {
		t.Errorf("Verify 0: got %q, want mismatch", got)
	}
}

func TestGoNativeData(t *testing.T) {
	type order struct {
		ID     string  `json:"id"`
		Total  float64 `json:"total"`
		Status string  `json:"status"`
	}
	orders := []order{{"a", 10, "paid"}, {"b", 20.5, "open"}, {"c", 30, "paid"}}
	if res := Run(`sum(total) where status = "paid"`, orders); !res.OK || !jdogo.Equal(res.Value, 40) { // encoding/json writes 10.0 as 10
		t.Errorf("structs: got %+v", res)
	}
	maps := []map[string]any{{"n": 1, "s": "x"}, {"n": uint8(2), "s": "y"}, {"n": int32(3), "s": "x"}}
	if res := Run(`sum(n) where s = "x"`, maps, WithRowRefs()); !res.OK || res.Value != int64(4) || !jdogo.Equal(res.RowRefs, []any{0, 2}) {
		t.Errorf("maps: got %+v", res)
	}
	one := map[string]any{"n": 5}
	if res := Run("max(n)", one); !res.OK || res.Value != int64(5) {
		t.Errorf("single record: got %+v", res)
	}
	if res := Run("count", "not a table"); res.OK || res.Error != "Data must be a list of records" {
		t.Errorf("text data: got %+v", res)
	}
	if got := Verify("count", 42, 1); got != "not checked: data is not a list of records" {
		t.Errorf("Verify of text data: got %q", got)
	}
}

func TestLimits(t *testing.T) {
	long := "count where " + strings.Repeat("active = true and ", 600) + "active = true"
	if res := Run(long, rowsOf(true)); res.OK || res.Error != "Expression too long" {
		t.Errorf("long expression: got %+v", res)
	}
	deep := "count where " + strings.Repeat("(", 33) + "v = true" + strings.Repeat(")", 33)
	if res := Run(deep, rowsOf(true)); res.OK || res.Error != "Expression nested too deeply" {
		t.Errorf("deep expression: got %+v", res)
	}
	notNot := "count where " + strings.Repeat("not ", 33) + "v = true"
	if res := Run(notNot, rowsOf(true)); res.OK || res.Error != "Expression nested too deeply" {
		t.Errorf("deep not: got %+v", res)
	}
	huge := make([]any, MaxDatasetRows+1)
	row := jdogo.NewObject("v", true)
	for i := range huge {
		huge[i] = row
	}
	if res := Run("count", huge); res.OK || res.Error != "Dataset exceeds maximum limit of 1,000,000 rows" {
		t.Errorf("huge dataset: got %+v", res)
	}
	if testing.Short() {
		return
	}
	million := make([]any, MaxDatasetRows)
	want := int64(0)
	for i := range million {
		million[i] = jdogo.NewObject("active", true, "qty", int64(i%7))
		want += int64(i % 7)
	}
	start := time.Now()
	res := Run("sum(qty) where active = true", million)
	// about 1 s on a developer machine; the bound leaves room for slow CI runners (the race detector
	// slows it severalfold, so it is not timed there)
	if elapsed := time.Since(start); elapsed > 15*time.Second && !raceEnabled {
		t.Errorf("1M-row filtered sum took %v", elapsed)
	}
	if !res.OK || res.Value != want {
		t.Errorf("1M-row sum: got %+v, want %d", res, want)
	}
}

func TestIsNeedRows(t *testing.T) {
	for _, s := range []string{"NEED_ROWS", "NEED_ROWS.", "`NEED_ROWS`", "The answer is NEED_ROWS for this dataset", "need_rows"} {
		if !IsNeedRows(s) {
			t.Errorf("IsNeedRows(%q) = false", s)
		}
	}
	for _, s := range []string{"count where status = 'ACTIVE'", ""} {
		if IsNeedRows(s) {
			t.Errorf("IsNeedRows(%q) = true", s)
		}
	}
}

func TestIsGroupByQuery(t *testing.T) {
	for expr, want := range map[string]bool{
		"group by dept with count":   true,
		"ratio(count, count)":        true,
		"median(v)":                  true,
		"count where v = 1":          false,
		"not an expression at all !": false,
	} {
		if got := IsGroupByQuery(expr); got != want {
			t.Errorf("IsGroupByQuery(%q) = %v", expr, got)
		}
	}
}

func TestPrompts(t *testing.T) {
	data := rowsOf(int64(1), int64(2))
	p := FormatPrompt("How many? Respond with only the number.", data)
	if !strings.HasPrefix(p, Instruction+"\n\nSchema:\nTable: 2 rows\nColumns:\n- v (number): 1..2") || !strings.HasSuffix(p, "\n\nQuestion: How many?") {
		t.Errorf("compute prompt: %q", p)
	}
	r := FormatRoutingPrompt("How many?", data)
	if !strings.HasPrefix(r, RoutingInstruction+"\n\nTable: 2 rows") || !strings.HasSuffix(r, "\n\nQuestion: How many?") {
		t.Errorf("routing prompt: %q", r)
	}
}

func TestPyFloat(t *testing.T) {
	for f, want := range map[float64]string{
		0.1: "0.1", 2: "2.0", 1e16: "1e+16", 1e15: "1000000000000000.0", 1.5e-5: "1.5e-05",
		0.0001: "0.0001", -2.5: "-2.5", 123456789.125: "123456789.125",
	} {
		if got := pyFloat(f); got != want {
			t.Errorf("pyFloat(%v) = %q, want %q", f, got, want)
		}
	}
}
