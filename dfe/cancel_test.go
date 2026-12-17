package dfe_test

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
)

const justification = "Pedido cancelado pelo cliente"

// cancelReturn is the answer of the authorizer of PR to a cancellation.
func cancelReturn(lote, cStat, motivo string) []byte {
	return dfetest.Envelope(`<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4">` +
		`<retEnvEvento xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00"><idLote>1</idLote><tpAmb>2</tpAmb>` +
		`<verAplic>PR-v4_0</verAplic><cOrgao>41</cOrgao><cStat>` + lote + `</cStat><xMotivo>Lote de evento processado</xMotivo>` +
		`<retEvento versao="1.00"><infEvento><tpAmb>2</tpAmb><verAplic>PR-v4_0</verAplic><cOrgao>41</cOrgao>` +
		`<cStat>` + cStat + `</cStat><xMotivo>` + motivo + `</xMotivo><chNFe>` + key + `</chNFe>` +
		`<tpEvento>110111</tpEvento><xEvento>Cancelamento</xEvento><nSeqEvento>1</nSeqEvento>` +
		`<dhRegEvento>2026-12-05T10:00:01-03:00</dhRegEvento><nProt>141260000054321</nProt></infEvento></retEvento>` +
		`</retEnvEvento></nfeResultMsg>`)
}

// cancelClient returns a client with two fake SEFAZ: the authorizer, which
// answers with h, and the Ambiente Nacional, which must not be called.
func cancelClient(t *testing.T, h dfetest.Handler) (c *dfe.Client, auth, an *dfetest.Server, cert *dfe.Certificate) {
	t.Helper()

	auth = dfetest.NewServer(t, h)
	an = dfetest.NewServer(t, answer(dfetest.Fault("soap:Receiver", "o cancelamento não vai ao Ambiente Nacional")))

	pfx, pass := dfetest.NewCert(t, cnpj, time.Now().AddDate(1, 0, 0))
	cert, err := dfe.LoadPFX(pfx, pass)
	if err != nil {
		t.Fatalf("load pfx: %v", err)
	}
	a, err := dfe.AuthorizerFor(41, dfe.Homologation)
	if err != nil {
		t.Fatal(err)
	}
	a.RecepcaoEvento = auth.URL

	c, err = dfe.NewClient(cert, dfe.Homologation,
		dfe.WithAuthorizer(a),
		dfe.WithEndpoints(dfe.Endpoints{DistDFe: an.URL, RecepcaoEvento: an.URL}),
		dfe.WithRootCAs(auth.Roots))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return c, auth, an, cert
}

func cancelRequest() dfe.CancelRequest {
	return dfe.CancelRequest{CNPJ: cnpj, Key: key, Protocol: nProt, Justification: justification, At: at}
}

// sentEvento cuts the signed <evento> out of the request body.
func sentEvento(t *testing.T, body []byte) []byte {
	t.Helper()
	start := bytes.Index(body, []byte("<evento "))
	end := bytes.Index(body, []byte("</evento>"))
	if start < 0 || end < start {
		t.Fatalf("request has no evento: %s", body)
	}
	return body[start : end+len("</evento>")]
}

func TestCancelarOK(t *testing.T) {
	c, auth, an, _ := cancelClient(t, answer(cancelReturn("128", "135", "Evento registrado e vinculado a NF-e")))

	r, err := c.Cancelar(context.Background(), cancelRequest())
	if err != nil {
		t.Fatalf("cancelar: %v", err)
	}
	if r.CStat != "135" || r.Outcome != dfe.EventOutcomeRegistered || r.Protocol != "141260000054321" || r.Motivo != "Evento registrado e vinculado a NF-e" {
		t.Errorf("result = %+v", r)
	}

	if !strings.HasPrefix(string(r.XML), `<procEventoNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00"><evento `) {
		t.Errorf("XML = %.120s", r.XML)
	}
	if strings.Contains(string(r.XML), "soap") {
		t.Errorf("procEventoNFe carries the SOAP envelope namespaces: %s", r.XML)
	}
	if err := dfe.VerifyEnveloped(r.XML); err != nil {
		t.Errorf("procEventoNFe signature: %v", err)
	}
	if e, err := dfe.ParseEvent(dfe.KindEvent, r.XML); err != nil || e.Type != dfe.EventCancel || e.Key != key || e.Seq != 1 {
		t.Errorf("parse procEventoNFe = %+v, %v", e, err)
	}

	if n := len(an.Requests()); n != 0 {
		t.Errorf("the Ambiente Nacional got %d requests, want 0", n)
	}
	reqs := auth.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the authorizer got %d requests, want 1", len(reqs))
	}
	if reqs[0].Action != "http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4/nfeRecepcaoEvento" {
		t.Errorf("action = %q", reqs[0].Action)
	}
	body := string(reqs[0].Body)
	contains(t, body,
		`<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4">`+
			`<envEvento xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00"><idLote>`,
		`<evento xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00"><infEvento Id="ID110111`+key+`01">`+
			`<cOrgao>41</cOrgao><tpAmb>2</tpAmb><CNPJ>`+cnpj+`</CNPJ><chNFe>`+key+`</chNFe>`+
			`<dhEvento>2026-10-24T10:00:00-03:00</dhEvento><tpEvento>110111</tpEvento><nSeqEvento>1</nSeqEvento>`+
			`<verEvento>1.00</verEvento><detEvento versao="1.00"><descEvento>Cancelamento</descEvento>`+
			`<nProt>`+nProt+`</nProt><xJust>`+justification+`</xJust></detEvento></infEvento>`,
	)
	if err := dfe.VerifyEnveloped(sentEvento(t, reqs[0].Body)); err != nil {
		t.Errorf("sent evento signature: %v", err)
	}
}

