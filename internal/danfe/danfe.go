// Package danfe draws the DANFE, the printed companion of an NF-e, as a PDF:
// A4 portrait, with the blocks in the order of the MOC (Anexo II) and the
// access key as a CODE-128C barcode.
package danfe

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/guiyones/folio/internal/platform/barcode"
	"github.com/guiyones/folio/internal/platform/pdf"
)

// Mark is what is stamped over the products of the DANFE besides the mark
// of homologação, which comes from the note itself.
type Mark int

// Set of marks.
const (
	NoMark Mark = iota
	Cancelled
)

// Page geometry, in points. The origin is the top left corner.
const (
	mm     = 72 / 25.4
	margin = 5 * mm
	left   = margin
	right  = pdf.A4W - margin
	width  = right - left
	bottom = pdf.A4H - margin
)

// Line widths.
const (
	stroke = 0.5
	hair   = 0.2
)

// Heights of the pieces every block is made of.
const (
	fieldH = 20.0 // a box with a label and a value
	titleH = 9.0  // the name of a block, above its boxes
)

// Heights of the blocks. The ones above the products add up to where the
// table starts, which the split of the items in sheets needs before
// anything is drawn.
const (
	stubH    = 2*fieldH + 10 // the canhoto and the tear line under it
	headerH  = 92.0
	natureH  = 2 * fieldH // natureza/protocolo and IE/CNPJ
	destH    = titleH + 3*fieldH
	taxH     = titleH + 2*fieldH
	carrierH = titleH + 3*fieldH

	extraMinH = titleH + 70.0  // dados adicionais with little text
	extraMaxH = titleH + 300.0 // and with the most the first sheet shows

	// The text the first sheet has no room for goes on in a block of its
	// own: moreH tells its height. On a sheet it shares with the products,
	// the table keeps minItemsH for the items, so the marks stay readable.
	morePad   = 6.0
	minItemsH = 60.0

	firstTableTop = margin + stubH + headerH + natureH + destH + taxH + carrierH + titleH
	nextTableTop  = margin + headerH + titleH
)

// Text sizes.
const (
	labelSize = 5.0
	valueSize = 8.0
	minSize   = 5.5 // a value that does not fit shrinks down to this,
	tinySize  = 4.0 // and down to this, the smallest still legible, before it breaks
	pairSize  = 5.0 // the largest size two lines fit under the label of a box
	itemSize  = 6.0
	itemLine  = 7.0 // distance between the lines of one item
	itemPad   = 3.0
	tableHead = 11.0
	extraSize = 6.5
	extraLine = 7.5
	markSize  = 44.0
	markGray  = 0.85
)

// Widths of the columns of the header.
const (
	emitterW = 230.0
	danfeW   = 100.0
	stubNFeW = 110.0
)

// module is the width of the narrowest bar of the barcode: 0.72 pt is
// 0.254 mm, the smallest the MOC accepts. The 277 modules of a key take
// 199 pt and leave more than the 10 modules of quiet zone on each side.
const (
	module = 0.72
	barH   = 28.0
)

const (
	markHomologation = "SEM VALOR FISCAL"
	markCancelled    = "CANCELADA"
)

type align int

const (
	alignLeft align = iota
	alignCenter
	alignRight
)

// column is one column of the products table. The one with width 0 takes
// what the others leave. The code is wide enough for the 14 digits of a
// barcode number in one line.
type column struct {
	title string
	w     float64
	align align
}

var columns = [...]column{
	{"CÓDIGO", 52, alignLeft},
	{"DESCRIÇÃO", 0, alignLeft},
	{"NCM/SH", 34, alignCenter},
	{"", 28, alignCenter}, // titled by the regime of the emitter: situationTitle
	{"CFOP", 22, alignCenter},
	{"UN", 22, alignCenter},
	{"QTD", 36, alignRight},
	{"V.UNIT", 40, alignRight},
	{"V.TOTAL", 40, alignRight},
	{"BC ICMS", 36, alignRight},
	{"V.ICMS", 32, alignRight},
	{"V.IPI", 28, alignRight},
	{"%ICMS", 24, alignRight},
	{"%IPI", 22, alignRight},
}

