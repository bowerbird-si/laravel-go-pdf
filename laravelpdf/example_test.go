package laravelpdf_test

import (
	"bytes"
	"fmt"

	"github.com/bowerbird-si/laravel-go-pdf"
	"github.com/bowerbird-si/laravel-go-pdf/laravelpdf"
)

func ExampleLoadHTML() {
	doc := laravelpdf.LoadHTML("<h1>Quarterly Report</h1><p>Summary paragraph.</p>")
	doc.SetPaperNamed("a4", pdf.OrientationPortrait)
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