func TestCancelarSignatureXmlsec(t *testing.T) {
	xmlsec, err := exec.LookPath("xmlsec1")
	if err != nil {
		t.Skip("xmlsec1 não instalado")
	}

	c, auth, _, cert := cancelClient(t, answer(cancelReturn("128", "135", "Evento registrado e vinculado a NF-e")))
	r := cancelRequest()
	r.Justification = "Erro no preço & na quantidade <2>"
	if _, err := c.Cancelar(context.Background(), r); err != nil {
		t.Fatalf("cancelar: %v", err)
	}
	evento := sentEvento(t, auth.Requests()[0].Body)
	if !bytes.Contains(evento, []byte("<xJust>Erro no preço &amp; na quantidade &lt;2&gt;</xJust>")) {
		t.Errorf("xJust not escaped: %s", evento)
	}

	dir := t.TempDir()
	doc := filepath.Join(dir, "evento.xml")
	certFile := filepath.Join(dir, "cert.pem")
	if err := os.WriteFile(doc, evento, 0o600); err != nil {
		t.Fatalf("writing doc: %v", err)
	}
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Leaf.Raw}), 0o600); err != nil {
		t.Fatalf("writing cert: %v", err)
	}
	verify := func() ([]byte, error) {
		return exec.Command(xmlsec, "--verify",
			"--id-attr:Id", "http://www.portalfiscal.inf.br/nfe:infEvento",
			"--trusted-pem", certFile, doc).CombinedOutput()
	}

	if out, err := verify(); err != nil {
		t.Fatalf("xmlsec1 refused the signature: %v\n%s", err, out)
	}

	tampered := bytes.Replace(evento, []byte("<nProt>"+nProt), []byte("<nProt>941260000012345"), 1)
	if bytes.Equal(tampered, evento) {
		t.Fatal("the evento has no nProt to tamper with")
	}
	if err := os.WriteFile(doc, tampered, 0o600); err != nil {
		t.Fatalf("writing doc: %v", err)
	}
	if _, err := verify(); err == nil {
		t.Error("xmlsec1 accepted a changed infEvento")
	}
}

func TestCancelarOutOfTime(t *testing.T) {
	c, _, _, _ := cancelClient(t, answer(cancelReturn("128", "501", "Rejeicao: Prazo de cancelamento superior ao previsto na Legislacao")))

	r, err := c.Cancelar(context.Background(), cancelRequest())
	var rej *dfe.RejectedError
	if !errors.As(err, &rej) || rej.CStat != "501" || !strings.Contains(rej.Motivo, "Prazo de cancelamento") {
		t.Errorf("err = %v, want RejectedError 501", err)
	}
	if r.CStat != "" || r.XML != nil {
		t.Errorf("result = %+v, want none", r)
	}
}

