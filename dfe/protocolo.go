package dfe

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const consultaAction = "http://www.portalfiscal.inf.br/nfe/wsdl/NFeConsultaProtocolo4/nfeConsultaNF"

// cStatNaoConsta is the lookup answer for a key SEFAZ does not have.
const cStatNaoConsta = "217"

// ErrConsulta is returned by ConsultaProtocolo when SEFAZ answered without
// a protNFe and with a status other than 217, 108 or 109 (such as 226, UF
// do emitente diverge). It says nothing about the note: the lookup failed.
var ErrConsulta = errors.New("a SEFAZ não respondeu pela nota")

// xmlProt is the part of protNFe the result needs.
type xmlProt struct {
	ChNFe    string `xml:"infProt>chNFe"`
	DhRecbto string `xml:"infProt>dhRecbto"`
	NProt    string `xml:"infProt>nProt"`
	CStat    string `xml:"infProt>cStat"`
	XMotivo  string `xml:"infProt>xMotivo"`
}

// ConsultaProtocolo asks the authorizer about the note key, whose signed
// XML is signed, and returns the result of its protNFe. A cancelled note
// (101 or 151) gives OutcomeCancelled, with the status of the lookup and
// the protocol and nfeProc of its authorization; the events the answer
// carries are not read. A key SEFAZ does not have gives OutcomeNotFound,
// and 108 and 109 OutcomeUnavailable. Any other answer without protNFe is
// an error wrapping ErrConsulta.
func (c *Client) ConsultaProtocolo(ctx context.Context, signed []byte, key string) (AuthResult, error) {
	if c.auth == nil {
		return AuthResult{}, ErrNoAuthorizer
	}
	nfe, noteKey, err := noteOf(signed)
	if err != nil {
		return AuthResult{}, err
	}
	if key != noteKey {
		return AuthResult{}, fmt.Errorf("a chave %q não é a da nota assinada (%s)", key, noteKey)
	}

	msg := fmt.Sprintf(`<consSitNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00">`+
		`<tpAmb>%d</tpAmb><xServ>CONSULTAR</xServ><chNFe>%s</chNFe></consSitNFe>`, c.env, key)
	body := `<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeConsultaProtocolo4">` + msg + `</nfeDadosMsg>`

	data, err := c.call(ctx, c.auth.ConsultaProtocolo, consultaAction, []byte(body))
	if err != nil {
		return AuthResult{}, fmt.Errorf("NFeConsultaProtocolo4: %w", err)
	}

	var ret struct {
		CStat   string   `xml:"cStat"`
		XMotivo string   `xml:"xMotivo"`
		Prot    *xmlProt `xml:"protNFe"`
	}
	found, err := decodeFirst(data, "retConsSitNFe", &ret)
	if err != nil {
		return AuthResult{}, fmt.Errorf("NFeConsultaProtocolo4: lendo retConsSitNFe: %w", err)
	}
	if !found {
		return AuthResult{}, errors.New("NFeConsultaProtocolo4: a resposta não tem retConsSitNFe")
	}

	if cStat := strings.TrimSpace(ret.CStat); isCancelled(cStat) {
		r := AuthResult{Outcome: OutcomeCancelled, CStat: cStat, Motivo: strings.TrimSpace(ret.XMotivo)}
		if ret.Prot == nil {
			return r, nil
		}
		// The protNFe is still the one of the authorization (100 or 150):
		// the cancellation only shows in the status of the lookup.
		auth, err := protResult(data, nfe, key, *ret.Prot)
		if err != nil {
			return AuthResult{}, fmt.Errorf("NFeConsultaProtocolo4: %w", err)
		}
		r.Protocol, r.At = auth.Protocol, auth.At
		if auth.Outcome == OutcomeAuthorized {
			r.ProcXML = auth.ProcXML
		}
		return r, nil
	}

	if ret.Prot != nil {
		r, err := protResult(data, nfe, key, *ret.Prot)
		if err != nil {
			return AuthResult{}, fmt.Errorf("NFeConsultaProtocolo4: %w", err)
		}
		return r, nil
	}

	r := AuthResult{CStat: strings.TrimSpace(ret.CStat), Motivo: strings.TrimSpace(ret.XMotivo)}
	switch r.CStat {
	case cStatNaoConsta:
		r.Outcome = OutcomeNotFound
	case cStatParalisadoMomento, cStatParalisadoSemPrev:
		r.Outcome = OutcomeUnavailable
	default:
		if o := protOutcome(r.CStat); o == OutcomeAuthorized || o == OutcomeDenied {
			return AuthResult{}, fmt.Errorf("NFeConsultaProtocolo4: %w: situação %s sem protNFe", ErrConsulta, r.CStat)
		}
		return AuthResult{}, fmt.Errorf("NFeConsultaProtocolo4: %w: %s: %s", ErrConsulta, r.CStat, r.Motivo)
	}
	return r, nil
}

