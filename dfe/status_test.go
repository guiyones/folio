package dfe_test

import (
	"context"
	"testing"

	"github.com/guiyones/folio/dfe/dfetest"
)

func TestStatusServico(t *testing.T) {
	c, srv := authClient(t, answer(dfetest.Envelope(
		`<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4">`+
			`<retConsStatServ xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00"><tpAmb>2</tpAmb>`+
			`<verAplic>PR-v4</verAplic><cStat>107</cStat><xMotivo>Servico em Operacao</xMotivo><cUF>41</cUF>`+
			`<dhRecbto>2026-12-03T10:00:00-03:00</dhRecbto><tMed>1</tMed></retConsStatServ></nfeResultMsg>`)))

	r, err := c.StatusServico(context.Background())
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if r.CStat != "107" || r.AvgSeconds != 1 || r.Motivo != "Servico em Operacao" || r.At.IsZero() {
		t.Errorf("result = %+v", r)
	}

	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("got %d requests", len(reqs))
	}
	if reqs[0].Action != "http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4/nfeStatusServicoNF" {
		t.Errorf("action = %q", reqs[0].Action)
	}
	contains(t, string(reqs[0].Body), "<consStatServ", "<tpAmb>2</tpAmb>", "<cUF>41</cUF>", "<xServ>STATUS</xServ>")
}