func TestCancelarCodes(t *testing.T) {
	tests := []struct {
		name          string
		lote, cStat   string
		wantRejected  string
		wantDuplicate bool
		wantXML       bool
	}{
		{name: "155-fora-de-prazo", lote: "128", cStat: "155", wantXML: true},
		{name: "573-duplicidade", lote: "128", cStat: "573", wantDuplicate: true},
		{name: "218-ja-cancelada", lote: "128", cStat: "218", wantRejected: "218"},
		{name: "215-lote-recusado", lote: "215", wantRejected: "215"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _, _, _ := cancelClient(t, answer(cancelReturn(tt.lote, tt.cStat, "motivo")))

			r, err := c.Cancelar(context.Background(), cancelRequest())
			if tt.wantRejected != "" {
				var rej *dfe.RejectedError
				if !errors.As(err, &rej) || rej.CStat != tt.wantRejected {
					t.Fatalf("err = %v, want RejectedError %s", err, tt.wantRejected)
				}
				return
			}
			if err != nil {
				t.Fatalf("cancelar: %v", err)
			}
			if r.CStat != tt.cStat || (r.Outcome == dfe.EventOutcomeAlready) != tt.wantDuplicate || (r.XML != nil) != tt.wantXML {
				t.Errorf("result = %+v", r)
			}
		})
	}
}

func TestCancelarShortJustification(t *testing.T) {
	c, auth, an, _ := cancelClient(t, answer(nil))

	r := cancelRequest()
	r.Justification = "Quatorze letra"
	if _, err := c.Cancelar(context.Background(), r); err == nil || !strings.Contains(err.Error(), "justificativa") {
		t.Errorf("err = %v, want one about the justificativa", err)
	}
	if len(auth.Requests())+len(an.Requests()) != 0 {
		t.Error("an invalid call reached SEFAZ")
	}
}

func TestCancelarValidates(t *testing.T) {
	tests := []struct {
		name string
		edit func(*dfe.CancelRequest)
		want string
	}{
		{name: "cnpj", edit: func(r *dfe.CancelRequest) { r.CNPJ = "123" }, want: "CNPJ"},
		{name: "key", edit: func(r *dfe.CancelRequest) { r.Key = "123" }, want: "chave"},
		{name: "protocol", edit: func(r *dfe.CancelRequest) { r.Protocol = "12345" }, want: "protocolo"},
		{name: "justification-15-is-ok", edit: func(r *dfe.CancelRequest) { r.Justification = "Quinze letras.." }},
		{name: "justification-255-is-ok", edit: func(r *dfe.CancelRequest) { r.Justification = strings.Repeat("é", 255) }},
		{name: "justification-256", edit: func(r *dfe.CancelRequest) { r.Justification = strings.Repeat("a", 256) }, want: "justificativa"},
		{name: "justification-leading-space", edit: func(r *dfe.CancelRequest) { r.Justification = " " + justification }, want: "justificativa"},
		{name: "justification-trailing-space", edit: func(r *dfe.CancelRequest) { r.Justification = justification + " " }, want: "justificativa"},
		{name: "justification-line-break", edit: func(r *dfe.CancelRequest) { r.Justification = "Pedido cancelado\npelo cliente" }, want: "justificativa"},
		{name: "at-zero", edit: func(r *dfe.CancelRequest) { r.At = time.Time{} }, want: "data"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, auth, _, _ := cancelClient(t, answer(cancelReturn("128", "135", "ok")))
			r := cancelRequest()
			tt.edit(&r)

			_, err := c.Cancelar(context.Background(), r)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("cancelar: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want one about %s", err, tt.want)
			}
			if len(auth.Requests()) != 0 {
				t.Error("an invalid call reached SEFAZ")
			}
		})
	}
}

func TestCancelarNoAuthorizer(t *testing.T) {
	c, srv := newClient(t, answer(cancelReturn("128", "135", "ok")))

	if _, err := c.Cancelar(context.Background(), cancelRequest()); !errors.Is(err, dfe.ErrNoAuthorizer) {
		t.Errorf("err = %v, want ErrNoAuthorizer", err)
	}
	if len(srv.Requests()) != 0 {
		t.Error("the cancellation went to the Ambiente Nacional")
	}
}

// A retEvento about another note, or another kind of event, is not the
// receipt of the event sent: nothing is wrapped into a procEventoNFe.
func TestEventReturnOfOtherEvent(t *testing.T) {
	other := strings.Repeat("9", 44)
	ok := cancelReturn("128", "135", "Evento registrado e vinculado a NF-e")

	tests := map[string][]byte{
		"key":  bytes.Replace(ok, []byte("<chNFe>"+key+"</chNFe>"), []byte("<chNFe>"+other+"</chNFe>"), 1),
		"type": bytes.Replace(ok, []byte("<tpEvento>110111</tpEvento>"), []byte("<tpEvento>210210</tpEvento>"), 1),
	}
	for name, ret := range tests {
		t.Run(name, func(t *testing.T) {
			if bytes.Equal(ret, ok) {
				t.Fatal("the answer was not changed")
			}
			c, _, _, _ := cancelClient(t, answer(ret))

			r, err := c.Cancelar(context.Background(), cancelRequest())
			if err == nil {
				t.Fatalf("cancelar = cStat %s, want an error", r.CStat)
			}
			var rej *dfe.RejectedError
			if errors.As(err, &rej) {
				t.Errorf("err = %v, must not be a RejectedError: SEFAZ did not refuse the event", err)
			}
			if len(r.XML) != 0 {
				t.Errorf("XML = %s, want none", r.XML)
			}
		})
	}
}

