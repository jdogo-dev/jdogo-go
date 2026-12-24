package compute

import (
	"os"
	"strings"
	"testing"

	jdogo "github.com/jdogo-dev/jdogo-go/v3"
)

// testdata/compute_full_view.json holds prompts written by Python's format_compute_prompt(question,
// data, view="full"); the full view must match them byte for byte.
func TestFormatFullPromptMatchesPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/compute_full_view.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jdogo.FromJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := field(doc.(*jdogo.Object), "cases").([]any)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		o := c.(*jdogo.Object)
		t.Run(str(o, "name"), func(t *testing.T) {
			got, err := FormatFullPrompt(str(o, "question"), field(o, "data"))
			if err != nil {
				t.Fatal(err)
			}
			if want := str(o, "expected"); got != want {
				t.Errorf("prompt differs:\n got: %q\nwant: %q", got, want)
			}
		})
	}
}

func TestFormatFullPromptShowsTheData(t *testing.T) {
	rows := []any{
		jdogo.NewObject("id", int64(1), "status", "SHIPPED"),
		jdogo.NewObject("id", int64(2), "status", "PENDING"),
	}
	got, err := FormatFullPrompt("How many orders shipped? Respond with only the number.", rows)
	if err != nil {
		t.Fatal(err)
	}
	want := Instruction + "\n\n" +
		"Data is a CSV table of all 2 rows (the complete result; nothing was left out): the first line (after '@') names the columns, then one row per line.\n\n" +
		"Data (2 rows):\n@id,status\n1,SHIPPED\n2,PENDING\n\n" +
		"Question: How many orders shipped?"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if strings.Contains(got, "Schema:") {
		t.Error("full view must not carry the schema card")
	}
	if _, err := FormatFullPrompt("q", []any{func() {}}); err == nil {
		t.Error("want the encoder's error for a value JDogo cannot write")
	}
}

func TestInstructionForHeaderErrors(t *testing.T) {
	for _, payload := range []string{"@a[b\n1", "@a?b\n1", "@a{b\n1", "@a}\n1", "@\"a\n1", "@a;b\n1"} {
		if got := instructionFor(payload); !strings.HasPrefix(got, "JDogo: '@' header") {
			t.Errorf("%q: got %q", payload, got)
		}
	}
}
