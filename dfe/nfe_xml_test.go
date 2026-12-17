// Schemas in testdata/schemas come from the official package
// PL_010h_v1.03 (Schemas XML NF-e - Pacote de Liberação nº 010h v.1.03,
// NT 2026.006 v.1.00, NT 2026.008 v.1.01 e NT 2026.005 v.1.00), published
// on 13/11/2026 at the Portal da NF-e (Documentos > Esquemas XML), downloaded
// on 03/12/2026. Its IBS/CBS groups are optional; folio does not send them.

package dfe_test

import (
	"bytes"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
)

const schemaNFe = "testdata/schemas/nfe_v4.00.xsd"

func testCert(t *testing.T, cnpj string) *dfe.Certificate {
	t.Helper()
	pfx, pass := dfetest.NewCert(t, cnpj, time.Now().AddDate(1, 0, 0))
	c, err := dfe.LoadPFX(pfx, pass)
	if err != nil {
		t.Fatalf("load pfx: %v", err)
	}
	return c
}

func buildSigned(t *testing.T, is dfe.Issue) (dfe.Built, []byte, *dfe.Certificate) {
	t.Helper()
	b, err := dfe.Build(is)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	cert := testCert(t, is.Emitter.CNPJ)
	signed, err := dfe.SignNFe(b, cert)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return b, signed, cert
}

// checkXSD runs xmllint with the official schema over doc.
func checkXSD(t *testing.T, doc []byte) {
	t.Helper()
	xmllint, err := exec.LookPath("xmllint")
	if err != nil {
		t.Skip("xmllint não instalado")
	}
	cmd := exec.Command(xmllint, "--noout", "--schema", schemaNFe, "-")
	cmd.Stdin = bytes.NewReader(doc)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("xmllint refused the NF-e: %v\n%s\n%s", err, out, doc)
	}
}

// parsedNFe holds the parts of the XML the tests look at.
type parsedNFe struct {
	Inf struct {
		ID  string `xml:"Id,attr"`
		Ide struct {
			CDV         string `xml:"cDV"`
			IndIntermed string `xml:"indIntermed"`
		} `xml:"ide"`
		Dest struct {
			XNome string `xml:"xNome"`
		} `xml:"dest"`
		Det []struct {
			Prod struct {
				VDesc string `xml:"vDesc"`
			} `xml:"prod"`
		} `xml:"det"`
		Total struct {
			ICMSTot struct {
				VDesc string `xml:"vDesc"`
				VNF   string `xml:"vNF"`
			} `xml:"ICMSTot"`
		} `xml:"total"`
		Pag struct {
			VTroco string `xml:"vTroco"`
		} `xml:"pag"`
	} `xml:"infNFe"`
}

func parseNFe(t *testing.T, doc []byte) parsedNFe {
	t.Helper()
	var p parsedNFe
	if err := xml.Unmarshal(doc, &p); err != nil {
		t.Fatalf("parsing the NF-e: %v", err)
	}
	return p
}

// cents reads "12.34" as 1234; empty is 0.
func cents(t *testing.T, s string) int64 {
	t.Helper()
	if s == "" {
		return 0
	}
	v, err := strconv.ParseInt(strings.Replace(s, ".", "", 1), 10, 64)
	if err != nil || !strings.Contains(s, ".") {
		t.Fatalf("amount %q is not like 12.34: %v", s, err)
	}
	return v
}

func TestBuildPassesXSD(t *testing.T) {
	_, signed, _ := buildSigned(t, exampleIssue(t, dfe.Homologation))
	checkXSD(t, signed)
}

func TestBuildSignatureXmlsec(t *testing.T) {
	xmlsec, err := exec.LookPath("xmlsec1")
	if err != nil {
		t.Skip("xmlsec1 não instalado")
	}
	_, signed, cert := buildSigned(t, exampleIssue(t, dfe.Homologation))

	dir := t.TempDir()
	doc := filepath.Join(dir, "nfe.xml")
	certFile := filepath.Join(dir, "cert.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Leaf.Raw}), 0o600); err != nil {
		t.Fatalf("writing cert: %v", err)
	}
	verify := func(data []byte) ([]byte, error) {
		if err := os.WriteFile(doc, data, 0o600); err != nil {
			t.Fatalf("writing doc: %v", err)
		}
		return exec.Command(xmlsec, "--verify",
			"--id-attr:Id", "http://www.portalfiscal.inf.br/nfe:infNFe",
			"--trusted-pem", certFile, doc).CombinedOutput()
	}

	if out, err := verify(signed); err != nil {
		t.Fatalf("xmlsec1 refused the signature: %v\n%s", err, out)
	}
	tampered := bytes.Replace(signed, []byte("<tpAmb>2</tpAmb>"), []byte("<tpAmb>1</tpAmb>"), 1)
	if bytes.Equal(tampered, signed) {
		t.Fatal("no <tpAmb>2</tpAmb> to tamper with")
	}
	if _, err := verify(tampered); err == nil {
		t.Error("xmlsec1 accepted a changed infNFe")
	}
}