// NotReceived reports whether cStat, the last answer about a note, says
// SEFAZ does not have it: the lookup did not find the key (217) or the
// service is down (108, 109). Such a note can be sent again with the same
// key.
func NotReceived(cStat string) bool {
	switch cStat {
	case cStatNaoConsta, cStatParalisadoMomento, cStatParalisadoSemPrev:
		return true
	}
	return false
}

// cStat of the protNFe of an authorized note: on time and late.
const (
	cStatAutorizado          = "100"
	cStatAutorizadoForaPrazo = "150"
)

// cStat of the lookup of a cancelled note: on time and late.
const (
	cStatCancelado          = "101"
	cStatCanceladoForaPrazo = "151"
)

// isCancelled reports whether cStat, of a retConsSitNFe, is of a cancelled
// note.
func isCancelled(cStat string) bool {
	return cStat == cStatCancelado || cStat == cStatCanceladoForaPrazo
}

// IsAuthorized reports whether cStat, of a protNFe, is of an authorized
// note.
func IsAuthorized(cStat string) bool {
	return cStat == cStatAutorizado || cStat == cStatAutorizadoForaPrazo
}

// protOutcome maps the cStat of a protNFe.
func protOutcome(cStat string) Outcome {
	if IsAuthorized(cStat) {
		return OutcomeAuthorized
	}
	switch cStat {
	case "110", "301", "302", "303":
		return OutcomeDenied
	case "204":
		return OutcomeDuplicate
	case "539":
		return OutcomeNumberUsed
	case cStatParalisadoMomento, cStatParalisadoSemPrev:
		return OutcomeUnavailable
	}
	return OutcomeRejected
}

// protResult turns the protNFe p of the answer data about the note nfe
// into a result. When the note was authorized or denied, ProcXML joins
// nfe and the protNFe, copied byte for byte because SEFAZ signs it.
func protResult(data, nfe []byte, key string, p xmlProt) (AuthResult, error) {
	if ch := strings.TrimSpace(p.ChNFe); ch != key {
		return AuthResult{}, fmt.Errorf("o protNFe é da chave %q, não da nota %s", ch, key)
	}

	r := AuthResult{
		CStat:    strings.TrimSpace(p.CStat),
		Motivo:   strings.TrimSpace(p.XMotivo),
		Protocol: strings.TrimSpace(p.NProt),
	}
	r.Outcome = protOutcome(r.CStat)
	// An unreadable dhRecbto leaves At zero: the outcome, signed by SEFAZ in
	// the protNFe, matters more than the time.
	if at, err := time.Parse(time.RFC3339, strings.TrimSpace(p.DhRecbto)); err == nil {
		r.At = at
	}

	if r.Outcome == OutcomeAuthorized || r.Outcome == OutcomeDenied {
		prot, err := rawElement(data, "protNFe")
		if err != nil {
			return AuthResult{}, err
		}
		r.ProcXML = []byte(`<nfeProc xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00">` + string(nfe) + string(prot) + `</nfeProc>`)
	}
	return r, nil
}