// Columns the table treats apart: the text of the code and of the
// description breaks in lines instead of shrinking, and the title of the
// tax situation depends on the note.
const (
	colCode      = 0
	colDesc      = 1
	colSituation = 3
)

// itemRow is one item ready to draw: the text of each column and the
// height it takes.
type itemRow struct {
	cells [len(columns)]fitted
	h     float64
}

// sheet is what one sheet shows under its header: the products table with
// its items, the lines of the dados adicionais that did not fit the first
// sheet, or both.
type sheet struct {
	rows  []itemRow
	table bool
	more  []string
}

// renderer draws one DANFE.
type renderer struct {
	doc   *pdf.Doc
	n     note
	bars  []bool
	marks []string
	colW  [len(columns)]float64
}

// Render draws the DANFE of the nfeProc of an authorized note and returns
// the PDF. A note of homologação gets the mark SEM VALOR FISCAL, and
// Cancelled adds CANCELADA. A proc that is not of an authorized note
// returns ErrNotAuthorized.
func Render(proc []byte, mark Mark) ([]byte, error) {
	n, err := parse(proc)
	if err != nil {
		return nil, fmt.Errorf("danfe: %w", err)
	}
	r, err := newRenderer(n, mark)
	if err != nil {
		return nil, fmt.Errorf("danfe: %w", err)
	}

	// The sheets are split before anything is drawn, because every header
	// prints the total of sheets.
	extra, extraH, sheets := r.sheets()

	for i, s := range sheets {
		r.doc.AddPage()

		y := margin
		if i == 0 {
			y = r.stub(y)
		}
		y = r.header(y, i+1, len(sheets))

		tableBottom := bottom
		if i == 0 {
			y = r.nature(y)
			y = r.recipient(y)
			y = r.taxes(y)
			y = r.carrier(y)

			tableBottom = bottom - extraH
			r.extraBlock(tableBottom, extraH, extra)
		}

		if !s.table {
			// The marks go first, so the text is drawn over them.
			r.mark(y, bottom-y)
			r.more(y, s.more)
			continue
		}
		if len(s.more) > 0 {
			tableBottom -= moreH(len(s.more))
			r.more(tableBottom, s.more)
		}
		r.table(y, tableBottom, s.rows)
	}

	out, err := r.doc.Bytes()
	if err != nil {
		return nil, fmt.Errorf("danfe: %w", err)
	}
	return out, nil
}

// newRenderer prepares what does not depend on the sheet: the bars of the
// key, the marks and the widths of the columns.
func newRenderer(n note, mark Mark) (renderer, error) {
	bars, err := barcode.Code128C(n.key)
	if err != nil {
		return renderer{}, err
	}

	r := renderer{doc: pdf.New(), n: n, bars: bars}
	if mark == Cancelled {
		r.marks = append(r.marks, markCancelled)
	}
	if n.Ide.TpAmb == homologation {
		r.marks = append(r.marks, markHomologation)
	}

	var colW [len(columns)]float64
	for i, c := range columns {
		colW[i] = c.w
	}
	copy(r.colW[:], flexWidths(width, colW[:]...))

	return r, nil
}

// sheets decides what goes on each sheet. It returns the lines of the dados
// adicionais of the first sheet with the height of their block, and the
// sheets.
func (r *renderer) sheets() (extra []string, extraH float64, sheets []sheet) {
	extra, extraH, rest := r.extra()
	more := pdf.Wrap(pdf.Helvetica, extraSize, rest, width-6)

	first := bottom - extraH - firstTableTop - tableHead
	next := bottom - nextTableTop - tableHead
	return extra, extraH, paginate(r.rows(), first, next, more)
}

