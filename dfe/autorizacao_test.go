package dfe_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
)

const (
	actionAutorizacao = "http://www.portalfiscal.inf.br/nfe/wsdl/NFeAutorizacao4/nfeAutorizacaoLote"
	actionRetAutoriz  = "http://www.portalfiscal.inf.br/nfe/wsdl/NFeRetAutorizacao4/nfeRetAutorizacaoLote"
	nProt             = "141260000012345"
	nRec              = "411000012345678"
)

// signedNote returns the key and the signed <NFe> of the example note.
func signedNote(t *testing.T) (string, []byte) {
	t.Helper()
	b, signed, _ := buildSigned(t, exampleIssue(t, dfe.Homologation))
	return b.Key, signed
}

// checkProc fails the test unless proc is the nfeProc of signed with prot.
func checkProc(t *testing.T, proc, signed []byte, prot string) {
	t.Helper()
	want := `<nfeProc xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00">` + string(signed) + prot + `</nfeProc>`
	if string(proc) != want {
		t.Errorf("ProcXML =\n%s\nwant\n%s", proc, want)
	}
	if err := dfe.VerifyEnveloped(proc); err != nil {
		t.Errorf("nfeProc signature: %v", err)
	}
}

func TestAutorizarAuthorized(t *testing.T) {
	key, signed := signedNote(t)
	prot := dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", nProt)
	c, _ := authClient(t, answer(dfetest.AutorizacaoResponse("104", "Lote processado", "", prot)))

	r, err := c.Autorizar(context.Background(), signed)
	if err != nil {
		t.Fatalf("autorizar: %v", err)
	}
	if r.Outcome != dfe.OutcomeAuthorized || r.CStat != "100" || r.Protocol != nProt || r.Motivo != "Autorizado o uso da NF-e" {
		t.Errorf("result = %+v", r)
	}
	if want := time.Date(2026, 12, 3, 13, 30, 5, 0, time.UTC); !r.At.Equal(want) {
		t.Errorf("At = %v, want %v", r.At, want)
	}
	checkProc(t, r.ProcXML, signed, prot)
}

func TestAutorizarRejected(t *testing.T) {
	key, signed := signedNote(t)
	prot := dfetest.ProtNFe(key, "778", "Rejeicao: Informado NCM inexistente", nProt)
	c, _ := authClient(t, answer(dfetest.AutorizacaoResponse("104", "Lote processado", "", prot)))

	r, err := c.Autorizar(context.Background(), signed)
	if err != nil {
		t.Fatalf("autorizar: %v", err)
	}
	if r.Outcome != dfe.OutcomeRejected || r.CStat != "778" || r.Motivo == "" || r.ProcXML != nil {
		t.Errorf("result = %+v", r)
	}
}

func TestAutorizarLoteRejected(t *testing.T) {
	_, signed := signedNote(t)
	c, _ := authClient(t, answer(dfetest.AutorizacaoResponse("225", "Rejeicao: Falha no Schema XML do lote de NFe", "", "")))

	r, err := c.Autorizar(context.Background(), signed)
	if err != nil {
		t.Fatalf("autorizar: %v", err)
	}
	if r.Outcome != dfe.OutcomeRejected || r.CStat != "225" || r.Motivo == "" || r.ProcXML != nil {
		t.Errorf("result = %+v", r)
	}
}

func TestAutorizarPending(t *testing.T) {
	key, signed := signedNote(t)
	prot := dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", nProt)
	c, srv := authClient(t, func(action string, _ []byte) (int, []byte) {
		if action == actionRetAutoriz {
			return http.StatusOK, dfetest.RetAutorizacaoResponse("104", "Lote processado", nRec, prot)
		}
		return http.StatusOK, dfetest.AutorizacaoResponse("103", "Lote recebido com sucesso", nRec, "")
	})
	ctx := context.Background()

	r, err := c.Autorizar(ctx, signed)
	if err != nil {
		t.Fatalf("autorizar: %v", err)
	}
	if r.Outcome != dfe.OutcomePending || r.Recibo != nRec || r.ProcXML != nil {
		t.Fatalf("result = %+v", r)
	}

	r, err = c.RetAutorizacao(ctx, signed, r.Recibo)
	if err != nil {
		t.Fatalf("ret autorizacao: %v", err)
	}
	if r.Outcome != dfe.OutcomeAuthorized || r.Protocol != nProt || r.Recibo != nRec {
		t.Errorf("result = %+v", r)
	}
	checkProc(t, r.ProcXML, signed, prot)

	reqs := srv.Requests()
	if len(reqs) != 2 {
		t.Fatalf("got %d requests, want 2", len(reqs))
	}
	if reqs[1].Action != actionRetAutoriz {
		t.Errorf("action = %q", reqs[1].Action)
	}
	contains(t, string(reqs[1].Body),
		`<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRetAutorizacao4">`,
		`<consReciNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00">`,
		"<tpAmb>2</tpAmb>", "<nRec>"+nRec+"</nRec>")
}

