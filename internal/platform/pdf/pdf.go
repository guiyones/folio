// Package pdf is a minimal PDF 1.4 writer: A4 portrait pages, rectangles,
// lines and text in the standard Helvetica fonts, which are referenced and
// not embedded. It uses only the standard library.
//
// Callers work in points with the origin at the top left corner of the page
// and y growing downwards; the writer converts to PDF space.
package pdf

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Font is one of the standard Type1 fonts the writer supports.
type Font int

// Set of supported fonts.
const (
	Helvetica Font = iota
	HelveticaBold
)

// A4W and A4H are the width and height of an A4 portrait page, in points.
const A4W, A4H = 595.28, 841.89

// ErrNoPages is returned by Bytes when nothing was added to the document.
var ErrNoPages = errors.New("pdf: document has no pages")

// Object numbers of the fixed part of the file. Each page then takes two
// objects: the page itself and its content stream.
const (
	objCatalog = iota + 1
	objPages
	objHelvetica
	objHelveticaBold
	objFirstPage
)

// Doc is a PDF document being drawn. The zero value is an empty document,
// the same as the one New returns.
type Doc struct {
	pages []*bytes.Buffer
	gray  float64
}

// New creates an empty document.
func New() *Doc {
	return &Doc{}
}

// AddPage starts a new A4 portrait page. The following drawing calls go to
// it, with the origin at the top left corner and y growing downwards. The
// gray level set by Gray carries over to the new page.
func (d *Doc) AddPage() {
	d.pages = append(d.pages, &bytes.Buffer{})

	// The graphics state starts over on every page, so the current color has
	// to be set again.
	if d.gray != 0 {
		d.writeGray()
	}
}

// Rect strokes the outline of a rectangle with a line of the given width. x
// and y are its top left corner.
func (d *Doc) Rect(x, y, w, h, line float64) {
	fmt.Fprintf(d.page(), "%s w %s %s %s %s re S\n", num(line), num(x), num(A4H-y-h), num(w), num(h))
}

// FillRect fills a rectangle with the current gray level, black by default.
// x and y are its top left corner.
func (d *Doc) FillRect(x, y, w, h float64) {
	fmt.Fprintf(d.page(), "%s %s %s %s re f\n", num(x), num(A4H-y-h), num(w), num(h))
}

// Line strokes a straight line of the given width between two points.
func (d *Doc) Line(x1, y1, x2, y2, line float64) {
	fmt.Fprintf(d.page(), "%s w %s %s m %s %s l S\n", num(line), num(x1), num(A4H-y1), num(x2), num(A4H-y2))
}

// Text draws s starting at x, with y as the baseline. Characters WinAnsi
// cannot represent are drawn as '?'.
func (d *Doc) Text(x, y float64, f Font, size float64, s string) {
	fmt.Fprintf(d.page(), "BT /%s %s Tf %s %s Td %s Tj ET\n", f.resource(), num(size), num(x), num(A4H-y), literal(toWinAnsi(s)))
}

// Gray sets the color of the text and fills that follow: 0 is black and 1 is
// white. Values outside that range are clamped. Strokes stay black.
func (d *Doc) Gray(level float64) {
	if math.IsNaN(level) {
		level = 0
	}
	d.gray = min(max(level, 0), 1)
	d.writeGray()
}

// TextWidth returns the width of s in points when drawn in the given font and
// size.
func TextWidth(f Font, size float64, s string) float64 {
	widths := f.widths()

	var total int
	for _, c := range toWinAnsi(s) {
		total += int(widths[c-firstChar])
	}

	return float64(total) * size / 1000
}

// Wrap breaks s into lines no wider than width, in points. It breaks on
// white space, so runs of spaces and line breaks collapse into one break; a
// word wider than the whole line is cut into pieces. A piece always has at
// least one character, even when width is smaller than that character, so a
// zero or negative width gives one character per line.
func Wrap(f Font, size float64, s string, width float64) []string {
	var lines []string
	var line string

	for _, word := range strings.Fields(s) {
		// The word != "" check matters when width is zero or negative: the
		// empty rest of a word would still be "wider" than the line.
		for word != "" && TextWidth(f, size, word) > width {
			// The word does not fit a line by itself: close the current
			// line and fill whole lines with pieces of the word.
			if line != "" {
				lines = append(lines, line)
				line = ""
			}

			n := fit(f, size, word, width)
			lines = append(lines, word[:n])
			word = word[n:]
		}

		switch {
		case word == "":
		case line == "":
			line = word
		case TextWidth(f, size, line+" "+word) <= width:
			line += " " + word
		default:
			lines = append(lines, line)
			line = word
		}
	}

	if line != "" {
		lines = append(lines, line)
	}

	return lines
}