// paginate spreads over the sheets the items and more, the lines of the
// dados adicionais that did not fit the first sheet: first and next are the
// heights split takes. The lines start under the items of the last sheet,
// in the room they leave, unless that is the first sheet, which already
// has its block; the lines that are left take sheets of their own.
func paginate(rows []itemRow, first, next float64, more []string) []sheet {
	var sheets []sheet
	for _, rows := range split(rows, first, next) {
		sheets = append(sheets, sheet{rows: rows, table: true})
	}

	if last := len(sheets) - 1; last > 0 && len(more) > 0 {
		var used float64
		for _, row := range sheets[last].rows {
			used += row.h
		}
		n := min(moreLines(next-max(used, minItemsH)-titleH), len(more))
		sheets[last].more, more = more[:n:n], more[n:]
	}

	// A sheet without the table has, for the lines, also the room of the
	// column headers. It always takes a line, so the loop ends.
	perSheet := max(moreLines(next+tableHead), 1)
	for len(more) > 0 {
		n := min(perSheet, len(more))
		sheets = append(sheets, sheet{more: more[:n:n]})
		more = more[n:]
	}

	return sheets
}

// moreLines is how many lines of the continuation of the dados adicionais
// fit a box h tall, and moreH the height of the block, with its title, that
// has n lines.
func moreLines(h float64) int {
	return max(int(math.Floor((h-morePad)/extraLine)), 0)
}

func moreH(n int) float64 {
	return titleH + morePad + float64(n)*extraLine
}

// split spreads the items over the sheets: first is the height the table
// has for items on the first sheet and next on the others. There is always
// a first sheet, even when no item fits it. An item taller than a whole
// sheet goes alone on one, so the split always ends.
func split(rows []itemRow, first, next float64) [][]itemRow {
	sheets := [][]itemRow{nil}
	room := first

	for _, row := range rows {
		last := len(sheets) - 1
		if row.h > room && (last == 0 || len(sheets[last]) > 0) {
			sheets = append(sheets, nil)
			last++
			room = next
		}
		sheets[last] = append(sheets[last], row)
		room -= row.h
	}

	return sheets
}

// =============================================================================
// Blocks, in the order they appear. Each takes the y of its top and returns
// the y where the next one starts.

// stub draws the canhoto, the receipt the carrier brings back signed, and
// the line where it is torn off.
func (r *renderer) stub(y float64) float64 {
	boxW := width - stubNFeW

	r.doc.Rect(left, y, boxW, fieldH, stroke)
	v := received(r.n.Emit.XNome)
	for i, line := range v.lines {
		r.doc.Text(left+3, y+8+(v.size+1)*float64(i), pdf.Helvetica, v.size, line)
	}
	r.row(left, y+fieldH, boxW,
		cell{w: 110, label: "DATA DE RECEBIMENTO"},
		cell{label: "IDENTIFICAÇÃO E ASSINATURA DO RECEBEDOR"},
	)

	x := left + boxW
	r.doc.Rect(x, y, stubNFeW, 2*fieldH, stroke)
	r.text(x, y+13, stubNFeW, pdf.HelveticaBold, 10, "NF-e", alignCenter)
	r.text(x, y+25, stubNFeW, pdf.HelveticaBold, 8, "Nº "+noteNumber(r.n.Ide.NNF), alignCenter)
	r.text(x, y+35, stubNFeW, pdf.HelveticaBold, 8, "SÉRIE "+series(r.n.Ide.Serie), alignCenter)

	// The writer has no dashed line: the tear line is made of short ones.
	const dash, gap = 3.0, 2.0
	tear := y + 2*fieldH + 5
	for x := left; x < right; x += dash + gap {
		r.doc.Line(x, tear, min(x+dash, right), tear, hair)
	}

	return y + stubH
}

// received is the sentence of the canhoto, which names the emitter. It
// shrinks to stay in one line, and only breaks when not even the smallest
// size holds it.
func received(emitter string) fitted {
	s := "RECEBEMOS DE " + strings.ToUpper(emitter) +
		" OS PRODUTOS E/OU SERVIÇOS CONSTANTES DA NOTA FISCAL ELETRÔNICA INDICADA AO LADO"
	return fitValue(pdf.Helvetica, 6, s, width-stubNFeW-6, 1, 6)
}