func TestRetAutorizacaoEmProcessamento(t *testing.T) {
	_, signed := signedNote(t)
	c, _ := authClient(t, answer(dfetest.RetAutorizacaoResponse("105", "Lote em processamento", nRec, "")))

	r, err := c.RetAutorizacao(context.Background(), signed, nRec)
	if err != nil {
		t.Fatalf("ret autorizacao: %v", err)
	}
	if r.Outcome != dfe.OutcomePending || r.Recibo != nRec || r.ProcXML != nil {
		t.Errorf("result = %+v", r)
	}
}

func TestAutorizarCodes(t *testing.T) {
	key, signed := signedNote(t)

	tests := []struct {
		name     string
		lote     string
		prot     string
		want     dfe.Outcome
		wantProc bool
	}{
		{name: "150-fora-de-prazo", lote: "104", prot: "150", want: dfe.OutcomeAuthorized, wantProc: true},
		{name: "110-denegada", lote: "104", prot: "110", want: dfe.OutcomeDenied, wantProc: true},
		{name: "302-denegada", lote: "104", prot: "302", want: dfe.OutcomeDenied, wantProc: true},
		{name: "204-duplicidade", lote: "104", prot: "204", want: dfe.OutcomeDuplicate},
		{name: "539-numero-usado", lote: "104", prot: "539", want: dfe.OutcomeNumberUsed},
		{name: "108-lote-paralisado", lote: "108", want: dfe.OutcomeUnavailable},
		{name: "109-lote-sem-previsao", lote: "109", want: dfe.OutcomeUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var prot string
			if tt.prot != "" {
				prot = dfetest.ProtNFe(key, tt.prot, "motivo "+tt.prot, nProt)
			}
			c, _ := authClient(t, answer(dfetest.AutorizacaoResponse(tt.lote, "motivo do lote", "", prot)))

			r, err := c.Autorizar(context.Background(), signed)
			if err != nil {
				t.Fatalf("autorizar: %v", err)
			}
			if r.Outcome != tt.want {
				t.Errorf("Outcome = %d, want %d (%+v)", r.Outcome, tt.want, r)
			}
			if tt.wantProc {
				checkProc(t, r.ProcXML, signed, prot)
			} else if r.ProcXML != nil {
				t.Errorf("ProcXML = %s, want nil", r.ProcXML)
			}
		})
	}
}

