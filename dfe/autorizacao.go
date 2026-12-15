package dfe

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Outcome is what an authorization answer means for the note.
type Outcome int

// Outcomes of Autorizar, RetAutorizacao and ConsultaProtocolo, from the
// cStat SEFAZ returns.
const (
	OutcomeAuthorized  Outcome = iota + 1 // 100, 150
	OutcomeDenied                         // 110, 301, 302, 303
	OutcomeRejected                       // qualquer outra recusa da nota ou do lote
	OutcomePending                        // 103: lote recebido, buscar pelo recibo
	OutcomeDuplicate                      // 204: já existe nota com esta chave
	OutcomeNumberUsed                     // 539: número já usado com outra chave
	OutcomeUnavailable                    // 108, 109: SEFAZ fora do ar
	OutcomeNotFound                       // 217: a consulta não achou a chave
	OutcomeCancelled                      // 101, 151: a consulta achou a nota cancelada
)

// AuthResult is the answer of SEFAZ about one note. CStat and Motivo are the
// ones of the protNFe when the answer carries one, otherwise of the lot or
// lookup. At is the dhRecbto of the protNFe. ProcXML is the nfeProc, the
// signed note followed by the protNFe, only when OutcomeAuthorized or
// OutcomeDenied.
//
// OutcomeCancelled, which only a lookup gives, is the exception: CStat and
// Motivo are the ones of the lookup (101 or 151), while Protocol, At and
// ProcXML are the ones of the authorization the note had, when the answer
// carries its protNFe.
type AuthResult struct {
	Outcome                         Outcome
	CStat, Motivo, Protocol, Recibo string
	At                              time.Time
	ProcXML                         []byte
}

// cStat values of the lot in NFeAutorizacao4 and NFeRetAutorizacao4.
const (
	cStatLoteRecebido      = "103"
	cStatLoteProcessado    = "104"
	cStatLoteProcessando   = "105"
	cStatParalisadoMomento = "108"
	cStatParalisadoSemPrev = "109"
)

const (
	autorizacaoAction    = "http://www.portalfiscal.inf.br/nfe/wsdl/NFeAutorizacao4/nfeAutorizacaoLote"
	retAutorizacaoAction = "http://www.portalfiscal.inf.br/nfe/wsdl/NFeRetAutorizacao4/nfeRetAutorizacaoLote"
)

// ErrRecibo is returned by RetAutorizacao when SEFAZ could not answer about
// the receipt (such as 106, lote não localizado). It says nothing about the
// note: ask with ConsultaProtocolo before reusing its number.
var ErrRecibo = errors.New("a SEFAZ não respondeu pelo recibo")

// reciboRE matches nRec, the 15 digits of a lot receipt.
var reciboRE = regexp.MustCompile(`^[0-9]{15}$`)

// retLote is what retEnviNFe and retConsReciNFe have in common.
type retLote struct {
	CStat   string   `xml:"cStat"`
	XMotivo string   `xml:"xMotivo"`
	NRec    string   `xml:"nRec"`        // retConsReciNFe
	InfRec  string   `xml:"infRec>nRec"` // retEnviNFe, asynchronous
	Prot    *xmlProt `xml:"protNFe"`
}

// Autorizar sends the signed note (from SignNFe) to the authorizer in a
// synchronous lot of one. A lot processed at once (104) gives the result of
// the protNFe; a lot only received (103) gives OutcomePending with the
// receipt, to ask for with RetAutorizacao. Transport errors, SOAP Faults and unreadable
// answers come back as error.
func (c *Client) Autorizar(ctx context.Context, signed []byte) (AuthResult, error) {
	if c.auth == nil {
		return AuthResult{}, ErrNoAuthorizer
	}
	nfe, key, err := noteOf(signed)
	if err != nil {
		return AuthResult{}, err
	}

	msg := fmt.Sprintf(`<enviNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00"><idLote>%d</idLote>`+
		`<indSinc>1</indSinc>%s</enviNFe>`, newIDLote(), nfe)
	body := `<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeAutorizacao4">` + msg + `</nfeDadosMsg>`

	data, err := c.call(ctx, c.auth.Autorizacao, autorizacaoAction, []byte(body))
	if err != nil {
		return AuthResult{}, fmt.Errorf("NFeAutorizacao4: %w", err)
	}

	var ret retLote
	found, err := decodeFirst(data, "retEnviNFe", &ret)
	if err != nil {
		return AuthResult{}, fmt.Errorf("NFeAutorizacao4: lendo retEnviNFe: %w", err)
	}
	if !found {
		return AuthResult{}, errors.New("NFeAutorizacao4: a resposta não tem retEnviNFe")
	}

	r, err := loteResult(data, nfe, key, ret, strings.TrimSpace(ret.InfRec), cStatLoteRecebido)
	if err != nil {
		return AuthResult{}, fmt.Errorf("NFeAutorizacao4: %w", err)
	}
	return r, nil
}

