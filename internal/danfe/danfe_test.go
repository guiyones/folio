package danfe_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
	"github.com/guiyones/folio/internal/danfe"
)

// update rewrites testdata/proc-homolog.xml:
//
//	go test ./internal/danfe -run TestFixture -update
var update = flag.Bool("update", false, "rewrite testdata/proc-homolog.xml")

const (
	notaPath      = "../../docs/exemplos/nota.json"
	notaLongaPath = "../../docs/exemplos/nota-longa.json"
	fixturePath   = "testdata/proc-homolog.xml"

	// protocol is the nProt of the fake protNFe.
	protocol = "141260000000123"
)

var digestRE = regexp.MustCompile(`<DigestValue>([^<]+)</DigestValue>`)

// buildProc builds the note of notePath, issued by docs/exemplos/emitente.json
// in env, signs it with a throwaway certificate and wraps it in a nfeProc
// with a protNFe SEFAZ never gave: no real proc exists yet. It returns the
// proc and the access key.
func buildProc(t *testing.T, notePath string, env dfe.Env) ([]byte, string) {
	t.Helper()

	var note dfe.NoteInput
	var emitter dfe.Emitter
	for path, v := range map[string]any{notePath: &note, "../../docs/exemplos/emitente.json": &emitter} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("Seeding error: %s", err)
		}
		if err := json.Unmarshal(data, v); err != nil {
			t.Fatalf("Seeding error: %s: %s", path, err)
		}
	}

	at := time.Date(2026, 12, 3, 13, 30, 0, 0, time.UTC)
	built, err := dfe.Build(dfe.Issue{
		Env: env, Emitter: emitter, Serie: 1, Numero: 123, CNF: 12345678, At: at, Note: note,
		RespTec: dfe.RespTec{CNPJ: "11222333000181", Contact: "Fulano de Tal", Email: "suporte@example.com", Phone: "41999990000"},
	})
	if err != nil {
		t.Fatalf("Seeding error: build: %s", err)
	}

	pfx, pass := dfetest.NewCert(t, emitter.CNPJ, at.AddDate(1, 0, 0))
	cert, err := dfe.LoadPFX(pfx, pass)
	if err != nil {
		t.Fatalf("Seeding error: load pfx: %s", err)
	}
	signed, err := dfe.SignNFe(built, cert)
	if err != nil {
		t.Fatalf("Seeding error: sign: %s", err)
	}

	digest := digestRE.FindSubmatch(signed)
	if digest == nil {
		t.Fatalf("Seeding error: signed note without DigestValue")
	}
	prot := fmt.Sprintf(`<protNFe versao="4.00"><infProt><tpAmb>%d</tpAmb><verAplic>PR-v4_9_12</verAplic>`+
		`<chNFe>%s</chNFe><dhRecbto>2026-12-03T10:30:05-03:00</dhRecbto><nProt>%s</nProt><digVal>%s</digVal>`+
		`<cStat>100</cStat><xMotivo>Autorizado o uso da NF-e</xMotivo></infProt></protNFe>`,
		env, built.Key, protocol, digest[1])

	proc := `<nfeProc xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00">` + string(signed) + prot + `</nfeProc>`
	return []byte(proc), built.Key
}

// writeTemp writes b to a file the test owns and returns its path.
func writeTemp(t *testing.T, b []byte) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "danfe.pdf")
	if err := os.WriteFile(name, b, 0o600); err != nil {
		t.Fatalf("writing pdf: %v", err)
	}
	return name
}

// tool runs an external checker on the PDF b and returns what it printed.
// The checkers only exist on the development machine, so a missing one
// skips the test.
func tool(t *testing.T, b []byte, name string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skipf("%s not installed", name)
	}
	for i, a := range args {
		if a == "PDF" {
			args[i] = writeTemp(t, b)
		}
	}
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}
	return string(out)
}

// pdfText is the text of the PDF as pdftotext reads it.
func pdfText(t *testing.T, b []byte) string {
	t.Helper()
	return tool(t, b, "pdftotext", "-layout", "PDF", "-")
}

// pages is the number of pages of the PDF.
func pages(t *testing.T, b []byte) string {
	t.Helper()
	return strings.TrimSpace(tool(t, b, "qpdf", "--show-npages", "PDF"))
}

// spaced writes the access key the way the DANFE prints it, in groups of 4.
func spaced(key string) string {
	var groups []string
	for i := 0; i < len(key); i += 4 {
		groups = append(groups, key[i:i+4])
	}
	return strings.Join(groups, " ")
}