// Bytes returns the finished PDF file.
func (d *Doc) Bytes() ([]byte, error) {
	if len(d.pages) == 0 {
		return nil, ErrNoPages
	}

	var out bytes.Buffer
	offsets := make([]int, 0, objFirstPage-1+2*len(d.pages))

	// obj writes one indirect object and records where it starts, for the
	// cross-reference table. Objects must be written in number order.
	obj := func(body string) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}

	// The second line is a comment with bytes over 127, the conventional way
	// to tell tools the file is binary.
	out.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")

	kids := make([]string, len(d.pages))
	for i := range d.pages {
		kids[i] = fmt.Sprintf("%d 0 R", objFirstPage+2*i)
	}

	obj(fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", objPages))
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(d.pages)))
	obj(fontObject(Helvetica))
	obj(fontObject(HelveticaBold))

	for i, page := range d.pages {
		content, err := deflate(page.Bytes())
		if err != nil {
			return nil, fmt.Errorf("deflate: page[%d]: %w", i+1, err)
		}

		pageObj := objFirstPage + 2*i

		obj(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %s %s] /Resources << /Font << /%s %d 0 R /%s %d 0 R >> >> /Contents %d 0 R >>",
			objPages, num(A4W), num(A4H),
			Helvetica.resource(), objHelvetica, HelveticaBold.resource(), objHelveticaBold,
			pageObj+1))
		obj(fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", len(content), content))
	}

	// Every xref entry is exactly 20 bytes long.
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, objCatalog, xref)

	return out.Bytes(), nil
}

// =============================================================================

// page returns the content of the current page, opening the first one when
// the caller draws before calling AddPage.
func (d *Doc) page() *bytes.Buffer {
	if len(d.pages) == 0 {
		d.AddPage()
	}
	return d.pages[len(d.pages)-1]
}

// writeGray sets the non-stroking color of the current page.
func (d *Doc) writeGray() {
	fmt.Fprintf(d.page(), "%s g\n", num(d.gray))
}

// resource is the name the font has in the page resources.
func (f Font) resource() string {
	if f == HelveticaBold {
		return "F2"
	}
	return "F1"
}

// baseFont is the PostScript name of the font.
func (f Font) baseFont() string {
	if f == HelveticaBold {
		return "Helvetica-Bold"
	}
	return "Helvetica"
}

// widths returns the width table of the font. An unknown font falls back to
// Helvetica, the same way resource and baseFont do.
func (f Font) widths() *[224]uint16 {
	if f == HelveticaBold {
		return &helveticaBoldWidths
	}
	return &helveticaWidths
}

// fontObject is the dictionary of a standard, not embedded, Type1 font.
func fontObject(f Font) string {
	return fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont /%s /Encoding /WinAnsiEncoding >>", f.baseFont())
}

// fit returns how many bytes of word fit in width, always at least one
// character so that Wrap makes progress.
func fit(f Font, fontSize float64, word string, width float64) int {
	var n int
	for n < len(word) {
		// The size comes from the decoder and not from the rune: an invalid
		// byte decodes to RuneError, which is one byte in the input but three
		// when encoded again.
		_, size := utf8.DecodeRuneInString(word[n:])
		if n > 0 && TextWidth(f, fontSize, word[:n+size]) > width {
			break
		}
		n += size
	}
	return n
}

// num formats a number for a content stream: two decimals, without trailing
// zeros and never in exponent notation, which PDF does not accept.
func num(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}

	s := strconv.FormatFloat(v, 'f', 2, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-" || s == "-0" {
		return "0"
	}
	return s
}

// literal writes WinAnsi bytes as a PDF literal string. Parentheses and the
// backslash are escaped, and bytes over 127 go as octal so the content stream
// stays ASCII.
func literal(b []byte) string {
	var sb strings.Builder

	sb.WriteByte('(')
	for _, c := range b {
		switch {
		case c == '(' || c == ')' || c == '\\':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case c > 0x7E:
			fmt.Fprintf(&sb, "\\%03o", c)
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteByte(')')

	return sb.String()
}

// deflate compresses a content stream in the zlib format FlateDecode expects.
func deflate(b []byte) ([]byte, error) {
	var out bytes.Buffer

	zw := zlib.NewWriter(&out)
	if _, err := zw.Write(b); err != nil {
		return nil, fmt.Errorf("write: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("close: %w", err)
	}

	return out.Bytes(), nil
}