// header draws the block every sheet starts with: the emitter, the DANFE
// box with the number and the sheet count, and the barcode with the key.
func (r *renderer) header(y float64, sheet, sheets int) float64 {
	n := r.n

	// Emitter.
	r.doc.Rect(left, y, emitterW, headerH, stroke)
	r.text(left, y+7, emitterW, pdf.Helvetica, labelSize, "IDENTIFICAÇÃO DO EMITENTE", alignCenter)
	ty := y + 24
	for _, line := range firstLines(pdf.Wrap(pdf.HelveticaBold, 10, n.Emit.XNome, emitterW-10), 2) {
		r.text(left, ty, emitterW, pdf.HelveticaBold, 10, line, alignCenter)
		ty += 11
	}
	// ty is now the baseline the last line of the name would have had: each
	// line of the address goes its own size, and a little more, under it.
	ty -= 5.5
	a := n.Emit.Ender
	lines := []string{
		join(" - ", a.street(), a.XBairro),
		join(" - ", a.XMun, a.UF, prefixed("CEP ", cep(a.CEP))),
		prefixed("Fone: ", phone(a.Fone)),
	}
	for _, line := range lines {
		// The address breaks in lines when it is long: there is room under it.
		v := fitValue(pdf.Helvetica, 7, line, emitterW-8, 2, 7)
		for _, l := range v.lines {
			ty += v.size + 1.5
			r.text(left+4, ty, emitterW-8, pdf.Helvetica, v.size, l, alignCenter)
		}
	}

	// DANFE box.
	x := left + emitterW
	r.doc.Rect(x, y, danfeW, headerH, stroke)
	r.text(x, y+15, danfeW, pdf.HelveticaBold, 13, "DANFE", alignCenter)
	r.text(x, y+24, danfeW, pdf.Helvetica, 6, "Documento Auxiliar da", alignCenter)
	r.text(x, y+31, danfeW, pdf.Helvetica, 6, "Nota Fiscal Eletrônica", alignCenter)
	r.doc.Text(x+10, y+44, pdf.Helvetica, 6.5, "0 - ENTRADA")
	r.doc.Text(x+10, y+53, pdf.Helvetica, 6.5, "1 - SAÍDA")
	r.doc.Rect(x+70, y+38, 16, 18, stroke)
	r.text(x+70, y+51, 16, pdf.HelveticaBold, 11, n.Ide.TpNF, alignCenter)
	r.text(x, y+67, danfeW, pdf.HelveticaBold, 8.5, "Nº "+noteNumber(n.Ide.NNF), alignCenter)
	r.text(x, y+77, danfeW, pdf.HelveticaBold, 8.5, "SÉRIE "+series(n.Ide.Serie), alignCenter)
	r.text(x, y+87, danfeW, pdf.HelveticaBold, 8, fmt.Sprintf("FOLHA %d/%d", sheet, sheets), alignCenter)

	// Barcode, key and where to check the note.
	x += danfeW
	w := right - x
	const barcodeH = 40.0
	r.doc.Rect(x, y, w, barcodeH, stroke)
	r.barcode(x+(w-module*float64(len(r.bars)))/2, y+(barcodeH-barH)/2)

	r.row(x, y+barcodeH, w, cell{label: "CHAVE DE ACESSO", value: spacedKey(n.key), align: alignCenter, bold: true})

	iy := y + barcodeH + fieldH
	r.doc.Rect(x, iy, w, headerH-barcodeH-fieldH, stroke)
	r.text(x, iy+13, w, pdf.Helvetica, 7, "Consulta de autenticidade no portal nacional da NF-e", alignCenter)
	r.text(x, iy+22, w, pdf.Helvetica, 7, "www.nfe.fazenda.gov.br/portal ou no site da Sefaz Autorizadora", alignCenter)

	return y + headerH
}

// barcode draws the bars of the access key with their left top corner at
// x, y. Neighbouring modules are drawn as one rectangle, so no seam shows
// between them.
func (r *renderer) barcode(x, y float64) {
	// Fills use the current gray, and a reader needs the bars black.
	r.doc.Gray(0)

	for i := 0; i < len(r.bars); {
		if !r.bars[i] {
			i++
			continue
		}
		start := i
		for i < len(r.bars) && r.bars[i] {
			i++
		}
		r.doc.FillRect(x+module*float64(start), y, module*float64(i-start), barH)
	}
}

