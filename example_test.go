package pdf_test

import (
	"bytes"
	"fmt"

	"github.com/bowerbird-si/laravel-go-pdf"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	doc := pdf.NewDocument()
	doc.SetPaperNamed("a4", pdf.OrientationPortrait).
		LoadHTML("<h1>Quarterly Report</h1><p>Summary paragraph.</p>")
	if err := doc.AddInfo("Title", "Quarterly Report"); err != nil {
		panic(err)
	}

	out, err := doc.Output()
	if err != nil {
		panic(err)
	}
	fmt.Println(bytes.HasPrefix(out, []byte("%PDF-1.7")))
	// Output: true
}
