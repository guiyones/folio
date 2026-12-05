package danfe

import "github.com/guiyones/folio/internal/platform/pdf"

// The unexported pieces the tests check without drawing a PDF.

var FlexWidths = flexWidths

// FitValue is fitValue in Helvetica, with the size and the lines apart.
func FitValue(size float64, s string, w float64, lines int, linesSize float64) (float64, []string) {
	v := fitValue(pdf.Helvetica, size, s, w, lines, linesSize)
	return v.size, v.lines
}

// ItemCells returns the lines of every column of every item of the proc,
// as the products table breaks them.
func ItemCells(proc []byte) ([][][]string, error) {
	n, err := parse(proc)
	if err != nil {
		return nil, err
	}
	r, err := newRenderer(n, NoMark)
	if err != nil {
		return nil, err
	}

	var items [][][]string
	for _, row := range r.rows() {
		var cells [][]string
		for _, c := range row.cells {
			cells = append(cells, c.lines)
		}
		items = append(items, cells)
	}
	return items, nil
}

// Stub returns how the sentence of the canhoto of the proc is written.
func Stub(proc []byte) (float64, []string, error) {
	n, err := parse(proc)
	if err != nil {
		return 0, nil, err
	}
	v := received(n.Emit.XNome)
	return v.size, v.lines, nil
}

// SituationTitle returns the title of the column of the tax situation of
// the proc.
func SituationTitle(proc []byte) (string, error) {
	n, err := parse(proc)
	if err != nil {
		return "", err
	}
	return n.situationTitle(), nil
}