func TestBuildHomologacaoName(t *testing.T) {
	for _, tc := range []struct {
		env  dfe.Env
		want string
	}{
		{dfe.Homologation, "NF-E EMITIDA EM AMBIENTE DE HOMOLOGACAO - SEM VALOR FISCAL"},
		{dfe.Production, "Mercado Modelo Ltda"},
	} {
		b, err := dfe.Build(exampleIssue(t, tc.env))
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		if got := parseNFe(t, b.XML).Inf.Dest.XNome; got != tc.want {
			t.Errorf("env %d: dest xNome = %q, want %q", tc.env, got, tc.want)
		}
	}
}

func TestBuildTotals(t *testing.T) {
	is := exampleIssue(t, dfe.Homologation)
	is.Note.Presence = 9
	is.Note.DiscountCents = 100
	is.Note.Items[1].DiscountCents = 50
	is.Note.Payments[0].AmountCents = 5000 // pays more: change is owed

	b, signed, _ := buildSigned(t, is)
	p := parseNFe(t, b.XML)

	if got, want := p.Inf.Total.ICMSTot.VNF, dfe.FormatCents(b.Totals.NFCents); got != want {
		t.Errorf("vNF = %s, want %s", got, want)
	}
	var sum int64
	for _, d := range p.Inf.Det {
		sum += cents(t, d.Prod.VDesc)
	}
	if total := cents(t, p.Inf.Total.ICMSTot.VDesc); sum != total || total != 150 {
		t.Errorf("item vDesc sum to %d, total vDesc is %d, want 150", sum, total)
	}
	if got, want := p.Inf.Pag.VTroco, dfe.FormatCents(b.Totals.ChangeCents); got != want || b.Totals.ChangeCents == 0 {
		t.Errorf("vTroco = %q, want %q (non-zero)", got, want)
	}
	if p.Inf.Ide.IndIntermed != "0" {
		t.Errorf("indIntermed = %q, want 0 for indPres 9", p.Inf.Ide.IndIntermed)
	}
	checkXSD(t, signed)
}

func TestBuildCSOSN500AndPISNT(t *testing.T) {
	is := exampleIssue(t, dfe.Homologation)
	is.Note.Items[0].CSOSN = "500"
	is.Note.Items[0].CEST = "0100100"
	is.Note.Items[0].PISCST = "07"
	is.Note.Items[0].COFINSCST = "07"

	b, signed, _ := buildSigned(t, is)
	s := string(b.XML)
	for _, want := range []string{
		"<ICMSSN500><orig>0</orig><CSOSN>500</CSOSN></ICMSSN500>",
		"<CEST>0100100</CEST>",
		"<PISNT><CST>07</CST></PISNT>",
		"<COFINSNT><CST>07</CST></COFINSNT>",
		"<PISOutr><CST>99</CST><vBC>0.00</vBC><pPIS>0.0000</pPIS><vPIS>0.00</vPIS></PISOutr>",
		"<ICMSSN102><orig>0</orig><CSOSN>102</CSOSN></ICMSSN102>",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("XML lacks %s", want)
		}
	}
	checkXSD(t, signed)
}

func TestBuildKeyMatchesId(t *testing.T) {
	b, err := dfe.Build(exampleIssue(t, dfe.Homologation))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(b.Key) != 44 {
		t.Fatalf("key %q does not have 44 digits", b.Key)
	}
	p := parseNFe(t, b.XML)
	if p.Inf.ID != "NFe"+b.Key {
		t.Errorf("Id = %q, want NFe%s", p.Inf.ID, b.Key)
	}
	if p.Inf.Ide.CDV != b.Key[43:] {
		t.Errorf("cDV = %q, want %q", p.Inf.Ide.CDV, b.Key[43:])
	}
	if !strings.HasPrefix(string(b.XML), `<NFe xmlns="http://www.portalfiscal.inf.br/nfe"><infNFe versao="4.00" Id="NFe`+b.Key+`">`) {
		t.Errorf("XML does not start with NFe/infNFe: %.120s", b.XML)
	}
}

func TestBuildRejectsInvalid(t *testing.T) {
	is := exampleIssue(t, dfe.Homologation)
	is.Note.Items[0].CSOSN = "101"

	_, err := dfe.Build(is)
	var p dfe.Problems
	if !errors.As(err, &p) {
		t.Fatalf("err = %v, want Problems", err)
	}
	wantProblem(t, p, "CSOSN 101")
}

