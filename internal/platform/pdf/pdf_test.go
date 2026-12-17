package pdf_test

import (
	"bytes"
	"compress/zlib"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guiyones/folio/internal/platform/pdf"
)

// sampleDoc builds a two page document with accented text and every kind of
// drawing the package offers.
func sampleDoc(t *testing.T) []byte {
	t.Helper()

	d := pdf.New()
	d.AddPage()
	d.Rect(20, 20, 200, 60, 0.5)
	d.Line(20, 50, 220, 50, 1)
	d.Text(30, 40, pdf.HelveticaBold, 12, "Ação São Paulo — 1º")
	d.Gray(0.8)
	d.FillRect(20, 100, 200, 20)
	d.Gray(0)
	d.Text(30, 114, pdf.Helvetica, 9, "Preço: R$ 10,00 € “aspas”")
	d.AddPage()
	d.Text(30, 40, pdf.Helvetica, 10, "Segunda página")

	b, err := d.Bytes()
	if err != nil {
		t.Fatalf("bytes: %v", err)
	}
	return b
}

// writeTemp saves the document in the test's temporary directory.
func writeTemp(t *testing.T, b []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "doc.pdf")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	return path
}

// qpdfCheck runs qpdf --check and fails on any error or warning.
func qpdfCheck(t *testing.T, b []byte) string {
	t.Helper()

	if _, err := exec.LookPath("qpdf"); err != nil {
		t.Skip("qpdf not installed")
	}

	out, err := exec.Command("qpdf", "--check", writeTemp(t, b)).CombinedOutput()
	if err != nil {
		t.Fatalf("qpdf --check: %v\n%s", err, out)
	}
	if strings.Contains(strings.ToLower(string(out)), "warning") {
		t.Fatalf("qpdf --check reported warnings:\n%s", out)
	}
	return string(out)
}

func TestPDFQpdfCheck(t *testing.T) {
	t.Parallel()
	b := sampleDoc(t)

	if !bytes.HasPrefix(b, []byte("%PDF-1.4\n")) {
		t.Fatalf("header: got %q", b[:min(len(b), 12)])
	}
	for _, want := range []string{"/BaseFont /Helvetica ", "/BaseFont /Helvetica-Bold ", "/Encoding /WinAnsiEncoding", "/Filter /FlateDecode", "/Count 2"} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("document does not contain %q", want)
		}
	}

	qpdfCheck(t, b)

	out, err := exec.Command("qpdf", "--show-npages", writeTemp(t, b)).Output()
	if err != nil {
		t.Fatalf("qpdf --show-npages: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "2" {
		t.Fatalf("pages: got %s, want 2", got)
	}
}

func TestPDFTextExtract(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext not installed")
	}

	out, err := exec.Command("pdftotext", "-layout", writeTemp(t, sampleDoc(t)), "-").Output()
	if err != nil {
		t.Fatalf("pdftotext: %v", err)
	}

	for _, want := range []string{"Ação São Paulo — 1º", "R$ 10,00 € “aspas”", "Segunda página"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("extracted text does not contain %q:\n%s", want, out)
		}
	}
}

