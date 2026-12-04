package dfetest

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"strings"
)

// ZipDoc is a document a fake NFeDistribuicaoDFe answer carries.
type ZipDoc struct {
	NSU    int64
	Schema string
	XML    string
}

// DistResponse builds a SOAP answer of NFeDistribuicaoDFe, compressing each
// document as SEFAZ does (gzip, then base64).
func DistResponse(cStat, motivo string, ult, max int64, docs ...ZipDoc) []byte {
	var lote strings.Builder
	if len(docs) > 0 {
		lote.WriteString("<loteDistDFeInt>")
		for _, d := range docs {
			fmt.Fprintf(&lote, `<docZip NSU="%015d" schema="%s">%s</docZip>`, d.NSU, d.Schema, zip(d.XML))
		}
		lote.WriteString("</loteDistDFeInt>")
	}

	ret := fmt.Sprintf(`<retDistDFeInt xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.01">`+
		`<tpAmb>2</tpAmb><verAplic>1.0.0</verAplic><cStat>%s</cStat><xMotivo>%s</xMotivo>`+
		`<dhResp>2026-10-24T10:00:00-03:00</dhResp><ultNSU>%015d</ultNSU><maxNSU>%015d</maxNSU>%s</retDistDFeInt>`,
		cStat, motivo, ult, max, lote.String())

	return Envelope(`<nfeDistDFeInteresseResponse xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeDistribuicaoDFe">` +
		`<nfeDistDFeInteresseResult>` + ret + `</nfeDistDFeInteresseResult></nfeDistDFeInteresseResponse>`)
}

// Fault builds a SOAP 1.2 Fault.
func Fault(code, reason string) []byte {
	return Envelope(`<soap:Fault><soap:Code><soap:Value>` + code + `</soap:Value></soap:Code>` +
		`<soap:Reason><soap:Text xml:lang="pt">` + reason + `</soap:Text></soap:Reason></soap:Fault>`)
}

// Envelope wraps body in a SOAP 1.2 envelope.
func Envelope(body string) []byte {
	return []byte(`<?xml version="1.0" encoding="utf-8"?>` +
		`<soap:Envelope xmlns:soap="http://www.w3.org/2003/05/soap-envelope"><soap:Body>` +
		body + `</soap:Body></soap:Envelope>`)
}

func zip(s string) string {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	// Writing to a bytes.Buffer never fails.
	_, _ = zw.Write([]byte(s))
	_ = zw.Close()
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// ProtNFe builds the protNFe SEFAZ returns for the note key, as the
// authorization answers and the protocol lookup carry it.
func ProtNFe(key, cStat, motivo, nProt string) string {
	return `<protNFe versao="4.00"><infProt Id="ID` + nProt + `"><tpAmb>2</tpAmb><verAplic>PR-v4_0</verAplic>` +
		`<chNFe>` + key + `</chNFe><dhRecbto>2026-12-03T10:30:05-03:00</dhRecbto><nProt>` + nProt + `</nProt>` +
		`<digVal>c2VmYXpmYWtlZGlnZXN0dmFsdWU=</digVal><cStat>` + cStat + `</cStat><xMotivo>` + motivo + `</xMotivo>` +
		`</infProt></protNFe>`
}

// AutorizacaoResponse builds a SOAP answer of NFeAutorizacao4 (retEnviNFe)
// with the lot cStat. nRec, when given, goes in infRec, as in an
// asynchronous answer (103); prot, when given, follows, as in a synchronous
// one (104).
func AutorizacaoResponse(cStat, motivo, nRec, prot string) []byte {
	var rec string
	if nRec != "" {
		rec = `<infRec><nRec>` + nRec + `</nRec><tMed>1</tMed></infRec>`
	}
	return Envelope(`<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeAutorizacao4">` +
		`<retEnviNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00"><tpAmb>2</tpAmb><verAplic>PR-v4_0</verAplic>` +
		`<cStat>` + cStat + `</cStat><xMotivo>` + motivo + `</xMotivo><cUF>41</cUF>` +
		`<dhRecbto>2026-12-03T10:30:04-03:00</dhRecbto>` + rec + prot + `</retEnviNFe></nfeResultMsg>`)
}

// RetAutorizacaoResponse builds a SOAP answer of NFeRetAutorizacao4
// (retConsReciNFe) for the receipt nRec, with prot after the lot status.
func RetAutorizacaoResponse(cStat, motivo, nRec, prot string) []byte {
	return Envelope(`<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRetAutorizacao4">` +
		`<retConsReciNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00"><tpAmb>2</tpAmb><verAplic>PR-v4_0</verAplic>` +
		`<nRec>` + nRec + `</nRec><cStat>` + cStat + `</cStat><xMotivo>` + motivo + `</xMotivo><cUF>41</cUF>` +
		`<dhRecbto>2026-12-03T10:30:06-03:00</dhRecbto>` + prot + `</retConsReciNFe></nfeResultMsg>`)
}

// ConsultaResponse builds a SOAP answer of NFeConsultaProtocolo4
// (retConsSitNFe) for key, with prot and then extra (such as a
// procEventoNFe) after the status.
func ConsultaResponse(cStat, motivo, key, prot, extra string) []byte {
	return Envelope(`<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeConsultaProtocolo4">` +
		`<retConsSitNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00"><tpAmb>2</tpAmb><verAplic>PR-v4_0</verAplic>` +
		`<cStat>` + cStat + `</cStat><xMotivo>` + motivo + `</xMotivo><cUF>41</cUF>` +
		`<dhRecbto>2026-12-03T11:00:00-03:00</dhRecbto><chNFe>` + key + `</chNFe>` + prot + extra +
		`</retConsSitNFe></nfeResultMsg>`)
}
