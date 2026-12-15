package dfe

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// VerProc is the application version sent in verProc.
const VerProc = "folio 0.3"

const nsNFe = "http://www.portalfiscal.inf.br/nfe"

// homologName replaces the recipient's name in homologação, as the MOC
// requires.
const homologName = "NF-E EMITIDA EM AMBIENTE DE HOMOLOGACAO - SEM VALOR FISCAL"

// Built is a note ready to sign: its access key, the unsigned <NFe> and the
// totals it carries.
type Built struct {
	Key    string
	XML    []byte
	Totals Totals
}

// EmitterError is what Build refuses about who issues the note, and not
// about the note: the série, the emitter or the technical contact. Every
// note of the emitter fails the same way until that is fixed. CheckSerie
// and CheckRespTec return it too; Err is the reason, which Error shows
// as it is.
type EmitterError struct {
	Err error
}

// Error returns the reason.
func (e *EmitterError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the reason, so the Problems of the emitter are still found
// by errors.As.
func (e *EmitterError) Unwrap() error {
	return e.Err
}

// Build validates is, computes its values and writes the <NFe> of layout
// 4.00, without the signature. A série, emitter or technical contact it
// refuses comes as an EmitterError; the problems of the note itself, as
// Problems. Any other error is a failure of the caller or of folio. The XML
// carries the free text as cleanText leaves it.
func Build(is Issue) (Built, error) {
	if is.Env != Production && is.Env != Homologation {
		return Built{}, fmt.Errorf("ambiente %d inválido", is.Env)
	}
	is.Note, is.Emitter, is.RespTec = is.Note.clean(), is.Emitter.clean(), is.RespTec.clean()
	if err := CheckSerie(is.Serie); err != nil {
		return Built{}, err
	}
	if p := ValidateEmitter(is.Emitter); p != nil {
		return Built{}, &EmitterError{Err: p}
	}
	if err := checkRespTec(is.RespTec); err != nil {
		return Built{}, err
	}
	if p := Validate(is.Note, is.Emitter); p != nil {
		return Built{}, fmt.Errorf("nota com problemas: %w", p)
	}
	vals, tot, err := Compute(is.Note)
	if err != nil {
		return Built{}, fmt.Errorf("calculando a nota: %w", Problems{err.Error()})
	}

	e := is.Emitter
	cUF, ok := ufCodes[e.Address.UF]
	if !ok {
		return Built{}, fmt.Errorf("UF %q do emitente inválida", e.Address.UF)
	}
	at := is.At.In(brazil)
	key, err := AccessKey(KeyParts{UF: cUF, At: at, CNPJ: e.CNPJ, Serie: is.Serie, Numero: is.Numero, CNF: is.CNF})
	if err != nil {
		return Built{}, fmt.Errorf("chave de acesso: %w", err)
	}

	n := is.Note
	doc := xNFe{Inf: xInfNFe{
		Versao: "4.00",
		ID:     "NFe" + key,
		Ide: xIde{
			CUF: cUF, CNF: fmt.Sprintf("%08d", is.CNF), NatOp: n.NatOp,
			Mod: 55, Serie: is.Serie, NNF: is.Numero,
			DhEmi: at.Format("2006-01-02T15:04:05-07:00"),
			TpNF:  1, IdDest: 1, CMunFG: e.Address.CityCode, TpImp: 1, TpEmis: 1,
			CDV: key[43:], TpAmb: int(is.Env), FinNFe: 1, IndFinal: 0, IndPres: n.Presence,
			IndIntermed: indIntermed(n.Presence), ProcEmi: 0, VerProc: VerProc,
		},
		Emit: xEmit{
			CNPJ: e.CNPJ, XNome: e.Name, XFant: e.Fantasy,
			Ender: address(e.Address), IE: e.IE, CRT: e.CRT,
		},
		Dest:    dest(is.Env, n.Recipient),
		Det:     make([]xDet, len(n.Items)),
		Total:   total(tot),
		Transp:  transp(n.Transport),
		Pag:     pag(n.Payments, tot.ChangeCents),
		RespTec: &xRespTec{CNPJ: is.RespTec.CNPJ, XContato: is.RespTec.Contact, Email: is.RespTec.Email, Fone: digits(is.RespTec.Phone)},
	}}
	if n.Extra != "" {
		doc.Inf.InfAdic = &xInfAdic{InfCpl: n.Extra}
	}
	for i, it := range n.Items {
		doc.Inf.Det[i] = det(i+1, it, vals[i])
	}

	out, err := xml.Marshal(doc)
	if err != nil {
		return Built{}, fmt.Errorf("gerando o XML da nota: %w", err)
	}
	return Built{Key: key, XML: out, Totals: tot}, nil
}

// SignNFe signs the infNFe of b and returns the signed <NFe>. The
// certificate must belong to the CNPJ inside the access key, the emitter's,
// since SEFAZ rejects a note signed by anyone else.
func SignNFe(b Built, cert *Certificate) ([]byte, error) {
	switch {
	case cert == nil:
		return nil, fmt.Errorf("assinando a NF-e %s: certificado ausente", b.Key)
	case len(b.Key) != 44:
		return nil, fmt.Errorf("assinando a NF-e %s: chave com %d dígitos (esperado 44)", b.Key, len(b.Key))
	case cert.CNPJ != KeyCNPJ(b.Key):
		return nil, fmt.Errorf("assinando a NF-e %s: o certificado é de %s, mas a nota é do CNPJ %s", b.Key, cert.CNPJ, KeyCNPJ(b.Key))
	}

	signed, err := SignEnveloped(b.XML, "NFe"+b.Key, cert)
	if err != nil {
		return nil, fmt.Errorf("assinando a NF-e %s: %w", b.Key, err)
	}
	return signed, nil
}

// CheckSerie refuses, with an EmitterError, a série an NF-e cannot have:
// below 0, above 999, or in 890 to 999, which is reserved.
func CheckSerie(serie int) error {
	if serie < 0 || serie > 889 {
		return &EmitterError{Err: fmt.Errorf("série %d inválida: use de 0 a 889 (890 a 999 é reservada)", serie)}
	}
	return nil
}

// CheckRespTec is the check Build makes of the technical contact, for
// whoever holds it before any note: a contact it refuses would fail every
// note.
func CheckRespTec(r RespTec) error {
	return checkRespTec(r.clean())
}

// checkRespTec refuses, with an EmitterError, a technical contact with a
// field missing, naming the fields, instead of writing empty tags that
// SEFAZ rejects, or with a field SEFAZ would refuse.
func checkRespTec(r RespTec) error {
	var missing []string
	for _, f := range []struct{ name, value string }{
		{"CNPJ", r.CNPJ}, {"contato", r.Contact}, {"email", r.Email}, {"fone", r.Phone},
	} {
		if strings.TrimSpace(f.value) == "" {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		return &EmitterError{Err: errors.New("responsável técnico incompleto: falta " + strings.Join(missing, ", "))}
	}

	var p Problems
	add := func(format string, args ...any) { p = append(p, fmt.Sprintf(format, args...)) }
	if !validCNPJ(r.CNPJ) {
		add("responsável técnico: CNPJ inválido")
	}
	checkText("responsável técnico: contato", r.Contact, 2, 60, add)
	checkText("responsável técnico: email", r.Email, 6, 60, add)
	checkPhone("responsável técnico", r.Phone, add)
	if p != nil {
		return &EmitterError{Err: p}
	}
	return nil
}

// indIntermed is 0 (no intermediary) for the presence codes that require
// the field; empty leaves it out.
func indIntermed(presence int) string {
	switch presence {
	case 2, 3, 4, 9:
		return "0"
	}
	return ""
}

func address(a Address) xEnder {
	return xEnder{
		XLgr: a.Street, Nro: a.Number, XCpl: a.Complement,
		XBairro: a.District, CMun: a.CityCode, XMun: a.CityName, UF: a.UF,
		CEP: digits(a.CEP), CPais: 1058, XPais: "BRASIL", Fone: digits(a.Phone),
	}
}

func dest(env Env, r Recipient) xDest {
	name := r.Name
	if env == Homologation {
		name = homologName
	}
	return xDest{
		CNPJ: r.CNPJ, XNome: name, Ender: address(r.Address),
		IndIEDest: 1, IE: r.IE, Email: r.Email,
	}
}

func det(num int, it Item, v ItemValues) xDet {
	ean := it.GTIN
	if ean == "" {
		ean = "SEM GTIN"
	}
	qty, unit := it.Qty.String(4), it.UnitPrice.String(4)
	d := xDet{
		NItem: num,
		Prod: xProd{
			CProd: it.Code, CEAN: ean, XProd: it.Description,
			NCM: it.NCM, CEST: it.CEST, CFOP: it.CFOP,
			UCom: it.Unit, QCom: qty, VUnCom: unit, VProd: FormatCents(v.ProdCents),
			CEANTrib: ean, UTrib: it.Unit, QTrib: qty, VUnTrib: unit,
			VFrete: optCents(v.FreightCents), VSeg: optCents(v.InsuranceCents),
			VDesc: optCents(v.DiscountCents), VOutro: optCents(v.OtherCents),
			IndTot: 1,
		},
	}

	sn := &xICMSSN{Orig: it.Origin, CSOSN: it.CSOSN}
	if it.CSOSN == "500" {
		d.Imposto.ICMS.SN500 = sn
	} else {
		d.Imposto.ICMS.SN102 = sn
	}
	if isNT(it.PISCST) {
		d.Imposto.PIS.NT = &xCST{CST: it.PISCST}
	} else {
		d.Imposto.PIS.Outr = &xPISOutr{CST: it.PISCST, VBC: "0.00", PPIS: "0.0000", VPIS: "0.00"}
	}
	if isNT(it.COFINSCST) {
		d.Imposto.COFINS.NT = &xCST{CST: it.COFINSCST}
	} else {
		d.Imposto.COFINS.Outr = &xCOFINSOutr{CST: it.COFINSCST, VBC: "0.00", PCOFINS: "0.0000", VCOFINS: "0.00"}
	}
	return d
}

// isNT reports whether a PIS/COFINS CST goes in the "não tributado" group
// (04 to 09); the others folio issues (49, 99) go in "Outr".
func isNT(cst string) bool {
	switch cst {
	case "04", "05", "06", "07", "08", "09":
		return true
	}
	return false
}

func total(t Totals) xTotal {
	z := "0.00"
	return xTotal{ICMSTot: xICMSTot{
		VBC: z, VICMS: z, VICMSDeson: z, VFCP: z, VBCST: z, VST: z, VFCPST: z, VFCPSTRet: z,
		VProd: FormatCents(t.ProdCents), VFrete: FormatCents(t.FreightCents), VSeg: FormatCents(t.InsuranceCents),
		VDesc: FormatCents(t.DiscountCents), VII: z, VIPI: z, VIPIDevol: z, VPIS: z, VCOFINS: z,
		VOutro: FormatCents(t.OtherCents), VNF: FormatCents(t.NFCents),
	}}
}

// transp writes the freight group. Build only gets here after Validate, which
// refuses a missing Mode.
func transp(tr Transport) xTransp {
	x := xTransp{ModFrete: *tr.Mode}
	if tr.CarrierCNPJ != "" || tr.CarrierName != "" {
		x.Transporta = &xTransporta{CNPJ: tr.CarrierCNPJ, XNome: tr.CarrierName}
	}
	if tr.Volumes > 0 {
		x.Vol = &xVol{QVol: tr.Volumes}
	}
	return x
}

func pag(pays []Payment, change int64) xPag {
	x := xPag{Det: make([]xDetPag, len(pays))}
	for i, p := range pays {
		x.Det[i] = xDetPag{
			IndPag: strconv.Itoa(p.Term), TPag: p.Kind,
			XPag: p.Description, VPag: FormatCents(p.AmountCents),
		}
	}
	if change > 0 {
		x.VTroco = FormatCents(change)
	}
	return x
}

// optCents formats an optional amount: zero leaves the element out, since
// the schema does not accept 0.00 there.
func optCents(c int64) string {
	if c == 0 {
		return ""
	}
	return FormatCents(c)
}

// digits keeps only the digits of s (CEP, phone).
func digits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// The structs below mirror the elements of leiauteNFe_v4.00.xsd that folio
// fills, in the schema's order.

type xNFe struct {
	XMLName xml.Name `xml:"http://www.portalfiscal.inf.br/nfe NFe"`
	Inf     xInfNFe  `xml:"infNFe"`
}

type xInfNFe struct {
	Versao  string    `xml:"versao,attr"`
	ID      string    `xml:"Id,attr"`
	Ide     xIde      `xml:"ide"`
	Emit    xEmit     `xml:"emit"`
	Dest    xDest     `xml:"dest"`
	Det     []xDet    `xml:"det"`
	Total   xTotal    `xml:"total"`
	Transp  xTransp   `xml:"transp"`
	Pag     xPag      `xml:"pag"`
	InfAdic *xInfAdic `xml:"infAdic,omitempty"`
	RespTec *xRespTec `xml:"infRespTec,omitempty"`
}

type xIde struct {
	CUF         int    `xml:"cUF"`
	CNF         string `xml:"cNF"`
	NatOp       string `xml:"natOp"`
	Mod         int    `xml:"mod"`
	Serie       int    `xml:"serie"`
	NNF         int    `xml:"nNF"`
	DhEmi       string `xml:"dhEmi"`
	TpNF        int    `xml:"tpNF"`
	IdDest      int    `xml:"idDest"`
	CMunFG      int    `xml:"cMunFG"`
	TpImp       int    `xml:"tpImp"`
	TpEmis      int    `xml:"tpEmis"`
	CDV         string `xml:"cDV"`
	TpAmb       int    `xml:"tpAmb"`
	FinNFe      int    `xml:"finNFe"`
	IndFinal    int    `xml:"indFinal"`
	IndPres     int    `xml:"indPres"`
	IndIntermed string `xml:"indIntermed,omitempty"`
	ProcEmi     int    `xml:"procEmi"`
	VerProc     string `xml:"verProc"`
}

type xEnder struct {
	XLgr    string `xml:"xLgr"`
	Nro     string `xml:"nro"`
	XCpl    string `xml:"xCpl,omitempty"`
	XBairro string `xml:"xBairro"`
	CMun    int    `xml:"cMun"`
	XMun    string `xml:"xMun"`
	UF      string `xml:"UF"`
	CEP     string `xml:"CEP,omitempty"`
	CPais   int    `xml:"cPais"`
	XPais   string `xml:"xPais"`
	Fone    string `xml:"fone,omitempty"`
}

type xEmit struct {
	CNPJ  string `xml:"CNPJ"`
	XNome string `xml:"xNome"`
	XFant string `xml:"xFant,omitempty"`
	Ender xEnder `xml:"enderEmit"`
	IE    string `xml:"IE"`
	CRT   int    `xml:"CRT"`
}

type xDest struct {
	CNPJ      string `xml:"CNPJ"`
	XNome     string `xml:"xNome"`
	Ender     xEnder `xml:"enderDest"`
	IndIEDest int    `xml:"indIEDest"`
	IE        string `xml:"IE"`
	Email     string `xml:"email,omitempty"`
}

type xDet struct {
	NItem   int      `xml:"nItem,attr"`
	Prod    xProd    `xml:"prod"`
	Imposto xImposto `xml:"imposto"`
}

type xProd struct {
	CProd    string `xml:"cProd"`
	CEAN     string `xml:"cEAN"`
	XProd    string `xml:"xProd"`
	NCM      string `xml:"NCM"`
	CEST     string `xml:"CEST,omitempty"`
	CFOP     string `xml:"CFOP"`
	UCom     string `xml:"uCom"`
	QCom     string `xml:"qCom"`
	VUnCom   string `xml:"vUnCom"`
	VProd    string `xml:"vProd"`
	CEANTrib string `xml:"cEANTrib"`
	UTrib    string `xml:"uTrib"`
	QTrib    string `xml:"qTrib"`
	VUnTrib  string `xml:"vUnTrib"`
	VFrete   string `xml:"vFrete,omitempty"`
	VSeg     string `xml:"vSeg,omitempty"`
	VDesc    string `xml:"vDesc,omitempty"`
	VOutro   string `xml:"vOutro,omitempty"`
	IndTot   int    `xml:"indTot"`
}

type xImposto struct {
	ICMS   xICMS   `xml:"ICMS"`
	PIS    xPIS    `xml:"PIS"`
	COFINS xCOFINS `xml:"COFINS"`
}

type xICMS struct {
	SN102 *xICMSSN `xml:"ICMSSN102,omitempty"`
	SN500 *xICMSSN `xml:"ICMSSN500,omitempty"`
}

type xICMSSN struct {
	Orig  int    `xml:"orig"`
	CSOSN string `xml:"CSOSN"`
}

type xCST struct {
	CST string `xml:"CST"`
}

type xPIS struct {
	NT   *xCST     `xml:"PISNT,omitempty"`
	Outr *xPISOutr `xml:"PISOutr,omitempty"`
}

type xPISOutr struct {
	CST  string `xml:"CST"`
	VBC  string `xml:"vBC"`
	PPIS string `xml:"pPIS"`
	VPIS string `xml:"vPIS"`
}

type xCOFINS struct {
	NT   *xCST        `xml:"COFINSNT,omitempty"`
	Outr *xCOFINSOutr `xml:"COFINSOutr,omitempty"`
}

type xCOFINSOutr struct {
	CST     string `xml:"CST"`
	VBC     string `xml:"vBC"`
	PCOFINS string `xml:"pCOFINS"`
	VCOFINS string `xml:"vCOFINS"`
}

type xTotal struct {
	ICMSTot xICMSTot `xml:"ICMSTot"`
}

type xICMSTot struct {
	VBC        string `xml:"vBC"`
	VICMS      string `xml:"vICMS"`
	VICMSDeson string `xml:"vICMSDeson"`
	VFCP       string `xml:"vFCP"`
	VBCST      string `xml:"vBCST"`
	VST        string `xml:"vST"`
	VFCPST     string `xml:"vFCPST"`
	VFCPSTRet  string `xml:"vFCPSTRet"`
	VProd      string `xml:"vProd"`
	VFrete     string `xml:"vFrete"`
	VSeg       string `xml:"vSeg"`
	VDesc      string `xml:"vDesc"`
	VII        string `xml:"vII"`
	VIPI       string `xml:"vIPI"`
	VIPIDevol  string `xml:"vIPIDevol"`
	VPIS       string `xml:"vPIS"`
	VCOFINS    string `xml:"vCOFINS"`
	VOutro     string `xml:"vOutro"`
	VNF        string `xml:"vNF"`
}

type xTransp struct {
	ModFrete   int          `xml:"modFrete"`
	Transporta *xTransporta `xml:"transporta,omitempty"`
	Vol        *xVol        `xml:"vol,omitempty"`
}

type xTransporta struct {
	CNPJ  string `xml:"CNPJ,omitempty"`
	XNome string `xml:"xNome,omitempty"`
}

type xVol struct {
	QVol int `xml:"qVol"`
}

type xPag struct {
	Det    []xDetPag `xml:"detPag"`
	VTroco string    `xml:"vTroco,omitempty"`
}

type xDetPag struct {
	IndPag string `xml:"indPag"`
	TPag   string `xml:"tPag"`
	XPag   string `xml:"xPag,omitempty"`
	VPag   string `xml:"vPag"`
}

type xInfAdic struct {
	InfCpl string `xml:"infCpl"`
}

type xRespTec struct {
	CNPJ     string `xml:"CNPJ"`
	XContato string `xml:"xContato"`
	Email    string `xml:"email"`
	Fone     string `xml:"fone"`
}