// pdfRaw is the text of the PDF in the order it was drawn, without any
// white space: a value broken in lines comes out whole.
func pdfRaw(t *testing.T, b []byte) string {
	t.Helper()
	return strings.Join(strings.Fields(tool(t, b, "pdftotext", "-raw", "PDF", "-")), "")
}

// fixture reads testdata/proc-homolog.xml and replaces each old with new,
// given in pairs. The DANFE does not check the signature, so the changed
// proc still draws.
func fixture(t *testing.T, oldnew ...string) []byte {
	t.Helper()
	proc, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	for i := 0; i < len(oldnew); i += 2 {
		if !bytes.Contains(proc, []byte(oldnew[i])) {
			t.Fatalf("Seeding error: the fixture does not have %q", oldnew[i])
		}
		proc = bytes.Replace(proc, []byte(oldnew[i]), []byte(oldnew[i+1]), 1)
	}
	return proc
}

func render(t *testing.T, proc []byte, mark danfe.Mark) []byte {
	t.Helper()
	b, err := danfe.Render(proc, mark)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	return b
}

func wantText(t *testing.T, text string, subs ...string) {
	t.Helper()
	for _, sub := range subs {
		if !strings.Contains(text, sub) {
			t.Errorf("the text of the PDF does not have %q", sub)
		}
	}
}

// wantCount checks how many times sub shows in text. The name a note of
// homologação gives its recipient ends with the words of the mark, so only
// the count tells that the mark was stamped too.
func wantCount(t *testing.T, text, sub string, want int) {
	t.Helper()
	if got := strings.Count(text, sub); got != want {
		t.Errorf("the text has %q %d times, want %d", sub, got, want)
	}
}

// =============================================================================

func TestRenderQpdf(t *testing.T) {
	t.Parallel()
	proc, _ := buildProc(t, notaPath, dfe.Homologation)

	out := tool(t, render(t, proc, danfe.NoMark), "qpdf", "--check", "PDF")
	if strings.Contains(out, "WARNING") {
		t.Errorf("qpdf --check reported warnings:\n%s", out)
	}
}

func TestRenderText(t *testing.T) {
	t.Parallel()
	proc, key := buildProc(t, notaPath, dfe.Homologation)

	b := render(t, proc, danfe.NoMark)
	text := pdfText(t, b)
	wantText(t, text,
		spaced(key), "Comercial Exemplo Ltda", protocol, "03/12/2026 10:30:05",
		"SEM VALOR FISCAL", "48,25", "FOLHA 1/1", "000.000.123", "11.222.333/0001-81",
		"Venda de mercadoria", "12.345.678/0001-95", "Avenida das Palmeiras, 250", "9 - Sem frete",
		"CÓDIGO", "DESCRIÇÃO", "NCM/SH", "O/CSOSN", "CFOP", "UN", "QTD", "V.UNIT", "V.TOTAL", "BC ICMS", "V.ICMS", "V.IPI", "%ICMS", "%IPI",
		"P001", "Panela de aluminio 20cm", "76151000", "5102", "2,0000", "10,0000", "20,00",
		"Simples Nacional",
	)
	// Once in the name of the recipient and once as the mark.
	wantCount(t, text, "SEM VALOR FISCAL", 2)
	wantCount(t, text, "CANCELADA", 0)
	if got := pages(t, b); got != "1" {
		t.Errorf("pages = %s, want 1", got)
	}
}

// TestRenderProduction checks that the mark of homologação stays out of a
// real note. The recipient's name carries the same words in homologação, so
// only a production note tells the mark apart.
func TestRenderProduction(t *testing.T) {
	t.Parallel()
	proc, _ := buildProc(t, notaPath, dfe.Production)

	text := pdfText(t, render(t, proc, danfe.NoMark))
	wantText(t, text, "Mercado Modelo Ltda")
	if strings.Contains(text, "SEM VALOR FISCAL") {
		t.Error("a production note has the SEM VALOR FISCAL mark")
	}
}

