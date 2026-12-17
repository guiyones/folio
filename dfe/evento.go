package dfe

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// cStat values of NFeRecepcaoEvento.
const (
	CStatLoteProcessado = "128" // lote de evento processado
	CStatEventoOK       = "135" // evento registrado e vinculado a NF-e
	CStatEventoLate     = "155" // cancelamento homologado fora de prazo
	CStatEventoDup      = "573" // duplicidade de evento: already sent
)

const eventoAction = "http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4/nfeRecepcaoEvento"

// cOrgaoAN is the Ambiente Nacional, where the recipient events go.
const cOrgaoAN = 91

// brazil is the offset SEFAZ expects in dhEvento. Brazil has had no daylight
// saving time since 2019.
var brazil = time.FixedZone("BRT", -3*60*60)

// EventOutcome is what an answer of NFeRecepcaoEvento means for the event
// sent. The caller decides by it and never reads a cStat.
type EventOutcome int

// Outcomes of an event, in an EventResult or in a RejectedError.
const (
	EventOutcomeRegistered EventOutcome = iota + 1 // 135, 155: registrado, com o recibo
	EventOutcomeAlready                            // 573, ou 218 no cancelamento: já estava lá, sem recibo
	EventOutcomeUnanswered                         // 108, 109, lote recusado inteiro: nada foi dito do evento
	EventOutcomeRefused                            // qualquer outra recusa
)

// EventResult is the answer of SEFAZ to an event. CStat is 135 or, for a
// cancellation accepted after the deadline, 155, and Outcome is
// EventOutcomeRegistered. EventOutcomeAlready means the event was already
// registered (573), which counts as success. XML is the
// procEventoNFe, the signed event followed by the retEvento; it is nil for
// a duplicate, whose answer is a refusal and not a receipt.
type EventResult struct {
	Outcome  EventOutcome
	CStat    string
	Motivo   string
	Protocol string
	XML      []byte
}

// RejectedError is an answer of SEFAZ that does not register the event.
// Outcome says which kind: EventOutcomeRefused, the retEvento refused the
// event; EventOutcomeUnanswered, nothing was said about it (the service is
// down, the lot was refused as a whole, or it came without the cStat of
// the event), so it may or may not be registered; EventOutcomeAlready, what
// the event asks for is already done.
type RejectedError struct {
	Outcome EventOutcome
	CStat   string
	Motivo  string
}

// Error implements the error interface.
func (e *RejectedError) Error() string {
	return fmt.Sprintf("SEFAZ rejeitou o evento (%s): %s", e.CStat, e.Motivo)
}

// NotSentError is what stopped an event before it left for SEFAZ: the
// request is invalid, the Client has no authorizer or the signature failed.
// Unlike a failure to reach SEFAZ, it leaves no doubt: the event is not
// there, and sending the same request again fails the same way. Its
// message is the one of Err.
type NotSentError struct {
	Err error
}

// Error implements the error interface.
func (e *NotSentError) Error() string { return e.Err.Error() }

// Unwrap gives Err to errors.Is and errors.As.
func (e *NotSentError) Unwrap() error { return e.Err }

// notSent wraps the error of a check made before the event is sent.
func notSent(format string, args ...any) error {
	return &NotSentError{Err: fmt.Errorf(format, args...)}
}

// Ciencia sends the Ciência da Operação (event 210210) for the note key on
// behalf of cnpj, the recipient. It releases the full XML of a note that
// only came as a summary.
func (c *Client) Ciencia(ctx context.Context, cnpj, key string, at time.Time) (EventResult, error) {
	return c.sendEvent(ctx, c.endpoints.RecepcaoEvento, event{
		orgao: cOrgaoAN,
		cnpj:  cnpj,
		key:   key,
		tipo:  EventCiencia,
		at:    at,
		det:   `<descEvento>Ciencia da Operacao</descEvento>`,
	})
}

// event is what changes from one event to another. All of them are the
// first of their type for the note (nSeqEvento 1) and use version 1.00.
type event struct {
	orgao int    // cOrgao: who registers it, a state or the Ambiente Nacional
	cnpj  string // the author
	key   string
	tipo  string // tpEvento
	at    time.Time
	det   string   // the children of detEvento, already escaped
	ok    []string // cStat that mean registered, besides 135
	done  []string // cStat of a refusal that mean it is already done, besides 573
}

// rejected is the RejectedError of the answer cStat to e, with what it
// means for the event.
func (e event) rejected(cStat, motivo string) *RejectedError {
	outcome := EventOutcomeRefused
	switch {
	case cStat == cStatParalisadoMomento, cStat == cStatParalisadoSemPrev:
		outcome = EventOutcomeUnanswered
	case slices.Contains(e.done, cStat):
		outcome = EventOutcomeAlready
	}
	return &RejectedError{Outcome: outcome, CStat: cStat, Motivo: motivo}
}