// RetAutorizacao asks for the result of the lot with receipt recibo, which
// carried the signed note. A lot still being processed (105) gives OutcomePending
// again; 108 and 109 OutcomeUnavailable. Any other lot status means SEFAZ
// could not answer about the receipt and comes back as an error wrapping
// ErrRecibo, so the caller asks with ConsultaProtocolo instead of reusing
// the number.
func (c *Client) RetAutorizacao(ctx context.Context, signed []byte, recibo string) (AuthResult, error) {
	if c.auth == nil {
		return AuthResult{}, ErrNoAuthorizer
	}
	if !reciboRE.MatchString(recibo) {
		return AuthResult{}, fmt.Errorf("recibo %q precisa ter 15 dígitos", recibo)
	}
	nfe, key, err := noteOf(signed)
	if err != nil {
		return AuthResult{}, err
	}

	msg := fmt.Sprintf(`<consReciNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00">`+
		`<tpAmb>%d</tpAmb><nRec>%s</nRec></consReciNFe>`, c.env, recibo)
	body := `<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRetAutorizacao4">` + msg + `</nfeDadosMsg>`

	data, err := c.call(ctx, c.auth.RetAutorizacao, retAutorizacaoAction, []byte(body))
	if err != nil {
		return AuthResult{}, fmt.Errorf("NFeRetAutorizacao4: %w", err)
	}

	var ret retLote
	found, err := decodeFirst(data, "retConsReciNFe", &ret)
	if err != nil {
		return AuthResult{}, fmt.Errorf("NFeRetAutorizacao4: lendo retConsReciNFe: %w", err)
	}
	if !found {
		return AuthResult{}, errors.New("NFeRetAutorizacao4: a resposta não tem retConsReciNFe")
	}

	// A lot status other than these is a failure of the receipt lookup (106
	// lote não localizado, 248, 656...), not a refusal of the note.
	switch cStat := strings.TrimSpace(ret.CStat); cStat {
	case cStatLoteProcessado, cStatLoteProcessando, cStatParalisadoMomento, cStatParalisadoSemPrev:
	default:
		return AuthResult{}, fmt.Errorf("NFeRetAutorizacao4: %w: lote %s: %s", ErrRecibo, cStat, strings.TrimSpace(ret.XMotivo))
	}

	nRec := strings.TrimSpace(ret.NRec)
	if nRec == "" {
		nRec = recibo
	}
	r, err := loteResult(data, nfe, key, ret, nRec, cStatLoteProcessando)
	if err != nil {
		return AuthResult{}, fmt.Errorf("NFeRetAutorizacao4: %w", err)
	}
	return r, nil
}

// loteResult reads the lot status: 104 gives the result of the protNFe,
// pending (103 when sending, 105 when asking) gives OutcomePending with the
// receipt, 108 and 109 OutcomeUnavailable, and anything else OutcomeRejected
// (RetAutorizacao turns the other statuses into ErrRecibo before).
func loteResult(data, nfe []byte, key string, ret retLote, recibo, pending string) (AuthResult, error) {
	cStat := strings.TrimSpace(ret.CStat)
	r := AuthResult{CStat: cStat, Motivo: strings.TrimSpace(ret.XMotivo), Recibo: recibo}

	switch cStat {
	case cStatLoteProcessado:
		if ret.Prot == nil {
			return AuthResult{}, errors.New("lote processado (104) sem protNFe")
		}
		p, err := protResult(data, nfe, key, *ret.Prot)
		if err != nil {
			return AuthResult{}, err
		}
		p.Recibo = recibo
		return p, nil
	case pending:
		if recibo == "" {
			return AuthResult{}, fmt.Errorf("lote pendente (%s) sem recibo", cStat)
		}
		r.Outcome = OutcomePending
	case cStatParalisadoMomento, cStatParalisadoSemPrev:
		r.Outcome = OutcomeUnavailable
	default:
		r.Outcome = OutcomeRejected
	}
	return r, nil
}

// noteOf returns the <NFe> element of signed, without an XML declaration
// that may precede it, and the access key in its infNFe Id.
func noteOf(signed []byte) ([]byte, string, error) {
	nfe, err := rawElement(signed, "NFe")
	if err != nil {
		return nil, "", fmt.Errorf("nota assinada: %w", err)
	}
	var inf struct {
		ID string `xml:"Id,attr"`
	}
	found, err := decodeFirst(nfe, "infNFe", &inf)
	if err != nil {
		return nil, "", fmt.Errorf("nota assinada: lendo infNFe: %w", err)
	}
	key, ok := strings.CutPrefix(inf.ID, "NFe")
	if !found || !ok || !keyRE.MatchString(key) {
		return nil, "", fmt.Errorf("nota assinada: infNFe sem Id NFe seguido da chave (Id %q)", inf.ID)
	}
	return nfe, key, nil
}

// NoteKey returns the access key in the infNFe Id of the signed note.
func NoteKey(signed []byte) (string, error) {
	_, key, err := noteOf(signed)
	return key, err
}

// NoteEnv returns the environment in the tpAmb of the signed note, the one
// it was built for and must be sent to.
func NoteEnv(signed []byte) (Env, error) {
	nfe, _, err := noteOf(signed)
	if err != nil {
		return 0, err
	}
	var ide struct {
		TpAmb string `xml:"tpAmb"`
	}
	found, err := decodeFirst(nfe, "ide", &ide)
	if err != nil {
		return 0, fmt.Errorf("nota assinada: lendo ide: %w", err)
	}
	switch tpAmb := strings.TrimSpace(ide.TpAmb); {
	case !found || tpAmb == "":
		return 0, errors.New("nota assinada: ide sem tpAmb")
	case tpAmb == "1":
		return Production, nil
	case tpAmb == "2":
		return Homologation, nil
	default:
		return 0, fmt.Errorf("nota assinada: tpAmb %q não é 1 nem 2", tpAmb)
	}
}