// A refusal or a duplicate about another note says nothing about the event
// sent: it is an error, not a RejectedError nor an EventOutcomeAlready.
func TestEventReturnOfOtherEventRefused(t *testing.T) {
	other := strings.Repeat("9", 44)

	for _, cStat := range []string{"573", "501"} {
		t.Run(cStat, func(t *testing.T) {
			ret := bytes.Replace(cancelReturn("128", cStat, "motivo"),
				[]byte("<chNFe>"+key+"</chNFe>"), []byte("<chNFe>"+other+"</chNFe>"), 1)
			c, _, _, _ := cancelClient(t, answer(ret))

			r, err := c.Cancelar(context.Background(), cancelRequest())
			if err == nil {
				t.Fatalf("cancelar = %+v, want an error", r)
			}
			var rej *dfe.RejectedError
			if errors.As(err, &rej) {
				t.Errorf("err = %v, must not be a RejectedError: SEFAZ said nothing about the event", err)
			}
		})
	}
}

// chNFe and tpEvento are optional in the retEvento: when SEFAZ leaves them
// out there is nothing to compare, and the answer is the one of the event.
func TestEventReturnWithoutKeyAndType(t *testing.T) {
	ret := cancelReturn("128", "135", "Evento registrado e vinculado a NF-e")
	ret = bytes.Replace(ret, []byte("<chNFe>"+key+"</chNFe>"), nil, 1)
	ret = bytes.Replace(ret, []byte("<tpEvento>110111</tpEvento>"), nil, 1)
	c, _, _, _ := cancelClient(t, answer(ret))

	r, err := c.Cancelar(context.Background(), cancelRequest())
	if err != nil {
		t.Fatalf("cancelar: %v", err)
	}
	if r.CStat != "135" || len(r.XML) == 0 {
		t.Errorf("result = %+v, want 135 with the procEventoNFe", r)
	}
}

func TestCheckJustification(t *testing.T) {
	tests := []struct {
		name string
		text string
		want error
	}{
		{name: "15", text: "Quinze letras.."},
		{name: "255", text: strings.Repeat("é", 255)},
		{name: "14", text: "Quatorze letra", want: dfe.ErrJustificationLength},
		{name: "256", text: strings.Repeat("a", 256), want: dfe.ErrJustificationLength},
		{name: "line-break", text: "Pedido cancelado\npelo cliente", want: dfe.ErrJustificationChars},
		{name: "outside-latin1", text: "Pedido cancelado pelo cliente ✓", want: dfe.ErrJustificationChars},
		{name: "leading-space", text: " " + justification, want: dfe.ErrJustificationSpace},
		{name: "trailing-space", text: justification + " ", want: dfe.ErrJustificationSpace},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := dfe.CheckJustification(tt.text)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if tt.want == nil && err != nil {
				t.Errorf("err = %v, want none", err)
			}
		})
	}
}

