package dfe_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
)

const actionConsulta = "http://www.portalfiscal.inf.br/nfe/wsdl/NFeConsultaProtocolo4/nfeConsultaNF"

func TestConsultaProtocolo(t *testing.T) {
	key, signed := signedNote(t)
	prot := dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", nProt)
	c, srv := authClient(t, answer(dfetest.ConsultaResponse("100", "Autorizado o uso da NF-e", key, prot, "")))

	r, err := c.ConsultaProtocolo(context.Background(), signed, key)
	if err != nil {
		t.Fatalf("consulta: %v", err)
	}
	if r.Outcome != dfe.OutcomeAuthorized || r.CStat != "100" || r.Protocol != nProt || r.At.IsZero() {
		t.Errorf("result = %+v", r)
	}
	checkProc(t, r.ProcXML, signed, prot)

	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	if reqs[0].Action != actionConsulta {
		t.Errorf("action = %q", reqs[0].Action)
	}
	contains(t, string(reqs[0].Body),
		`<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeConsultaProtocolo4">`+
			`<consSitNFe xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00"><tpAmb>2</tpAmb>`+
			`<xServ>CONSULTAR</xServ><chNFe>`+key+`</chNFe></consSitNFe></nfeDadosMsg>`)
}

func TestConsultaProtocoloCancelled(t *testing.T) {
	key, signed := signedNote(t)
	prot := dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", nProt)
	// A cancelled note carries the protNFe of its authorization and the
	// procEventoNFe of the cancellation.
	evento := `<procEventoNFe versao="1.00"><evento versao="1.00"><infEvento Id="ID110111` + key + `01">` +
		`<chNFe>` + key + `</chNFe><tpEvento>110111</tpEvento></infEvento></evento></procEventoNFe>`

	tests := []struct {
		name   string
		cStat  string
		motivo string
	}{
		{name: "101", cStat: "101", motivo: "Cancelamento de NF-e homologado"},
		{name: "151-fora-de-prazo", cStat: "151", motivo: "Cancelamento de NF-e homologado fora de prazo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := authClient(t, answer(dfetest.ConsultaResponse(tt.cStat, tt.motivo, key, prot, evento)))

			r, err := c.ConsultaProtocolo(context.Background(), signed, key)
			if err != nil {
				t.Fatalf("consulta: %v", err)
			}
			if r.Outcome != dfe.OutcomeCancelled || r.CStat != tt.cStat || r.Motivo != tt.motivo {
				t.Errorf("result = %+v, want cancelled with the status of the lookup", r)
			}
			if r.Protocol != nProt || r.At.IsZero() {
				t.Errorf("result = %+v, want the protocol and time of the authorization", r)
			}
			checkProc(t, r.ProcXML, signed, prot)
		})
	}
}

func TestConsultaProtocoloCancelledWithoutProt(t *testing.T) {
	key, signed := signedNote(t)
	c, _ := authClient(t, answer(dfetest.ConsultaResponse("101", "Cancelamento de NF-e homologado", key, "", "")))

	r, err := c.ConsultaProtocolo(context.Background(), signed, key)
	if err != nil {
		t.Fatalf("consulta: %v", err)
	}
	if r.Outcome != dfe.OutcomeCancelled || r.CStat != "101" || r.Protocol != "" || r.ProcXML != nil {
		t.Errorf("result = %+v, want cancelled without protocol", r)
	}
}