// nature draws the two rows under the header: what the operation is and
// its protocol, then the state registrations and the CNPJ of the emitter.
func (r *renderer) nature(y float64) float64 {
	n := r.n

	y = r.row(left, y, width,
		cell{w: emitterW + danfeW, label: "NATUREZA DA OPERAÇÃO", value: n.Ide.NatOp},
		cell{label: "PROTOCOLO DE AUTORIZAÇÃO DE USO", value: join(" - ", n.protocol, n.received), align: alignCenter},
	)
	return r.row(left, y, width,
		cell{w: 190, label: "INSCRIÇÃO ESTADUAL", value: n.Emit.IE},
		cell{w: 190, label: "INSCRIÇÃO ESTADUAL DO SUBST. TRIBUTÁRIO", value: n.Emit.IEST},
		cell{label: "CNPJ", value: n.Emit.taxID()},
	)
}

func (r *renderer) recipient(y float64) float64 {
	n := r.n
	d, a := n.Dest, n.Dest.Ender

	y = r.title(y, "DESTINATÁRIO / REMETENTE")
	y = r.row(left, y, width,
		cell{label: "NOME / RAZÃO SOCIAL", value: d.XNome},
		cell{w: 120, label: "CNPJ / CPF", value: d.taxID()},
		cell{w: 80, label: "DATA DA EMISSÃO", value: date(n.Ide.DhEmi), align: alignCenter},
	)
	y = r.row(left, y, width,
		cell{label: "ENDEREÇO", value: a.street(), lines: 2},
		cell{w: 140, label: "BAIRRO / DISTRITO", value: a.XBairro, lines: 2},
		cell{w: 70, label: "CEP", value: cep(a.CEP)},
		cell{w: 80, label: "DATA DA SAÍDA / ENTRADA", value: date(n.Ide.DhSaiEnt), align: alignCenter},
	)
	return r.row(left, y, width,
		cell{label: "MUNICÍPIO", value: a.XMun},
		cell{w: 26, label: "UF", value: a.UF, align: alignCenter},
		cell{w: 100, label: "FONE / FAX", value: phone(a.Fone)},
		cell{w: 120, label: "INSCRIÇÃO ESTADUAL", value: d.IE},
		cell{w: 80, label: "HORA DA SAÍDA / ENTRADA", value: hour(n.Ide.DhSaiEnt), align: alignCenter},
	)
}

func (r *renderer) taxes(y float64) float64 {
	t := r.n.Total
	money := func(w float64, label, value string) cell {
		return cell{w: w, label: label, value: orZero(value), align: alignRight}
	}

	y = r.title(y, "CÁLCULO DO IMPOSTO")
	w := width / 5
	y = r.row(left, y, width,
		money(w, "BASE DE CÁLCULO DO ICMS", t.VBC),
		money(w, "VALOR DO ICMS", t.VICMS),
		money(w, "BASE DE CÁLCULO DO ICMS S.T.", t.VBCST),
		money(w, "VALOR DO ICMS SUBSTITUIÇÃO", t.VST),
		money(0, "VALOR TOTAL DOS PRODUTOS", t.VProd),
	)
	w = width / 6
	total := money(0, "VALOR TOTAL DA NOTA", t.VNF)
	total.bold = true
	return r.row(left, y, width,
		money(w, "VALOR DO FRETE", t.VFrete),
		money(w, "VALOR DO SEGURO", t.VSeg),
		money(w, "DESCONTO", t.VDesc),
		money(w, "OUTRAS DESPESAS", t.VOutro),
		money(w, "VALOR TOTAL DO IPI", t.VIPI),
		total,
	)
}

