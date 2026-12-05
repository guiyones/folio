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

// Heights the tests of the split in sheets are written with.
const (
	ExtraLine = extraLine
	TitleH    = titleH
	TableHead = tableHead
	MorePad   = morePad
	MinItemsH = minItemsH
)

var After = after

// Sheet is what paginate put on one sheet: how many items, whether it has
// the products table, and how many lines of the continuation of the dados
// adicionais.
type Sheet struct {
	Items int
	Table bool
	More  int
}

func counted(sheets []sheet) []Sheet {
	out := make([]Sheet, len(sheets))
	for i, s := range sheets {
		out[i] = Sheet{Items: len(s.rows), Table: s.table, More: len(s.more)}
	}
	return out
}

// Paginate is paginate for items of the given heights and more lines of
// continuation.
func Paginate(heights []float64, first, next float64, more int) []Sheet {
	rows := make([]itemRow, len(heights))
	for i, h := range heights {
		rows[i].h = h
	}
	return counted(paginate(rows, first, next, make([]string, more)))
}

// Sheets returns the sheets the DANFE of the proc has.
func Sheets(proc []byte) ([]Sheet, error) {
	n, err := parse(proc)
	if err != nil {
		return nil, err
	}
	r, err := newRenderer(n, NoMark)
	if err != nil {
		return nil, err
	}
	_, _, sheets := r.sheets()
	return counted(sheets), nil
}

// How the DANFE writes what the XML carries.
var (
	Number     = number
	OrZero     = orZero
	Mask       = mask
	NoteNumber = noteNumber
	Freight    = freight
)

// TaxID is taxID of a party with the given CNPJ and CPF.
func TaxID(cnpj, cpf string) string {
	return party{CNPJ: cnpj, CPF: cpf}.taxID()
}

// Split is split for items of the given heights: it returns the heights
// each sheet got.
func Split(heights []float64, first, next float64) [][]float64 {
	rows := make([]itemRow, len(heights))
	for i, h := range heights {
		rows[i].h = h
	}

	var out [][]float64
	for _, sheet := range split(rows, first, next) {
		var hs []float64
		for _, row := range sheet {
			hs = append(hs, row.h)
		}
		out = append(out, hs)
	}
	return out
}