func TestTextWidth(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		font pdf.Font
		size float64
		s    string
		want float64
	}{
		{"helvetica-A", pdf.Helvetica, 10, "A", 6.67},
		{"bold-W", pdf.HelveticaBold, 10, "W", 9.44},
		{"empty", pdf.Helvetica, 10, "", 0},
		{"accented", pdf.Helvetica, 10, "ção", 5.00 + 5.56 + 5.56},
		{"unmapped-as-question", pdf.Helvetica, 10, "😀", 5.56},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pdf.TextWidth(tt.font, tt.size, tt.s)
			if math.Abs(got-tt.want) > 1e-9 {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWrap(t *testing.T) {
	t.Parallel()
	const width = 100

	words := make([]string, 30)
	for i := range words {
		words[i] = []string{"nota", "fiscal", "eletrônica", "de", "São", "Paulo"}[i%6]
	}
	text := strings.Join(words, " ")

	lines := pdf.Wrap(pdf.Helvetica, 10, text, width)
	if len(lines) < 2 {
		t.Fatalf("lines: got %d, want more than one", len(lines))
	}
	for i, line := range lines {
		if w := pdf.TextWidth(pdf.Helvetica, 10, line); w > width {
			t.Errorf("line %d %q is %v wide, over %d", i, line, w, width)
		}
	}
	if got := strings.Join(lines, " "); got != text {
		t.Fatalf("joined lines:\ngot  %q\nwant %q", got, text)
	}
}

func TestWrapLongWord(t *testing.T) {
	t.Parallel()
	const width = 50

	word := strings.Repeat("çW", 20)

	lines := pdf.Wrap(pdf.Helvetica, 10, "a "+word+" b", width)
	for i, line := range lines {
		if w := pdf.TextWidth(pdf.Helvetica, 10, line); w > width {
			t.Errorf("line %d %q is %v wide, over %d", i, line, w, width)
		}
	}
	if got := strings.ReplaceAll(strings.Join(lines, ""), " ", ""); got != "a"+word+"b" {
		t.Fatalf("joined lines: got %q", got)
	}
}

func TestWrapEmpty(t *testing.T) {
	t.Parallel()
	if lines := pdf.Wrap(pdf.Helvetica, 10, "   ", 100); len(lines) != 0 {
		t.Fatalf("got %q, want no lines", lines)
	}
}

func TestWinAnsi(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want []byte
	}{
		{"€", []byte{0x80}},
		{"ç", []byte{0xE7}},
		{"😀", []byte("?")},
		{"Az~", []byte("Az~")},
		{"\u00a0ÿ", []byte{0xA0, 0xFF}},
		{"‚ƒ„…†‡ˆ‰Š‹ŒŽ", []byte{0x82, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89, 0x8A, 0x8B, 0x8C, 0x8E}},
		{"‘’“”•–—˜™š›œžŸ", []byte{0x91, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9A, 0x9B, 0x9C, 0x9E, 0x9F}},
		{"a\tb\nc", []byte("a?b?c")},
		{"\u0081\u008d", []byte("??")},
		{"Ω\xff", []byte("??")},
	}

	for _, tt := range tests {
		if got := pdf.ToWinAnsi(tt.in); !bytes.Equal(got, tt.want) {
			t.Errorf("%q: got % X, want % X", tt.in, got, tt.want)
		}
	}
}

func TestEscape(t *testing.T) {
	t.Parallel()
	const text = `a(b)c\`

	d := pdf.New()
	d.AddPage()
	d.Text(30, 40, pdf.Helvetica, 10, text)
	d.Text(30, 60, pdf.Helvetica, 10, "depois")

	b, err := d.Bytes()
	if err != nil {
		t.Fatalf("bytes: %v", err)
	}
	qpdfCheck(t, b)

	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext not installed")
	}

	out, err := exec.Command("pdftotext", "-layout", writeTemp(t, b), "-").Output()
	if err != nil {
		t.Fatalf("pdftotext: %v", err)
	}
	for _, want := range []string{text, "depois"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("extracted text does not contain %q:\n%s", want, out)
		}
	}
}

func TestBytesWithoutPages(t *testing.T) {
	t.Parallel()
	if _, err := pdf.New().Bytes(); !errors.Is(err, pdf.ErrNoPages) {
		t.Fatalf("got %v, want %v", err, pdf.ErrNoPages)
	}
}

func TestDrawBeforeAddPage(t *testing.T) {
	t.Parallel()
	d := pdf.New()
	d.Text(30, 40, pdf.Helvetica, 10, "sem página")

	b, err := d.Bytes()
	if err != nil {
		t.Fatalf("bytes: %v", err)
	}
	if !bytes.Contains(b, []byte("/Count 1")) {
		t.Fatal("drawing before AddPage should open the first page")
	}
}

func TestBytesDeterministic(t *testing.T) {
	t.Parallel()
	if !bytes.Equal(sampleDoc(t), sampleDoc(t)) {
		t.Fatal("the same drawing produced different bytes")
	}
}

func TestWrapNonPositiveWidth(t *testing.T) {
	t.Parallel()
	for _, width := range []float64{0, -1} {
		lines := pdf.Wrap(pdf.Helvetica, 10, "abc de", width)

		// Nothing fits, so every character gets a line of its own.
		if got := strings.Join(lines, "|"); got != "a|b|c|d|e" {
			t.Errorf("width %v: got %q", width, got)
		}
	}
}

func TestWrapInvalidUTF8(t *testing.T) {
	t.Parallel()
	const word = "WWWW\xffW"

	width := pdf.TextWidth(pdf.Helvetica, 10, "WWWWW")

	lines := pdf.Wrap(pdf.Helvetica, 10, word, width)
	if got := strings.Join(lines, ""); got != word {
		t.Fatalf("joined lines: got %q, want %q", got, word)
	}
	for i, line := range lines {
		if w := pdf.TextWidth(pdf.Helvetica, 10, line); w > width {
			t.Errorf("line %d %q is %v wide, over %v", i, line, w, width)
		}
	}
}

// pageStream inflates the first content stream of the file.
func pageStream(t *testing.T, b []byte) string {
	t.Helper()

	_, rest, ok := bytes.Cut(b, []byte("stream\n"))
	if !ok {
		t.Fatal("no stream in the document")
	}
	data, _, ok := bytes.Cut(rest, []byte("\nendstream"))
	if !ok {
		t.Fatal("stream without endstream")
	}

	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("zlib reader: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("inflate: %v", err)
	}
	return string(out)
}

func TestContentOperators(t *testing.T) {
	t.Parallel()
	d := pdf.New()
	d.AddPage()
	d.FillRect(20, 100, 200, 20)
	d.Rect(20, 100, 200, 20, 0.5)
	d.Line(10, 30, 50, 40, 1)
	d.Gray(0.5)
	d.Text(30, 40, pdf.Helvetica, 10, "x")

	b, err := d.Bytes()
	if err != nil {
		t.Fatalf("bytes: %v", err)
	}

	// PDF space has the origin at the bottom left: y becomes A4H − y, and a
	// rectangle is anchored at its bottom edge (A4H − y − h).
	want := "20 721.89 200 20 re f\n" +
		"0.5 w 20 721.89 200 20 re S\n" +
		"1 w 10 811.89 m 50 801.89 l S\n" +
		"0.5 g\n" +
		"BT /F1 10 Tf 30 801.89 Td (x) Tj ET\n"
	if got := pageStream(t, b); got != want {
		t.Fatalf("content stream:\ngot  %q\nwant %q", got, want)
	}
}