func TestConsultaProtocoloCancelledProtOfOtherKey(t *testing.T) {
	k, signed := signedNote(t)
	c, _ := authClient(t, answer(dfetest.ConsultaResponse("101", "Cancelamento de NF-e homologado", k, dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", nProt), "")))

	r, err := c.ConsultaProtocolo(context.Background(), signed, k)
	if err == nil || !strings.Contains(err.Error(), key) {
		t.Errorf("err = %v, want one naming the other key", err)
	}
	if r.Outcome != 0 || r.ProcXML != nil {
		t.Errorf("result = %+v, want none", r)
	}
}

func TestConsultaProtocoloCodes(t *testing.T) {
	key, signed := signedNote(t)

	tests := []struct {
		name  string
		cStat string
		prot  string
		want  dfe.Outcome
	}{
		{name: "217-nao-consta", cStat: "217", want: dfe.OutcomeNotFound},
		{name: "110-denegada", cStat: "110", prot: "110", want: dfe.OutcomeDenied},
		{name: "108-paralisado", cStat: "108", want: dfe.OutcomeUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var prot string
			if tt.prot != "" {
				prot = dfetest.ProtNFe(key, tt.prot, "motivo", nProt)
			}
			c, _ := authClient(t, answer(dfetest.ConsultaResponse(tt.cStat, "motivo", key, prot, "")))

			r, err := c.ConsultaProtocolo(context.Background(), signed, key)
			if err != nil {
				t.Fatalf("consulta: %v", err)
			}
			if r.Outcome != tt.want || r.CStat != tt.cStat {
				t.Errorf("result = %+v, want outcome %d", r, tt.want)
			}
			if (tt.prot != "") != (r.ProcXML != nil) {
				t.Errorf("ProcXML = %.60s", r.ProcXML)
			}
		})
	}
}

func TestConsultaProtocoloLookupFailure(t *testing.T) {
	key, signed := signedNote(t)
	c, _ := authClient(t, answer(dfetest.ConsultaResponse("226", "Rejeicao: Codigo da UF do Emitente diverge da UF autorizadora", key, "", "")))

	r, err := c.ConsultaProtocolo(context.Background(), signed, key)
	if !errors.Is(err, dfe.ErrConsulta) {
		t.Fatalf("err = %v, want ErrConsulta", err)
	}
	if !strings.Contains(err.Error(), "226") || !strings.Contains(err.Error(), "diverge da UF autorizadora") {
		t.Errorf("err = %v, want cStat and xMotivo", err)
	}
	if r.Outcome != 0 || r.CStat != "" {
		t.Errorf("result = %+v, want none", r)
	}
}

func TestConsultaProtocoloProtOfOtherKey(t *testing.T) {
	k, signed := signedNote(t)
	c, _ := authClient(t, answer(dfetest.ConsultaResponse("100", "Autorizado o uso da NF-e", k, dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", nProt), "")))

	r, err := c.ConsultaProtocolo(context.Background(), signed, k)
	if err == nil || !strings.Contains(err.Error(), key) {
		t.Errorf("err = %v, want one naming the other key", err)
	}
	if r.Outcome != 0 || r.ProcXML != nil {
		t.Errorf("result = %+v, want none", r)
	}
}

func TestConsultaProtocoloSituationWithoutProt(t *testing.T) {
	k, signed := signedNote(t)
	for _, cStat := range []string{"100", "110"} {
		t.Run(cStat, func(t *testing.T) {
			c, _ := authClient(t, answer(dfetest.ConsultaResponse(cStat, "motivo", k, "", "")))

			r, err := c.ConsultaProtocolo(context.Background(), signed, k)
			if !errors.Is(err, dfe.ErrConsulta) || !strings.Contains(err.Error(), "situação "+cStat+" sem protNFe") {
				t.Errorf("err = %v, want ErrConsulta about %s without protNFe", err, cStat)
			}
			if r.Outcome != 0 {
				t.Errorf("result = %+v, want none", r)
			}
		})
	}
}

func TestConsultaProtocoloRefusesOtherKey(t *testing.T) {
	_, signed := signedNote(t)
	c, srv := authClient(t, answer(nil))

	if _, err := c.ConsultaProtocolo(context.Background(), signed, key); err == nil {
		t.Error("accepted a key that is not the note's")
	}
	if len(srv.Requests()) != 0 {
		t.Error("an invalid call reached SEFAZ")
	}
}

func TestConsultaProtocoloFault(t *testing.T) {
	k, signed := signedNote(t)
	c, _ := authClient(t, answer(dfetest.Fault("soap:Receiver", "erro interno")))

	_, err := c.ConsultaProtocolo(context.Background(), signed, k)
	var f *dfe.FaultError
	if !errors.As(err, &f) {
		t.Errorf("err = %v, want FaultError", err)
	}
}

func TestIsAuthorized(t *testing.T) {
	t.Parallel()

	for cStat, want := range map[string]bool{
		"100": true, "150": true,
		"": false, "110": false, "301": false, "302": false, "204": false, "539": false, " 100": false,
	} {
		if got := dfe.IsAuthorized(cStat); got != want {
			t.Errorf("IsAuthorized(%q) = %t, want %t", cStat, got, want)
		}
	}
}

// Only 217 (the lookup did not find the key) and 108 and 109 (the service is
// down) say SEFAZ does not have the note.
func TestNotReceived(t *testing.T) {
	for _, c := range []string{"217", "108", "109"} {
		if !dfe.NotReceived(c) {
			t.Errorf("NotReceived(%q) = false, want true", c)
		}
	}
	for _, c := range []string{"", "100", "101", "103", "104", "105", "110", "150", "151", "204", "225", "226", "539", "999", " 217"} {
		if dfe.NotReceived(c) {
			t.Errorf("NotReceived(%q) = true, want false", c)
		}
	}
}
