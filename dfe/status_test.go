package dfe_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/guiyones/folio/dfe"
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

func TestStatusServicoErrors(t *testing.T) {
	statusReturn := func(inner string) []byte {
		return dfetest.Envelope(`<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4">` + inner + `</nfeResultMsg>`)
	}

	tests := []struct {
		name    string
		client  func(t *testing.T) *dfe.Client
		wantIs  error
		wantMsg string
	}{
		{
			name: "no-retConsStatServ",
			client: func(t *testing.T) *dfe.Client {
				c, _ := authClient(t, answer(statusReturn(`<outro/>`)))
				return c
			},
			wantMsg: "a resposta não tem retConsStatServ",
		},
		{
			name: "bad-dhRecbto",
			client: func(t *testing.T) *dfe.Client {
				c, _ := authClient(t, answer(statusReturn(
					`<retConsStatServ xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00"><cStat>107</cStat>`+
						`<xMotivo>Servico em Operacao</xMotivo><dhRecbto>03/12/2026 10:00</dhRecbto></retConsStatServ>`)))
				return c
			},
			wantMsg: `dhRecbto "03/12/2026 10:00"`,
		},
		{
			name: "no-authorizer",
			client: func(t *testing.T) *dfe.Client {
				c, _ := newClient(t, answer(nil))
				return c
			},
			wantIs: dfe.ErrNoAuthorizer,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.client(t).StatusServico(context.Background())
			if err == nil {
				t.Fatal("err = nil")
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("err = %v, want errors.Is %v", err, tt.wantIs)
			}
			if tt.wantMsg != "" && !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("err = %v, want it to contain %q", err, tt.wantMsg)
			}
		})
	}
}