// carrier draws who carries the goods and the volumes. A note with more
// than one group of volumes shows the first.
func (r *renderer) carrier(y float64) float64 {
	t := r.n.Transp
	c, v := t.Carrier, t.Vehicle

	var qty, kind, brand, numbers, gross, net string
	if len(t.Vol) > 0 {
		vol := t.Vol[0]
		qty, kind, brand, numbers = vol.QVol, vol.Esp, vol.Marca, vol.NVol
		gross, net = number(vol.PesoB), number(vol.PesoL)
	}

	y = r.title(y, "TRANSPORTADOR / VOLUMES TRANSPORTADOS")
	y = r.row(left, y, width,
		cell{label: "NOME / RAZÃO SOCIAL", value: c.XNome},
		cell{w: 110, label: "FRETE POR CONTA", value: freight(t.ModFrete)},
		cell{w: 60, label: "CÓDIGO ANTT", value: v.RNTC},
		cell{w: 60, label: "PLACA DO VEÍCULO", value: v.Placa, align: alignCenter},
		cell{w: 26, label: "UF", value: v.UF, align: alignCenter},
		cell{w: 100, label: "CNPJ / CPF", value: c.taxID()},
	)
	y = r.row(left, y, width,
		cell{label: "ENDEREÇO", value: c.XEnder},
		cell{w: 150, label: "MUNICÍPIO", value: c.XMun},
		cell{w: 26, label: "UF", value: c.UF, align: alignCenter},
		cell{w: 100, label: "INSCRIÇÃO ESTADUAL", value: c.IE},
	)
	return r.row(left, y, width,
		cell{w: 60, label: "QUANTIDADE", value: qty, align: alignRight},
		cell{w: 100, label: "ESPÉCIE", value: kind},
		cell{w: 100, label: "MARCA", value: brand},
		cell{label: "NUMERAÇÃO", value: numbers},
		cell{w: 90, label: "PESO BRUTO", value: gross, align: alignRight},
		cell{w: 90, label: "PESO LÍQUIDO", value: net, align: alignRight},
	)
}

// rows prepares the items: the code and the description break in lines
// inside their columns, the other values shrink and only then break, and
// the row grows with the lines.
func (r *renderer) rows() []itemRow {
	rows := make([]itemRow, len(r.n.Det))

	for i, d := range r.n.Det {
		p := d.Prod

		// The situation is printed as the layout builds it: the origin of
		// the goods, then the CSOSN (or the CST of the normal regime). The
		// title of the column says which: situationTitle.
		var situation, vBC, vICMS, pICMS string
		if g := d.Imposto.ICMS.Groups; len(g) > 0 {
			situation = g[0].Orig + g[0].CSOSN + g[0].CST
			vBC, vICMS, pICMS = g[0].VBC, g[0].VICMS, g[0].PICMS
		}

		values := [len(columns)]string{
			p.CProd, p.XProd, p.NCM, situation, p.CFOP, p.UCom,
			number(p.QCom), number(p.VUnCom), number(p.VProd),
			orZero(vBC), orZero(vICMS), orZero(d.Imposto.IPI.VIPI), orZero(pICMS), orZero(d.Imposto.IPI.PIPI),
		}

		lines := 1
		for c, v := range values {
			w := r.colW[c] - 4
			if c == colCode || c == colDesc {
				rows[i].cells[c] = fitted{size: itemSize, lines: pdf.Wrap(pdf.Helvetica, itemSize, v, w)}
			} else {
				rows[i].cells[c] = fitValue(pdf.Helvetica, itemSize, v, w, 1, itemSize)
			}
			lines = max(lines, len(rows[i].cells[c].lines))
		}
		rows[i].h = float64(lines)*itemLine + itemPad
	}

	return rows
}

// table draws the products block of one sheet between top and bottom: the
// title, the column headers and the items that were split to this sheet.
func (r *renderer) table(top, bottom float64, rows []itemRow) {
	y := r.title(top, "DADOS DOS PRODUTOS / SERVIÇOS")
	h := bottom - y

	// The marks go first, so the text of the items is drawn over them.
	r.mark(y+tableHead, h-tableHead)

	r.doc.Rect(left, y, width, h, stroke)
	r.doc.Line(left, y+tableHead, right, y+tableHead, stroke)

	x := left
	for i, c := range columns {
		if i > 0 {
			r.doc.Line(x, y, x, bottom, stroke)
		}
		title := c.title
		if i == colSituation {
			title = r.n.situationTitle()
		}
		r.text(x, y+7.5, r.colW[i], pdf.HelveticaBold, labelSize, title, alignCenter)
		x += r.colW[i]
	}

	y += tableHead
	for i, row := range rows {
		if i > 0 {
			r.doc.Line(left, y, right, y, hair)
		}

		x := left
		for c, v := range row.cells {
			for l, line := range v.lines {
				r.text(x+2, y+itemLine+0.5+itemLine*float64(l), r.colW[c]-4, pdf.Helvetica, v.size, line, columns[c].align)
			}
			x += r.colW[c]
		}
		y += row.h
	}
}

