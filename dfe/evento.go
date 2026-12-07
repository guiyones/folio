package dfe

import (
	"context"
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

// EventResult is the answer of SEFAZ to an event. CStat is 135 or, for a
// cancellation accepted after the deadline, 155. Duplicate means the event
// was already registered, which counts as success. XML is the procEventoNFe,
// the signed event followed by the retEvento; it is nil for a duplicate,
// whose answer is a refusal and not a receipt.
type EventResult struct {
	CStat     string
	Motivo    string
	Protocol  string
	Duplicate bool
	XML       []byte
}

// RejectedError is an event SEFAZ refused.
type RejectedError struct {
	CStat  string
	Motivo string
}

// Error implements the error interface.
func (e *RejectedError) Error() string {
	return fmt.Sprintf("SEFAZ rejeitou o evento (%s): %s", e.CStat, e.Motivo)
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
}

// sendEvent signs e, sends it alone in a lot to the NFeRecepcaoEvento4 at
// url and reads the answer.
func (c *Client) sendEvent(ctx context.Context, url string, e event) (EventResult, error) {
	if !cnpjRE.MatchString(e.cnpj) {
		return EventResult{}, fmt.Errorf("CNPJ %q precisa ter 14 dígitos", e.cnpj)
	}
	if !keyRE.MatchString(e.key) {
		return EventResult{}, fmt.Errorf("chave %q precisa ter 44 dígitos", e.key)
	}

	id := "ID" + e.tipo + e.key + "01"
	evento := fmt.Sprintf(`<evento xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00"><infEvento Id="%s">`+
		`<cOrgao>%d</cOrgao><tpAmb>%d</tpAmb><CNPJ>%s</CNPJ><chNFe>%s</chNFe><dhEvento>%s</dhEvento>`+
		`<tpEvento>%s</tpEvento><nSeqEvento>1</nSeqEvento><verEvento>1.00</verEvento>`+
		`<detEvento versao="1.00">%s</detEvento></infEvento></evento>`,
		id, e.orgao, c.env, e.cnpj, e.key, e.at.In(brazil).Format("2006-01-02T15:04:05-07:00"), e.tipo, e.det)

	signed, err := SignEnveloped([]byte(evento), id, c.cert)
	if err != nil {
		return EventResult{}, fmt.Errorf("assinando o evento: %w", err)
	}

	lote := fmt.Sprintf(`<envEvento xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00"><idLote>%d</idLote>%s</envEvento>`,
		newIDLote(), signed)
	body := `<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4">` + lote + `</nfeDadosMsg>`

	data, err := c.call(ctx, url, eventoAction, []byte(body))
	if err != nil {
		return EventResult{}, fmt.Errorf("NFeRecepcaoEvento: %w", err)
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
		return EventResult{}, fmt.Errorf("lendo retEnvEvento: %w", err)
	}
	if !found {
		return EventResult{}, fmt.Errorf("a resposta não tem retEnvEvento")
	}

	if cStat := strings.TrimSpace(ret.CStat); cStat != CStatLoteProcessado {
		return EventResult{}, &RejectedError{CStat: cStat, Motivo: strings.TrimSpace(ret.XMotivo)}
	}

	// chNFe and tpEvento are optional in the retEvento. When they come,
	// they have to be the ones sent, whatever the cStat: a refusal or a
	// duplicate of another event is not about e either.
	if key := strings.TrimSpace(ret.Inf.ChNFe); key != "" && key != e.key {
		return EventResult{}, fmt.Errorf("o retEvento é da chave %q, e o evento enviado é da chave %s", key, e.key)
	}
	if tipo := strings.TrimSpace(ret.Inf.Tipo); tipo != "" && tipo != e.tipo {
		return EventResult{}, fmt.Errorf("o retEvento é do evento %q, e o enviado é o %s", tipo, e.tipo)
	}

	r := EventResult{
		CStat:    strings.TrimSpace(ret.Inf.CStat),
		Motivo:   strings.TrimSpace(ret.Inf.XMotivo),
		Protocol: strings.TrimSpace(ret.Inf.NProt),
	}
	switch {
	case r.CStat == CStatEventoOK, slices.Contains(e.ok, r.CStat):
	case r.CStat == CStatEventoDup:
		r.Duplicate = true
		return r, nil
	default:
		return EventResult{}, &RejectedError{CStat: r.CStat, Motivo: r.Motivo}
	}

	retEvento, err := rawElement(data, "retEvento")
	if err != nil {
		return EventResult{}, err
	}
	r.XML = []byte(`<procEventoNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00">` + string(signed) + string(retEvento) + `</procEventoNFe>`)

	return r, nil
}