// TestCancelarOutcome: the dfe says what each answer means for the event,
// so that the caller never reads a cStat.
func TestCancelarOutcome(t *testing.T) {
	tests := []struct {
		name        string
		lote, cStat string
		rejected    bool
		want        dfe.EventOutcome
	}{
		{name: "135-registrado", lote: "128", cStat: "135", want: dfe.EventOutcomeRegistered},
		{name: "155-fora-de-prazo", lote: "128", cStat: "155", want: dfe.EventOutcomeRegistered},
		{name: "573-duplicidade", lote: "128", cStat: "573", want: dfe.EventOutcomeAlready},
		{name: "218-ja-cancelada", lote: "128", cStat: "218", rejected: true, want: dfe.EventOutcomeAlready},
		{name: "501-prazo", lote: "128", cStat: "501", rejected: true, want: dfe.EventOutcomeRefused},
		{name: "108-evento", lote: "128", cStat: "108", rejected: true, want: dfe.EventOutcomeUnanswered},
		{name: "108-lote", lote: "108", rejected: true, want: dfe.EventOutcomeUnanswered},
		{name: "109-lote", lote: "109", rejected: true, want: dfe.EventOutcomeUnanswered},
		// A lot refused as a whole, or a processed lot whose retEvento has
		// no cStat, says nothing about the event.
		{name: "656-lote-consumo-indevido", lote: "656", rejected: true, want: dfe.EventOutcomeUnanswered},
		{name: "999-lote-erro-nao-catalogado", lote: "999", rejected: true, want: dfe.EventOutcomeUnanswered},
		{name: "215-lote-schema", lote: "215", rejected: true, want: dfe.EventOutcomeUnanswered},
		{name: "128-sem-cstat-do-evento", lote: "128", cStat: "", rejected: true, want: dfe.EventOutcomeUnanswered},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _, _, _ := cancelClient(t, answer(cancelReturn(tt.lote, tt.cStat, "motivo")))

			r, err := c.Cancelar(context.Background(), cancelRequest())
			var rej *dfe.RejectedError
			switch {
			case tt.rejected:
				if !errors.As(err, &rej) {
					t.Fatalf("err = %v, want a RejectedError", err)
				}
				if rej.Outcome != tt.want {
					t.Errorf("outcome = %v, want %v", rej.Outcome, tt.want)
				}
			case err != nil:
				t.Fatalf("cancelar: %v", err)
			case r.Outcome != tt.want:
				t.Errorf("outcome = %v, want %v", r.Outcome, tt.want)
			}
		})
	}
}

// A processed lot (128) without a retEvento says nothing about the event.
func TestCancelarLotWithoutRetEvento(t *testing.T) {
	ret := dfetest.Envelope(`<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4">` +
		`<retEnvEvento xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00"><idLote>1</idLote><tpAmb>2</tpAmb>` +
		`<cOrgao>41</cOrgao><cStat>128</cStat><xMotivo>Lote de evento processado</xMotivo></retEnvEvento></nfeResultMsg>`)
	c, _, _, _ := cancelClient(t, answer(ret))

	_, err := c.Cancelar(context.Background(), cancelRequest())
	var rej *dfe.RejectedError
	if !errors.As(err, &rej) || rej.Outcome != dfe.EventOutcomeUnanswered {
		t.Fatalf("err = %v, want a RejectedError that says nothing about the event", err)
	}
	if rej.CStat != "128" || rej.Motivo != "Lote de evento processado" {
		t.Errorf("rejected = %+v, want the cStat and the reason of the lot", rej)
	}
}

// TestCancelarNotSent: what fails before the request leaves for SEFAZ is a
// NotSentError, which a caller can tell from a failure to reach SEFAZ.
func TestCancelarNotSent(t *testing.T) {
	notSent := func(err error) bool {
		var e *dfe.NotSentError
		return errors.As(err, &e)
	}

	t.Run("invalid", func(t *testing.T) {
		c, auth, _, _ := cancelClient(t, answer(cancelReturn("128", "135", "ok")))
		r := cancelRequest()
		r.Protocol = "12345"
		_, err := c.Cancelar(context.Background(), r)
		if !notSent(err) || !strings.HasPrefix(err.Error(), "protocolo") {
			t.Errorf("err = %v, want a NotSentError with the same message", err)
		}
		r = cancelRequest()
		r.Key = "123"
		if _, err := c.Cancelar(context.Background(), r); !notSent(err) {
			t.Errorf("short key: err = %v, want a NotSentError", err)
		}
		r = cancelRequest()
		r.Justification = "curta"
		if _, err := c.Cancelar(context.Background(), r); !notSent(err) || !errors.Is(err, dfe.ErrJustificationLength) {
			t.Errorf("short justification: err = %v, want a NotSentError over ErrJustificationLength", err)
		}
		if len(auth.Requests()) != 0 {
			t.Error("an invalid call reached SEFAZ")
		}
	})

	t.Run("no-authorizer", func(t *testing.T) {
		c, _ := newClient(t, answer(cancelReturn("128", "135", "ok")))
		_, err := c.Cancelar(context.Background(), cancelRequest())
		if !notSent(err) || !errors.Is(err, dfe.ErrNoAuthorizer) {
			t.Errorf("err = %v, want a NotSentError over ErrNoAuthorizer", err)
		}
	})

	t.Run("transport", func(t *testing.T) {
		c, _, _, _ := cancelClient(t, func(string, []byte) (int, []byte) { return http.StatusBadGateway, nil })
		_, err := c.Cancelar(context.Background(), cancelRequest())
		if err == nil || notSent(err) {
			t.Errorf("err = %v, want an error that is not a NotSentError: the request left", err)
		}
	})
}