func TestRenderLongNote(t *testing.T) {
	t.Parallel()
	proc, _ := buildProc(t, notaLongaPath, dfe.Homologation)

	b := render(t, proc, danfe.NoMark)
	if got := pages(t, b); got != "2" {
		t.Errorf("pages = %s, want 2", got)
	}

	text := pdfText(t, b)
	wantText(t, text, "FOLHA 1/2", "FOLHA 2/2", "1.518,75")
	for i := 1; i <= 60; i++ {
		wantText(t, text, fmt.Sprintf("L%03d", i))
	}
	// A description of 120 characters does not fit one line of its column;
	// its last word only shows up when the lines after the first are drawn.
	wantText(t, text, "madeira", "parede", "pacote")

	// The header repeats on every sheet, the blocks of the first do not.
	sheets := strings.Split(text, "\f")
	if len(sheets) < 2 {
		t.Fatalf("pdftotext gave %d sheets", len(sheets))
	}
	wantText(t, sheets[1], "Comercial Exemplo Ltda", "DANFE", "CHAVE DE ACESSO", "CÓDIGO")

	// The mark is stamped on every sheet. The first also has the words in
	// the name of the recipient; the second has no recipient, so there they
	// can only be the mark.
	wantCount(t, sheets[0], "SEM VALOR FISCAL", 2)
	wantCount(t, sheets[1], "SEM VALOR FISCAL", 1)
	for _, only := range []string{"CÁLCULO DO IMPOSTO", "DADOS ADICIONAIS", "TRANSPORTADOR", "RECEBEMOS DE"} {
		if !strings.Contains(sheets[0], only) {
			t.Errorf("sheet 1 does not have %q", only)
		}
		if strings.Contains(sheets[1], only) {
			t.Errorf("sheet 2 repeats %q", only)
		}
	}
}

// TestRenderExtremes draws the largest values the layout of the NF-e
// accepts: nothing of a number, a unit or an address is lost.
func TestRenderExtremes(t *testing.T) {
	t.Parallel()

	street := strings.Repeat("Rua Abc ", 7) + "Fim1"  // 60 characters
	number := strings.Repeat("12345 ", 9) + "Fim2"    // 58
	extra := strings.Repeat("Bloco Z ", 7) + "Fim3"   // 60
	district := strings.Repeat("Bairro ", 8) + "Fim4" // 60

	proc := fixture(t,
		"<uCom>UN</uCom><qCom>2.0000</qCom><vUnCom>10.0000</vUnCom><vProd>20.00</vProd>",
		"<uCom>UNIDAD</uCom><qCom>999999.9999</qCom><vUnCom>1234567.1234567890</vUnCom><vProd>9999999.99</vProd>",
		"<xLgr>Rua das Acácias</xLgr><nro>100</nro><xBairro>Centro</xBairro>",
		"<xLgr>"+street+"</xLgr><nro>"+number+"</nro><xCpl>"+extra+"</xCpl><xBairro>"+district+"</xBairro>",
		"<xLgr>Avenida das Palmeiras</xLgr><nro>250</nro><xCpl>Sala 2</xCpl><xBairro>Batel</xBairro>",
		"<xLgr>"+street+"</xLgr><nro>"+number+"</nro><xCpl>"+extra+"</xCpl><xBairro>"+district+"</xBairro>",
	)

	raw := pdfRaw(t, render(t, proc, danfe.NoMark))
	address := street + ", " + number + " - " + extra
	for _, want := range []string{
		"UNIDAD", "999.999,9999", "1.234.567,1234567890", "9.999.999,99",
		address + " - " + district, // the emitter
		address, district,          // the recipient
	} {
		want = strings.Join(strings.Fields(want), "")
		if n := strings.Count(raw, want); n == 0 {
			t.Errorf("the PDF does not have %q whole", want)
		}
	}
	if n := strings.Count(raw, strings.Join(strings.Fields(address), "")); n != 2 {
		t.Errorf("the address shows %d times whole, want 2 (emitter and recipient)", n)
	}
}

// TestCodeOneLine checks that a barcode number used as the code of the
// product, 13 or 14 digits, stays in one line of its column.
func TestCodeOneLine(t *testing.T) {
	t.Parallel()

	for _, code := range []string{"7891234567895", "17891234567892"} {
		proc := fixture(t, "<cProd>P001</cProd>", "<cProd>"+code+"</cProd>")

		items, err := danfe.ItemCells(proc)
		if err != nil {
			t.Fatalf("ItemCells: %v", err)
		}
		if got := items[0][0]; len(got) != 1 || got[0] != code {
			t.Errorf("the code %s breaks in %q", code, got)
		}
		if desc := items[0][1]; len(desc) != 1 {
			t.Errorf("the description next to %s breaks in %q", code, desc)
		}
	}
}