func TestAutorizarRequest(t *testing.T) {
	key, signed := signedNote(t)
	c, srv := authClient(t, answer(dfetest.AutorizacaoResponse("104", "Lote processado", "",
		dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", nProt))))

	if _, err := c.Autorizar(context.Background(), signed); err != nil {
		t.Fatalf("autorizar: %v", err)
	}

	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	if reqs[0].Action != actionAutorizacao {
		t.Errorf("action = %q", reqs[0].Action)
	}
	body := string(reqs[0].Body)
	contains(t, body,
		`<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeAutorizacao4">`,
		`<enviNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00"><idLote>`,
		"<indSinc>1</indSinc>"+string(signed)+"</enviNFe>")

	start := strings.Index(body, "<NFe ")
	end := strings.Index(body, "</NFe>")
	if start < 0 || end < 0 {
		t.Fatal("request has no NFe")
	}
	if err := dfe.VerifyEnveloped([]byte(body[start : end+len("</NFe>")])); err != nil {
		t.Errorf("sent NFe signature: %v", err)
	}
}

func TestAutorizarRefusesBadInput(t *testing.T) {
	c, srv := authClient(t, answer(nil))

	if _, err := c.Autorizar(context.Background(), []byte("<evento/>")); err == nil {
		t.Error("accepted a document without NFe")
	}
	if len(srv.Requests()) != 0 {
		t.Error("an invalid call reached SEFAZ")
	}

	_, signed := signedNote(t)
	noAuth, _ := newClient(t, answer(nil))
	if _, err := noAuth.Autorizar(context.Background(), signed); err == nil {
		t.Error("autorizar without authorizer: no error")
	}
}

func TestAutorizarTimeout(t *testing.T) {
	_, signed := signedNote(t)
	srv := dfetest.NewServer(t, func(string, []byte) (int, []byte) {
		time.Sleep(300 * time.Millisecond)
		return http.StatusOK, nil
	})
	a, err := dfe.AuthorizerFor(41, dfe.Homologation)
	if err != nil {
		t.Fatal(err)
	}
	a.Autorizacao = srv.URL
	c, err := dfe.NewClient(testCert(t, cnpj), dfe.Homologation,
		dfe.WithAuthorizer(a), dfe.WithRootCAs(srv.Roots), dfe.WithTimeout(50*time.Millisecond))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	r, err := c.Autorizar(context.Background(), signed)
	if err == nil {
		t.Fatal("no error after the timeout")
	}
	if r.Outcome != 0 || r.CStat != "" {
		t.Errorf("result = %+v, want none", r)
	}
}

func TestRetAutorizacaoReciboFailure(t *testing.T) {
	_, signed := signedNote(t)
	c, _ := authClient(t, answer(dfetest.RetAutorizacaoResponse("106", "Lote nao localizado", nRec, "")))

	r, err := c.RetAutorizacao(context.Background(), signed, nRec)
	if !errors.Is(err, dfe.ErrRecibo) {
		t.Fatalf("err = %v, want ErrRecibo", err)
	}
	if !strings.Contains(err.Error(), "106") || !strings.Contains(err.Error(), "Lote nao localizado") {
		t.Errorf("err = %v, want cStat and xMotivo", err)
	}
	if r.Outcome != 0 || r.CStat != "" || r.Recibo != "" {
		t.Errorf("result = %+v, want none", r)
	}
}

func TestRetAutorizacaoUnavailable(t *testing.T) {
	_, signed := signedNote(t)
	c, _ := authClient(t, answer(dfetest.RetAutorizacaoResponse("108", "Servico paralisado momentaneamente", nRec, "")))

	r, err := c.RetAutorizacao(context.Background(), signed, nRec)
	if err != nil {
		t.Fatalf("ret autorizacao: %v", err)
	}
	if r.Outcome != dfe.OutcomeUnavailable || r.Recibo != nRec {
		t.Errorf("result = %+v", r)
	}
}

func TestAutorizarBadDhRecbto(t *testing.T) {
	key, signed := signedNote(t)
	prot := strings.Replace(dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", nProt),
		"2026-12-03T10:30:05-03:00", "2026-12-03 10:30:05", 1)
	c, _ := authClient(t, answer(dfetest.AutorizacaoResponse("104", "Lote processado", "", prot)))

	r, err := c.Autorizar(context.Background(), signed)
	if err != nil {
		t.Fatalf("autorizar: %v", err)
	}
	if r.Outcome != dfe.OutcomeAuthorized || r.Protocol != nProt || !r.At.IsZero() {
		t.Errorf("result = %+v, want Authorized with zero At", r)
	}
	checkProc(t, r.ProcXML, signed, prot)
}

func TestNoteEnv(t *testing.T) {
	for _, env := range []dfe.Env{dfe.Production, dfe.Homologation} {
		_, signed, _ := buildSigned(t, exampleIssue(t, env))
		got, err := dfe.NoteEnv(signed)
		if err != nil || got != env {
			t.Errorf("NoteEnv = %d, %v, want %d", got, err, env)
		}
	}

	_, signed := signedNote(t)
	tests := []struct{ name, tpAmb string }{
		{"missing", ""},
		{"other", "<tpAmb>3</tpAmb>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bad := strings.Replace(string(signed), "<tpAmb>2</tpAmb>", tt.tpAmb, 1)
			if _, err := dfe.NoteEnv([]byte(bad)); err == nil || !strings.Contains(err.Error(), "tpAmb") {
				t.Errorf("err = %v, want one about tpAmb", err)
			}
		})
	}
}

func TestRetAutorizacaoBadRecibo(t *testing.T) {
	_, signed := signedNote(t)
	c, srv := authClient(t, answer(nil))

	for _, recibo := range []string{"", "41100001234567", "4110000123456789", "41100001234567x"} {
		if _, err := c.RetAutorizacao(context.Background(), signed, recibo); err == nil || !strings.Contains(err.Error(), "15 dígitos") {
			t.Errorf("recibo %q: err = %v, want one about 15 digits", recibo, err)
		}
	}
	if len(srv.Requests()) != 0 {
		t.Error("an invalid call reached SEFAZ")
	}
}

func TestAutorizarProcessedWithoutProt(t *testing.T) {
	_, signed := signedNote(t)
	c, _ := authClient(t, answer(dfetest.AutorizacaoResponse("104", "Lote processado", "", "")))

	r, err := c.Autorizar(context.Background(), signed)
	if err == nil || !strings.Contains(err.Error(), "104") || !strings.Contains(err.Error(), "sem protNFe") {
		t.Errorf("err = %v, want lot 104 without protNFe", err)
	}
	if r.Outcome != 0 {
		t.Errorf("result = %+v, want none", r)
	}
}