// mark stamps the marks of the note in light gray, in the middle of the
// area that starts at y and is h tall. The writer has no rotated text, so
// they go straight instead of on the diagonal.
func (r *renderer) mark(y, h float64) {
	if len(r.marks) == 0 || h <= 0 {
		return
	}

	// The marks shrink to fit an area left short by long dados adicionais.
	size := min(markSize, h/(1.4*float64(len(r.marks))))
	lineH := 1.4 * size
	first := y + (h-lineH*float64(len(r.marks)))/2 + size

	r.doc.Gray(markGray)
	for i, m := range r.marks {
		r.text(left, first+lineH*float64(i), width, pdf.HelveticaBold, size, m, alignCenter)
	}
	r.doc.Gray(0)
}

// extra breaks the dados adicionais in lines and returns the ones the
// first sheet shows, the height of their block, which grows with the text
// up to extraMaxH, and the text that is left for the next sheets. What is
// for the tax office (infAdFisco) comes first, in the same box: the one
// reserved to it stays blank for the tax office itself to fill.
func (r *renderer) extra() (lines []string, h float64, rest string) {
	fisco := prefixed("Fisco: ", strings.TrimSpace(r.n.InfAdic.InfAdFisco))
	cpl := r.n.InfAdic.InfCpl

	w, _ := extraWidths()
	lines = pdf.Wrap(pdf.Helvetica, extraSize, fisco, w-6)
	lines = append(lines, pdf.Wrap(pdf.Helvetica, extraSize, cpl, w-6)...)

	const labelH = 12.0
	if maxLines := int(math.Floor((extraMaxH - titleH - labelH) / extraLine)); len(lines) > maxLines {
		lines = lines[:maxLines]
		rest = after(fisco+" "+cpl, lines)
	}

	h = titleH + labelH + float64(len(lines))*extraLine
	return lines, max(h, extraMinH), rest
}

// after returns what s has past lines, which are the first lines Wrap made
// of it. Wrap changes nothing but the white space, so the other characters
// are counted to find where the lines end.
func after(s string, lines []string) string {
	var n int
	for _, line := range lines {
		for _, c := range line {
			if !unicode.IsSpace(c) {
				n++
			}
		}
	}

	for i, c := range s {
		if unicode.IsSpace(c) {
			continue
		}
		if n == 0 {
			return strings.TrimSpace(s[i:])
		}
		n--
	}
	return ""
}

// extraWidths are the widths of the two boxes of the dados adicionais.
func extraWidths() (cpl, fisco float64) {
	cpl = width * 0.65
	return cpl, width - cpl
}

// extraBlock draws the dados adicionais, which end at the bottom margin of
// the first sheet. The box reserved to the tax office is always blank.
func (r *renderer) extraBlock(y, h float64, lines []string) {
	y = r.title(y, "DADOS ADICIONAIS")
	h -= titleH

	cplW, fiscoW := extraWidths()
	r.doc.Rect(left, y, cplW, h, stroke)
	r.doc.Text(left+1.5, y+6, pdf.Helvetica, labelSize, "INFORMAÇÕES COMPLEMENTARES")
	for i, line := range lines {
		r.doc.Text(left+3, y+16+extraLine*float64(i), pdf.Helvetica, extraSize, line)
	}

	r.doc.Rect(left+cplW, y, fiscoW, h, stroke)
	r.doc.Text(left+cplW+1.5, y+6, pdf.Helvetica, labelSize, "RESERVADO AO FISCO")
}

// more draws, from y down, the block with the lines of the dados
// adicionais that did not fit the first sheet.
func (r *renderer) more(y float64, lines []string) {
	y = r.title(y, "DADOS ADICIONAIS (CONTINUAÇÃO)")

	r.doc.Rect(left, y, width, moreH(len(lines))-titleH, stroke)
	for i, line := range lines {
		r.doc.Text(left+3, y+6.5+extraLine*float64(i), pdf.Helvetica, extraSize, line)
	}
}

// =============================================================================
// Pieces the blocks are made of.