// TestStubOneLine checks that the sentence of the canhoto shrinks to stay
// in one line with the longest name an emitter can have.
func TestStubOneLine(t *testing.T) {
	t.Parallel()

	name := strings.Repeat("Comercio de Utilidades ", 2) + "Exemplo Ltda" // 58 characters
	proc := fixture(t, "<xNome>Comercial Exemplo Ltda</xNome>", "<xNome>"+name+"</xNome>")

	size, lines, err := danfe.Stub(proc)
	if err != nil {
		t.Fatalf("Stub: %v", err)
	}
	want := "RECEBEMOS DE " + strings.ToUpper(name) + " OS PRODUTOS E/OU SERVIÇOS CONSTANTES DA NOTA FISCAL ELETRÔNICA INDICADA AO LADO"
	if len(lines) != 1 || lines[0] != want || size < 4 || size >= 6 {
		t.Errorf("the canhoto is written in size %v as %q, want one line smaller than 6", size, lines)
	}

	wantText(t, pdfText(t, render(t, proc, danfe.NoMark)), want)
}

// TestSituationTitle checks the title of the column of the tax situation:
// the Simples Nacional (CRT 1 and 4) fills it with the CSOSN, the other
// regimes with the CST.
func TestSituationTitle(t *testing.T) {
	t.Parallel()

	for crt, want := range map[string]string{
		"<CRT>1</CRT>": "O/CSOSN",
		"<CRT>4</CRT>": "O/CSOSN",
		"<CRT>2</CRT>": "O/CST",
		"<CRT>3</CRT>": "O/CST",
		"":             "O/CST",
	} {
		proc := fixture(t, "<CRT>1</CRT>", crt)

		got, err := danfe.SituationTitle(proc)
		if err != nil {
			t.Fatalf("SituationTitle: %v", err)
		}
		if got != want {
			t.Errorf("emitter with %q: title %q, want %q", crt, got, want)
		}
	}

	text := pdfText(t, render(t, fixture(t, "<CRT>1</CRT>", "<CRT>3</CRT>"), danfe.NoMark))
	wantText(t, text, "O/CST")
	if strings.Contains(text, "CSOSN") {
		t.Error("the DANFE of an emitter of the normal regime has a CSOSN column")
	}
}

// longText is a text of about n letters made of words that are all
// different, so that a missing one is noticed.
func longText(n int) (string, []string) {
	var words []string
	for size := 0; size < n; size += 12 {
		words = append(words, fmt.Sprintf("palavra%04d", len(words)+1))
	}
	return strings.Join(words, " "), words
}

// TestRenderLongExtra checks that the dados adicionais that do not fit the
// first sheet go on in the next, whole, and that what is for the tax
// office is printed with them: its own box stays blank.
func TestRenderLongExtra(t *testing.T) {
	t.Parallel()

	cpl, words := longText(5000)
	proc := fixture(t,
		"<infCpl>Documento emitido por ME ou EPP optante pelo Simples Nacional.</infCpl>",
		"<infAdFisco>Regime especial 123/2026</infAdFisco><infCpl>"+cpl+"</infCpl>",
	)

	b := render(t, proc, danfe.NoMark)
	if got := pages(t, b); got != "2" {
		t.Errorf("pages = %s, want 2", got)
	}

	text := pdfText(t, b)
	wantText(t, text, "FOLHA 1/2", "FOLHA 2/2", "Fisco: Regime especial 123/2026", "DADOS ADICIONAIS (CONTINUAÇÃO)")
	wantText(t, text, words...)
	if strings.Contains(text, "continua no XML") {
		t.Error("the DANFE sends the reader to the XML for the rest of the dados adicionais")
	}

	sheets := strings.Split(text, "\f")
	if len(sheets) < 2 {
		t.Fatalf("pdftotext gave %d sheets", len(sheets))
	}
	wantText(t, sheets[0], words[0], "RESERVADO AO FISCO")
	wantText(t, sheets[1], words[len(words)-1], "Comercial Exemplo Ltda", "CHAVE DE ACESSO", "SEM VALOR FISCAL")
	if strings.Contains(sheets[1], "DADOS DOS PRODUTOS") {
		t.Error("the sheet of the continuation has a products table without items")
	}
}