// What Build refuses about who issues the note, and not about the note,
// comes as an EmitterError; the problems of the note and folio's own
// failures do not.
func TestBuildTellsEmitterFromNote(t *testing.T) {
	emitter := map[string]func(is *dfe.Issue){
		"série":          func(is *dfe.Issue) { is.Serie = 890 },
		"emitente":       func(is *dfe.Issue) { is.Emitter.CRT = 3 },
		"resp. técnico":  func(is *dfe.Issue) { is.RespTec.Email = "" },
		"resp. técnico2": func(is *dfe.Issue) { is.RespTec.CNPJ = "11222333000182" },
	}
	for name, change := range emitter {
		is := exampleIssue(t, dfe.Homologation)
		change(&is)
		_, err := dfe.Build(is)
		var ee *dfe.EmitterError
		if !errors.As(err, &ee) {
			t.Errorf("%s: err = %v, want EmitterError", name, err)
		}
	}

	others := map[string]func(is *dfe.Issue){
		"nota":     func(is *dfe.Issue) { is.Note.Items[0].CSOSN = "101" },
		"ambiente": func(is *dfe.Issue) { is.Env = 3 },
	}
	for name, change := range others {
		is := exampleIssue(t, dfe.Homologation)
		change(&is)
		_, err := dfe.Build(is)
		var ee *dfe.EmitterError
		if err == nil || errors.As(err, &ee) {
			t.Errorf("%s: err = %v, want an error that is not EmitterError", name, err)
		}
	}
}

func TestBuildRejectsIncompleteRespTec(t *testing.T) {
	is := exampleIssue(t, dfe.Homologation)
	is.RespTec = dfe.RespTec{Contact: "Fulano de Tal", Phone: "41999990000"}

	_, err := dfe.Build(is)
	if err == nil {
		t.Fatal("built a note without CNPJ and email of the responsável técnico")
	}
	if want := "responsável técnico incompleto: falta CNPJ, email"; err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
}

func TestBuildRejectsUnknownUF(t *testing.T) {
	is := exampleIssue(t, dfe.Homologation)
	is.Emitter.Address.UF = "XX"
	is.Note.Recipient.Address.UF = "XX" // same UF, so Validate lets it through

	_, err := dfe.Build(is)
	if err == nil || !strings.Contains(err.Error(), `UF "XX" do emitente inválida`) {
		t.Errorf("err = %v, want UF \"XX\" do emitente inválida", err)
	}
}

func TestBuildRejectsUnknownEnv(t *testing.T) {
	for _, env := range []dfe.Env{0, 3} {
		_, err := dfe.Build(exampleIssue(t, env))
		if err == nil || !strings.Contains(err.Error(), "ambiente "+strconv.Itoa(int(env))+" inválido") {
			t.Errorf("env %d: err = %v, want ambiente %d inválido", env, err, env)
		}
	}
}

func TestBuildRejectsInvalidRespTecCNPJ(t *testing.T) {
	is := exampleIssue(t, dfe.Homologation)
	is.RespTec.CNPJ = "11222333000182"
	_, err := dfe.Build(is)
	if err == nil || !strings.Contains(err.Error(), "responsável técnico: CNPJ inválido") {
		t.Fatalf("err = %v, want responsável técnico: CNPJ inválido", err)
	}
}

func TestBuildRejectsRespTecPhoneLength(t *testing.T) {
	for _, phone := range []string{"12345", "(041) 123456-789012", "( )"} {
		is := exampleIssue(t, dfe.Homologation)
		is.RespTec.Phone = phone
		_, err := dfe.Build(is)
		if err == nil || !strings.Contains(err.Error(), "responsável técnico: telefone precisa ter de 6 a 14 dígitos") {
			t.Errorf("fone %q: err = %v, want responsável técnico: telefone precisa ter de 6 a 14 dígitos", phone, err)
		}
	}
}

func TestBuildRejectsReservedSerie(t *testing.T) {
	for _, serie := range []int{890, 920, 999} {
		is := exampleIssue(t, dfe.Homologation)
		is.Serie = serie
		_, err := dfe.Build(is)
		if err == nil || !strings.Contains(err.Error(), "890 a 999 é reservada") {
			t.Errorf("série %d: err = %v, want 890 a 999 é reservada", serie, err)
		}
	}
	is := exampleIssue(t, dfe.Homologation)
	is.Serie = 889
	if _, err := dfe.Build(is); err != nil {
		t.Errorf("série 889: %v", err)
	}
}

func TestSignNFeRejectsOtherCNPJ(t *testing.T) {
	b, err := dfe.Build(exampleIssue(t, dfe.Homologation))
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err = dfe.SignNFe(b, testCert(t, "12345678000195"))
	want := "assinando a NF-e " + b.Key + ": o certificado é de 12345678000195, mas a nota é do CNPJ 11222333000181"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestSignNFeRejectsBadInput(t *testing.T) {
	b, err := dfe.Build(exampleIssue(t, dfe.Homologation))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, err := dfe.SignNFe(b, nil); err == nil || !strings.Contains(err.Error(), "certificado ausente") {
		t.Errorf("nil cert: err = %v", err)
	}
	short := b
	short.Key = b.Key[:20]
	if _, err := dfe.SignNFe(short, testCert(t, "11222333000181")); err == nil || !strings.Contains(err.Error(), "chave com 20 dígitos") {
		t.Errorf("short key: err = %v", err)
	}
}
