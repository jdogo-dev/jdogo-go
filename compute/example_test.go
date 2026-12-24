package compute_test

import (
	"fmt"

	jdogo "github.com/jdogo-dev/jdogo-go/v3"
	"github.com/jdogo-dev/jdogo-go/v3/compute"
)

func Example() {
	rows, _ := jdogo.FromJSON([]byte(`[
		{"id": "o1", "total": 120.5, "city": "Berlin"},
		{"id": "o2", "total": 80, "city": "Oslo"},
		{"id": "o3", "total": 0.1, "city": "Berlin"}
	]`))
	reply := "```\nsum(total) where city = \"Berlin\"\n```" // what a model answered to compute.FormatPrompt
	expr, ok := compute.ParseAnswer(reply)
	if !ok {
		return
	}
	res := compute.Run(expr, rows, compute.WithRowRefs())
	fmt.Println(res.Value, res.RowRefs, compute.Verify(expr, rows, res.Value))
	// Output: 120.6 [o1 o3] passed
}
