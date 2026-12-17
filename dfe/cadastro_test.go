package dfe_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
)

func cadReturn(inner string) []byte {
	return dfetest.Envelope(`<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/CadConsultaCadastro4">` +
		`<retConsCad xmlns="http://www.portalfiscal.inf.br/nfe" versao="2.00">` + inner + `</retConsCad></nfeResultMsg>`)
}

func TestConsultaCadastro(t *testing.T) {
	c, srv := authClient(t, answer(cadReturn(`<infCons><verAplic>PR</verAplic><cStat>111</cStat>`+
		`<xMotivo>Consulta cadastro com uma ocorrencia</xMotivo><UF>PR</UF><CNPJ>`+cnpj+`</CNPJ>`+
		`<infCad><IE>1234567890</IE><CNPJ>`+cnpj+`</CNPJ><UF>PR</UF><cSit>1</cSit>`+
		`<xNome>EMPRESA TESTE LTDA</xNome><xFant>TESTE</xFant>`+
		`<ender><xLgr>RUA DAS FLORES</xLgr><nro>100</nro><xCpl>SALA 2</xCpl><xBairro>CENTRO</xBairro>`+
		`<cMun>4106902</cMun><xMun>CURITIBA</xMun><CEP>80010000</CEP></ender></infCad></infCons>`)))

	r, err := c.ConsultaCadastro(context.Background(), cnpj)
	if err != nil {
		t.Fatalf("cadastro: %v", err)
	}
	want := dfe.Cadastro{
		CNPJ: cnpj, IE: "1234567890", Name: "EMPRESA TESTE LTDA", Fantasy: "TESTE", Situation: "1",
		Street: "RUA DAS FLORES", Number: "100", Complement: "SALA 2", District: "CENTRO",
		CityName: "CURITIBA", CEP: "80010000", CityCode: 4106902,
	}
	if r.CStat != "111" || len(r.Found) != 1 || r.Found[0] != want {
		t.Errorf("result = %+v", r)
	}

	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("got %d requests", len(reqs))
	}
	if reqs[0].Action != "http://www.portalfiscal.inf.br/nfe/wsdl/CadConsultaCadastro4/consultaCadastro" {
		t.Errorf("action = %q", reqs[0].Action)
	}
	contains(t, string(reqs[0].Body), `<ConsCad`, `versao="2.00"`, "<xServ>CONS-CAD</xServ>", "<UF>PR</UF>", "<CNPJ>"+cnpj+"</CNPJ>")
}

func TestConsultaCadastroNotFound(t *testing.T) {
	c, _ := authClient(t, answer(cadReturn(`<infCons><verAplic>PR</verAplic><cStat>259</cStat>`+
		`<xMotivo>CNPJ da consulta nao cadastrado como contribuinte na UF</xMotivo><UF>PR</UF></infCons>`)))

	r, err := c.ConsultaCadastro(context.Background(), cnpj)
	if err != nil {
		t.Fatalf("cadastro: %v", err)
	}
	if r.CStat != "259" || len(r.Found) != 0 {
		t.Errorf("result = %+v", r)
	}
}

func TestConsultaCadastroErrors(t *testing.T) {
	tests := []struct {
		name     string
		client   func(t *testing.T) (*dfe.Client, *dfetest.Server)
		cnpj     string
		wantIs   error
		wantMsg  string
		wantReqs int
	}{
		{
			name: "no-retConsCad",
			client: func(t *testing.T) (*dfe.Client, *dfetest.Server) {
				return authClient(t, answer(dfetest.Envelope(
					`<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/CadConsultaCadastro4"><outro/></nfeResultMsg>`)))
			},
			cnpj:     cnpj,
			wantMsg:  "a resposta não tem retConsCad",
			wantReqs: 1,
		},
		{
			name: "short-cnpj",
			client: func(t *testing.T) (*dfe.Client, *dfetest.Server) {
				return authClient(t, answer(nil))
			},
			cnpj:    "1122233300018",
			wantMsg: "precisa ter 14 dígitos",
		},
		{
			name: "formatted-cnpj",
			client: func(t *testing.T) (*dfe.Client, *dfetest.Server) {
				return authClient(t, answer(nil))
			},
			cnpj:    "11.222.333/0001-81",
			wantMsg: "precisa ter 14 dígitos",
		},
		{
			name: "no-authorizer",
			client: func(t *testing.T) (*dfe.Client, *dfetest.Server) {
				return newClient(t, answer(nil))
			},
			cnpj:   cnpj,
			wantIs: dfe.ErrNoAuthorizer,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, srv := tt.client(t)
			_, err := c.ConsultaCadastro(context.Background(), tt.cnpj)
			if err == nil {
				t.Fatal("err = nil")
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("err = %v, want errors.Is %v", err, tt.wantIs)
			}
			if tt.wantMsg != "" && !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("err = %v, want it to contain %q", err, tt.wantMsg)
			}
			if got := len(srv.Requests()); got != tt.wantReqs {
				t.Errorf("SEFAZ got %d requests, want %d", got, tt.wantReqs)
			}
		})
	}
}
