package ciuspt_test

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/opengovpt/ciuspt"
)

func ExampleWrite() {
	doc := sampleInvoice()
	var buf bytes.Buffer
	if err := ciuspt.Write(&buf, doc); err != nil {
		panic(err)
	}
	fmt.Println(strings.Contains(buf.String(), ciuspt.DefaultCustomizationID))
	// Output:
	// true
}
