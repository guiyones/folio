package danfe

import "github.com/guiyones/folio/internal/platform/pdf"

// The unexported pieces the tests check without drawing a PDF.

var FlexWidths = flexWidths

// FitValue is fitValue in Helvetica, with the size and the lines apart.
func FitValue(size float64, s string, w float64, lines int, linesSize float64) (float64, []string) {
	v := fitValue(pdf.Helvetica, size, s, w, lines, linesSize)
	return v.size, v.lines
}