// sendEvent signs e, sends it alone in a lot to the NFeRecepcaoEvento4 at
// url and reads the answer. What fails before the call is a NotSentError.
func (c *Client) sendEvent(ctx context.Context, url string, e event) (EventResult, error) {
	if !cnpjRE.MatchString(e.cnpj) {
		return EventResult{}, notSent("CNPJ %q precisa ter 14 dígitos", e.cnpj)
	}
	if !keyRE.MatchString(e.key) {
		return EventResult{}, notSent("chave %q precisa ter 44 dígitos", e.key)
	}

	id := "ID" + e.tipo + e.key + "01"
	evento := fmt.Sprintf(`<evento xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00"><infEvento Id="%s">`+
		`<cOrgao>%d</cOrgao><tpAmb>%d</tpAmb><CNPJ>%s</CNPJ><chNFe>%s</chNFe><dhEvento>%s</dhEvento>`+
		`<tpEvento>%s</tpEvento><nSeqEvento>1</nSeqEvento><verEvento>1.00</verEvento>`+
		`<detEvento versao="1.00">%s</detEvento></infEvento></evento>`,
		id, e.orgao, c.env, e.cnpj, e.key, e.at.In(brazil).Format("2006-01-02T15:04:05-07:00"), e.tipo, e.det)

	signed, err := SignEnveloped([]byte(evento), id, c.cert)
	if err != nil {
		return EventResult{}, notSent("assinando o evento: %w", err)
	}

	lote := fmt.Sprintf(`<envEvento xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00"><idLote>%d</idLote>%s</envEvento>`,
		newIDLote(), signed)
	body := `<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4">` + lote + `</nfeDadosMsg>`

	data, err := c.call(ctx, url, eventoAction, []byte(body))
	if err != nil {
		return EventResult{}, fmt.Errorf("NFeRecepcaoEvento4: %w", err)
	}

	return parseEventReturn(data, signed, e)
}

// parseEventReturn reads the retEnvEvento in data, the answer to e, sent as
// signed. A retEvento that registers another note or another type of event
// is an error and not a refusal: SEFAZ said nothing about e.
func parseEventReturn(data, signed []byte, e event) (EventResult, error) {
	var ret struct {
		CStat   string `xml:"cStat"`
		XMotivo string `xml:"xMotivo"`
		Inf     struct {
			CStat   string `xml:"cStat"`
			XMotivo string `xml:"xMotivo"`
			NProt   string `xml:"nProt"`
			ChNFe   string `xml:"chNFe"`
			Tipo    string `xml:"tpEvento"`
		} `xml:"retEvento>infEvento"`
	}
	found, err := decodeFirst(data, "retEnvEvento", &ret)
	if err != nil {
		return EventResult{}, fmt.Errorf("NFeRecepcaoEvento4: lendo retEnvEvento: %w", err)
	}
	if !found {
		return EventResult{}, errors.New("NFeRecepcaoEvento4: a resposta não tem retEnvEvento")
	}

	if cStat := strings.TrimSpace(ret.CStat); cStat != CStatLoteProcessado {
		// The lot was refused as a whole: no retEvento, nothing about e.
		return EventResult{}, &RejectedError{Outcome: EventOutcomeUnanswered, CStat: cStat, Motivo: strings.TrimSpace(ret.XMotivo)}
	}
	if strings.TrimSpace(ret.Inf.CStat) == "" {
		// A processed lot that does not bring the answer to the event.
		return EventResult{}, &RejectedError{
			Outcome: EventOutcomeUnanswered, CStat: CStatLoteProcessado, Motivo: strings.TrimSpace(ret.XMotivo),
		}
	}

	// chNFe and tpEvento are optional in the retEvento. When they come,
	// they have to be the ones sent, whatever the cStat: a refusal or a
	// duplicate of another event is not about e either.
	if key := strings.TrimSpace(ret.Inf.ChNFe); key != "" && key != e.key {
		return EventResult{}, fmt.Errorf("NFeRecepcaoEvento4: o retEvento é da chave %q, e o evento enviado é da chave %s", key, e.key)
	}
	if tipo := strings.TrimSpace(ret.Inf.Tipo); tipo != "" && tipo != e.tipo {
		return EventResult{}, fmt.Errorf("NFeRecepcaoEvento4: o retEvento é do evento %q, e o enviado é o %s", tipo, e.tipo)
	}

	r := EventResult{
		Outcome:  EventOutcomeRegistered,
		CStat:    strings.TrimSpace(ret.Inf.CStat),
		Motivo:   strings.TrimSpace(ret.Inf.XMotivo),
		Protocol: strings.TrimSpace(ret.Inf.NProt),
	}
	switch {
	case r.CStat == CStatEventoOK, slices.Contains(e.ok, r.CStat):
	case r.CStat == CStatEventoDup:
		r.Outcome = EventOutcomeAlready
		return r, nil
	default:
		return EventResult{}, e.rejected(r.CStat, r.Motivo)
	}

	retEvento, err := rawElement(data, "retEvento")
	if err != nil {
		return EventResult{}, fmt.Errorf("NFeRecepcaoEvento4: %w", err)
	}
	r.XML = []byte(`<procEventoNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00">` + string(signed) + string(retEvento) + `</procEventoNFe>`)

	return r, nil
}