// TestSheetsLongExtra counts the sheets without drawing them: the long
// dados adicionais add a sheet to a note of one, and go under the items of
// the last sheet of a note that already has two.
func TestSheetsLongExtra(t *testing.T) {
	t.Parallel()

	const short = "<infCpl>Documento emitido por ME ou EPP optante pelo Simples Nacional.</infCpl>"
	cpl, _ := longText(5000)
	huge, _ := longText(40000)

	for name, tt := range map[string]struct {
		cpl  string
		want []bool // whether each sheet has the products table
	}{
		"Short": {"", []bool{true}},
		"Long":  {cpl, []bool{true, false}},
		"Huge":  {huge, []bool{true, false, false, false}},
	} {
		proc := fixture(t)
		if tt.cpl != "" {
			proc = fixture(t, short, "<infCpl>"+tt.cpl+"</infCpl>")
		}

		sheets, err := danfe.Sheets(proc)
		if err != nil {
			t.Fatalf("%s: Sheets: %v", name, err)
		}
		var tables []bool
		for i, s := range sheets {
			tables = append(tables, s.Table)
			if s.Table == (s.More > 0) {
				t.Errorf("%s: sheet %d has table %t and %d lines of continuation", name, i+1, s.Table, s.More)
			}
		}
		if !slices.Equal(tables, tt.want) {
			t.Errorf("%s: tables per sheet = %v, want %v", name, tables, tt.want)
		}
	}
}

func TestRenderCancelled(t *testing.T) {
	t.Parallel()
	proc, _ := buildProc(t, notaPath, dfe.Homologation)

	text := pdfText(t, render(t, proc, danfe.Cancelled))
	wantCount(t, text, "CANCELADA", 1)
	wantCount(t, text, "SEM VALOR FISCAL", 2)

	// In production the only mark is the one of the cancellation.
	proc, _ = buildProc(t, notaPath, dfe.Production)
	text = pdfText(t, render(t, proc, danfe.Cancelled))
	wantCount(t, text, "CANCELADA", 1)
	wantCount(t, text, "SEM VALOR FISCAL", 0)
}

// TestRenderBarcodeReads draws the first sheet as an image and reads the
// barcode back, the way the phone of whoever receives the goods does.
func TestRenderBarcodeReads(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("zbarimg"); err != nil {
		t.Skip("zbarimg not installed")
	}
	proc, key := buildProc(t, notaPath, dfe.Homologation)

	prefix := filepath.Join(t.TempDir(), "sheet")
	tool(t, render(t, proc, danfe.NoMark), "pdftoppm", "-png", "-r", "200", "-f", "1", "-l", "1", "-singlefile", "PDF", prefix)

	out, err := exec.Command("zbarimg", "--quiet", prefix+".png").Output()
	if err != nil {
		t.Fatalf("zbarimg: %v", err)
	}
	if want := "CODE-128:" + key; !strings.Contains(string(out), want) {
		t.Errorf("zbarimg read %q, want %q", out, want)
	}
}

func TestRenderRefuses(t *testing.T) {
	t.Parallel()
	proc, _ := buildProc(t, notaPath, dfe.Homologation)

	denied := bytes.Replace(proc, []byte("<cStat>100</cStat>"), []byte("<cStat>302</cStat>"), 1)
	if _, err := danfe.Render(denied, danfe.NoMark); !errors.Is(err, danfe.ErrNotAuthorized) {
		t.Errorf("denied note: err = %v, want ErrNotAuthorized", err)
	}

	for name, in := range map[string]string{
		"Empty":     "",
		"NotXML":    "isto não é um XML",
		"OtherRoot": `<NFe xmlns="http://www.portalfiscal.inf.br/nfe"><infNFe Id="NFe1"/></NFe>`,
		"NoNote":    `<nfeProc xmlns="http://www.portalfiscal.inf.br/nfe"><protNFe><infProt><cStat>100</cStat></infProt></protNFe></nfeProc>`,
	} {
		if _, err := danfe.Render([]byte(in), danfe.NoMark); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// TestFixture keeps testdata/proc-homolog.xml, the proc used to show the
// DANFE without a database, drawing the same as a freshly built one. The
// signature changes at every build (the key of the certificate is random),
// so the file is only rewritten with -update.
func TestFixture(t *testing.T) {
	t.Parallel()
	fresh, key := buildProc(t, notaPath, dfe.Homologation)

	if *update {
		if err := os.WriteFile(fixturePath, fresh, 0o644); err != nil {
			t.Fatalf("writing fixture: %v", err)
		}
	}

	proc, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("reading fixture (create it with -update): %v", err)
	}
	if !bytes.Contains(proc, []byte("<tpAmb>2</tpAmb>")) {
		t.Error("the fixture is not of homologação")
	}

	// The PDF does not depend on the signature, so the two are equal byte
	// for byte while the fixture is up to date with nota.json.
	if !bytes.Equal(render(t, proc, danfe.NoMark), render(t, fresh, danfe.NoMark)) {
		t.Errorf("the fixture of key %s is out of date; rewrite it with -update", key)
	}
}
