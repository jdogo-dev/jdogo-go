package jdogo_test

import (
	"fmt"

	"github.com/jdogo-dev/jdogo-go/v3"
)

type Order struct {
	ID     int     `json:"id"`
	Status string  `json:"status"`
	Total  float64 `json:"total"`
}

func ExampleEncode() {
	text, _ := jdogo.Encode([]Order{{1001, "shipped", 20}, {1002, "pending", 25.5}})
	fmt.Println(text)

	var back []Order
	_ = jdogo.Unmarshal(text, &back)
	fmt.Printf("%+v\n", back)
	// Output:
	// @id,status,total
	// 1001,shipped,20
	// 1002,pending,25.5
	// [{ID:1001 Status:shipped Total:20} {ID:1002 Status:pending Total:25.5}]
}

func ExampleEncode_table() {
	var rows []any
	for i := 0; i < 6; i++ {
		status := []string{"shipped", "pending"}[i%2]
		rows = append(rows, jdogo.NewObject("id", 1001+i, "customer", fmt.Sprint("Customer ", i), "status", status, "total", 20+5*i))
	}
	text, _ := jdogo.Encode(rows)
	fmt.Println(text)
	// Output:
	// @id+,customer,status,total
	// 1001,Customer 0,shipped,20
	// 1,Customer 1,pending,25
	// 1,Customer 2,shipped,30
	// 1,Customer 3,pending,35
	// 1,Customer 4,shipped,40
	// 1,Customer 5,pending,45
}

func ExampleDecode() {
	v, _ := jdogo.Decode("@id,name\n1,Ana\n2,Bo")
	for _, row := range v.([]any) {
		name, _ := row.(*jdogo.Object).Get("name")
		fmt.Println(name)
	}
	// Output:
	// Ana
	// Bo
}

func ExampleEncodeReadable() {
	text, _ := jdogo.EncodeReadable(jdogo.NewObject("name", "Ana", "score", 0.5))
	fmt.Println(text)
	// Output:
	// @=name,score
	// Ana,0.5
}
