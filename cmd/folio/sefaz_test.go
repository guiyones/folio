package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
)

const testCNPJ = "11222333000181"

const statusXML = `<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4">` +
	`<retConsStatServ xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00"><tpAmb>2</tpAmb>` +
	`<verAplic>PR-v4</verAplic><cStat>107</cStat><xMotivo>Servico em Operacao</xMotivo><cUF>41</cUF>` +
	`<dhRecbto>2026-12-03T10:00:00-03:00</dhRecbto><tMed>1</tMed></retConsStatServ></nfeResultMsg>`

const cadFoundXML = `<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/CadConsultaCadastro4">` +
	`<retConsCad xmlns="http://www.portalfiscal.inf.br/nfe" versao="2.00"><infCons><verAplic>PR</verAplic><cStat>111</cStat>` +
	`<xMotivo>Consulta cadastro com uma ocorrencia</xMotivo><UF>PR</UF><CNPJ>` + testCNPJ + `</CNPJ>` +
	`<infCad><IE>1234567890</IE><CNPJ>` + testCNPJ + `</CNPJ><UF>PR</UF><cSit>1</cSit>` +
	`<xNome>EMPRESA TESTE LTDA</xNome><xFant>TESTE</xFant>` +
	`<ender><xLgr>RUA DAS FLORES</xLgr><nro>100</nro><xCpl>SALA 2</xCpl><xBairro>CENTRO</xBairro>` +
	`<cMun>4106902</cMun><xMun>CURITIBA</xMun><CEP>80010000</CEP></ender></infCad></infCons></retConsCad></nfeResultMsg>`

const cadNotFoundXML = `<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/CadConsultaCadastro4">` +
	`<retConsCad xmlns="http://www.portalfiscal.inf.br/nfe" versao="2.00"><infCons><verAplic>PR</verAplic><cStat>259</cStat>` +
	`<xMotivo>CNPJ da consulta nao cadastrado como contribuinte na UF</xMotivo><UF>PR</UF></infCons></retConsCad></nfeResultMsg>`

// fakeSefaz points the sefaz mode at a fake SEFAZ answering body, writes a
// certificate and returns its path. These tests must not run in parallel,
// because they replace package variables.
func fakeSefaz(t *testing.T, body string) string {
	t.Helper()

	srv := dfetest.NewServer(t, func(string, []byte) (int, []byte) {
		return 200, dfetest.Envelope(body)
	})

	oldFor, oldRoots := authorizerFor, sefazRootsFn
	t.Cleanup(func() { authorizerFor, sefazRootsFn = oldFor, oldRoots })
	authorizerFor = func(uf int, env dfe.Env) (dfe.Authorizer, error) {
		a, err := dfe.AuthorizerFor(uf, env)
		if err != nil {
			return dfe.Authorizer{}, err
		}
		a.StatusServico, a.ConsultaCadastro = srv.URL, srv.URL
		return a, nil
	}
	sefazRootsFn = func() (*x509.CertPool, error) { return srv.Roots, nil }

	pfx, pass := dfetest.NewCert(t, testCNPJ, time.Now().AddDate(1, 0, 0))
	t.Setenv("FOLIO_PFX_PASSWORD", pass)
	path := filepath.Join(t.TempDir(), "cert.pfx")
	if err := os.WriteFile(path, pfx, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSefazStatusPrints(t *testing.T) {
	pfx := fakeSefaz(t, statusXML)

	var out bytes.Buffer
	if err := sefaz(context.Background(), []string{"status", "--pfx", pfx}, &out); err != nil {
		t.Fatalf("sefaz status: %v", err)
	}
	if !strings.Contains(out.String(), "cStat 107: Servico em Operacao") {
		t.Errorf("out = %q", out.String())
	}
}

func TestSefazCadastroPrintsIE(t *testing.T) {
	pfx := fakeSefaz(t, cadFoundXML)

	var out bytes.Buffer
	if err := sefaz(context.Background(), []string{"cadastro", "--pfx", pfx}, &out); err != nil {
		t.Fatalf("sefaz cadastro: %v", err)
	}
	for _, want := range []string{"IE 1234567890", "situação: habilitado", "EMPRESA TESTE LTDA"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("out = %q, want it to contain %q", out.String(), want)
		}
	}
}

func TestSefazCadastroWritesEmitente(t *testing.T) {
	pfx := fakeSefaz(t, cadFoundXML)
	file := filepath.Join(t.TempDir(), "emitente.json")

	var out bytes.Buffer
	if err := sefaz(context.Background(), []string{"cadastro", "--pfx", pfx, "--emitente", file}, &out); err != nil {
		t.Fatalf("sefaz cadastro: %v", err)
	}

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"ie": "1234567890"`, `"city_code": 4106902`, `"uf": "PR"`, `"crt": 0`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("file = %s, want it to contain %q", data, want)
		}
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}

	// A second run must not overwrite what the owner may have filled in.
	err = sefaz(context.Background(), []string{"cadastro", "--pfx", pfx, "--emitente", file}, &out)
	if err == nil || !strings.Contains(err.Error(), "já existe") {
		t.Errorf("second run err = %v, want a message saying the file exists", err)
	}
}

func TestSefazCadastroNotFound(t *testing.T) {
	pfx := fakeSefaz(t, cadNotFoundXML)
	file := filepath.Join(t.TempDir(), "emitente.json")

	var out bytes.Buffer
	if err := sefaz(context.Background(), []string{"cadastro", "--pfx", pfx, "--emitente", file}, &out); err != nil {
		t.Fatalf("sefaz cadastro: %v", err)
	}
	if !strings.Contains(out.String(), "cStat 259") {
		t.Errorf("out = %q", out.String())
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("emitente file written for a CNPJ that was not found")
	}
}

func TestSefazNoPfx(t *testing.T) {
	var out bytes.Buffer
	err := sefaz(context.Background(), []string{"status"}, &out)
	if err == nil || !strings.Contains(err.Error(), "--pfx é obrigatório") {
		t.Errorf("err = %v", err)
	}
}