// cell is one box of a row: a small label on top and the value under it.
// The cell with width 0 takes what the others leave of the row. A value
// that does not fit shrinks; lines is in how many lines it may break before
// it shrinks to the smallest size, one when not set.
type cell struct {
	w     float64
	label string
	value string
	align align
	bold  bool
	lines int
}

// row draws the cells side by side from x, y, filling the width w, and
// returns the y under them.
func (r *renderer) row(x, y, w float64, cells ...cell) float64 {
	widths := make([]float64, len(cells))
	for i, c := range cells {
		widths[i] = c.w
	}
	widths = flexWidths(w, widths...)

	for i, c := range cells {
		cw := widths[i]
		font := pdf.Helvetica
		if c.bold {
			font = pdf.HelveticaBold
		}

		r.doc.Rect(x, y, cw, fieldH, stroke)
		r.doc.Text(x+1.5, y+6, pdf.Helvetica, labelSize, c.label)

		// One line sits where it always did; more lines end a little lower
		// and climb towards the label.
		v := fitValue(font, valueSize, c.value, cw-6, max(c.lines, 1), pairSize)
		base := y + fieldH - 4
		if len(v.lines) > 1 {
			base = y + fieldH - 2 - (v.size+0.5)*float64(len(v.lines)-1)
		}
		for l, line := range v.lines {
			r.text(x+3, base+(v.size+0.5)*float64(l), cw-6, font, v.size, line, c.align)
		}
		x += cw
	}

	return y + fieldH
}

// flexWidths returns the widths with each 0 replaced by what the others
// leave of total, shared equally when more than one is 0.
func flexWidths(total float64, widths ...float64) []float64 {
	var flexible int
	for _, w := range widths {
		total -= w
		if w == 0 {
			flexible++
		}
	}

	out := slices.Clone(widths)
	for i, w := range out {
		if w == 0 {
			out[i] = total / float64(flexible)
		}
	}
	return out
}

// title writes the name of a block and returns the y of its boxes.
func (r *renderer) title(y float64, s string) float64 {
	r.doc.Text(left, y+titleH-2.5, pdf.HelveticaBold, 6, s)
	return y + titleH
}

// text draws s on the baseline y, aligned inside the width w that starts
// at x.
func (r *renderer) text(x, y, w float64, f pdf.Font, size float64, s string, a align) {
	switch a {
	case alignCenter:
		x += (w - pdf.TextWidth(f, size, s)) / 2
	case alignRight:
		x += w - pdf.TextWidth(f, size, s)
	}
	r.doc.Text(x, y, f, size, s)
}

// fitted is a value ready to draw: the size it shrank to and its lines.
type fitted struct {
	size  float64
	lines []string
}

// fitValue decides how the value s is written in the width w, without ever
// losing a part of it. In order of preference: one line, shrinking from
// size down to minSize; up to lines lines, from linesSize down to tinySize;
// one line down to tinySize; and at last as many lines of tinySize as it
// takes.
func fitValue(f pdf.Font, size float64, s string, w float64, lines int, linesSize float64) fitted {
	s = strings.TrimSpace(s)
	if s == "" {
		return fitted{size: size}
	}

	const step = 0.5
	oneLine := func(from, to float64) (fitted, bool) {
		for sz := from; sz >= to; sz -= step {
			if pdf.TextWidth(f, sz, s) <= w {
				return fitted{size: sz, lines: []string{s}}, true
			}
		}
		return fitted{}, false
	}

	if v, ok := oneLine(size, min(size, minSize)); ok {
		return v
	}
	if lines > 1 {
		for sz := min(size, linesSize); sz >= tinySize; sz -= step {
			if broken := pdf.Wrap(f, sz, s, w); len(broken) <= lines {
				return fitted{size: sz, lines: broken}
			}
		}
	}
	if v, ok := oneLine(min(size, minSize)-step, tinySize); ok {
		return v
	}
	return fitted{size: tinySize, lines: pdf.Wrap(f, tinySize, s, w)}
}

// firstLines keeps at most n lines.
func firstLines(lines []string, n int) []string {
	return lines[:min(n, len(lines))]
}

// join joins the parts that are not empty with sep.
func join(sep string, parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}

// prefixed puts prefix before s, unless s is empty.
func prefixed(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}
