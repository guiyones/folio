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

// fakeSefaz returns a fake SEFAZ answering body for the sefaz mode, writes
// a certificate and returns its path.
func fakeSefaz(t *testing.T, body string) (sefazDeps, string) {
	t.Helper()

	srv := dfetest.NewServer(t, func(string, []byte) (int, []byte) {
		return 200, dfetest.Envelope(body)
	})

	sf := sefazDeps{
		roots: func() (*x509.CertPool, error) { return srv.Roots, nil },
		authorizer: func(uf int, env dfe.Env) (dfe.Authorizer, error) {
			a, err := dfe.AuthorizerFor(uf, env)
			if err != nil {
				return dfe.Authorizer{}, err
			}
			a.StatusServico, a.ConsultaCadastro = srv.URL, srv.URL
			return a, nil
		},
	}

	pfx, pass := dfetest.NewCert(t, testCNPJ, time.Now().AddDate(1, 0, 0))
	t.Setenv("FOLIO_PFX_PASSWORD", pass)
	path := filepath.Join(t.TempDir(), "cert.pfx")
	if err := os.WriteFile(path, pfx, 0o600); err != nil {
		t.Fatal(err)
	}
	return sf, path
}

func TestSefazStatusPrints(t *testing.T) {
	sf, pfx := fakeSefaz(t, statusXML)

	var out bytes.Buffer
	if err := sefaz(context.Background(), sf, []string{"status", "--pfx", pfx}, &out); err != nil {
		t.Fatalf("sefaz status: %v", err)
	}
	if !strings.Contains(out.String(), "cStat 107: Servico em Operacao") {
		t.Errorf("out = %q", out.String())
	}
}

func TestSefazCadastroPrintsIE(t *testing.T) {
	sf, pfx := fakeSefaz(t, cadFoundXML)

	var out bytes.Buffer
	if err := sefaz(context.Background(), sf, []string{"cadastro", "--pfx", pfx}, &out); err != nil {
		t.Fatalf("sefaz cadastro: %v", err)
	}
	for _, want := range []string{"IE 1234567890", "situação: habilitado", "EMPRESA TESTE LTDA"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("out = %q, want it to contain %q", out.String(), want)
		}
	}
}

func TestSefazCadastroWritesEmitente(t *testing.T) {
	sf, pfx := fakeSefaz(t, cadFoundXML)
	file := filepath.Join(t.TempDir(), "emitente.json")

	var out bytes.Buffer
	if err := sefaz(context.Background(), sf, []string{"cadastro", "--pfx", pfx, "--emitente", file}, &out); err != nil {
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
	// SEFAZ does not say the CRT, and admin emitente refuses 0.
	const warn = `emitente.json gravado com "crt": 0; preencha "crt" (1 Simples Nacional ou 4 MEI) antes de folio admin emitente`
	if !strings.Contains(out.String(), warn) {
		t.Errorf("out = %q, want it to contain %q", out.String(), warn)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}

	// A second run must not overwrite what the owner may have filled in.
	err = sefaz(context.Background(), sf, []string{"cadastro", "--pfx", pfx, "--emitente", file}, &out)
	if err == nil || !strings.Contains(err.Error(), "já existe") {
		t.Errorf("second run err = %v, want a message saying the file exists", err)
	}
}

func TestSefazCadastroNotFound(t *testing.T) {
	tests := []struct {
		name     string
		emitente bool
		wantErr  string
	}{
		{name: "query", wantErr: "nenhum cadastro encontrado"},
		{name: "emitente", emitente: true, wantErr: "nenhum cadastro encontrado; emitente.json não foi gravado"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sf, pfx := fakeSefaz(t, cadNotFoundXML)
			file := filepath.Join(t.TempDir(), "emitente.json")
			args := []string{"cadastro", "--pfx", pfx}
			if tt.emitente {
				args = append(args, "--emitente", file)
			}

			var out bytes.Buffer
			err := sefaz(context.Background(), sf, args, &out)
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
			if !strings.Contains(out.String(), "cStat 259: CNPJ da consulta nao cadastrado") {
				t.Errorf("out = %q", out.String())
			}
			if _, err := os.Stat(file); err == nil {
				t.Error("emitente file written for a CNPJ that was not found")
			}
		})
	}
}

func TestSefazStatusNotOperating(t *testing.T) {
	sf, pfx := fakeSefaz(t, strings.Replace(strings.Replace(statusXML,
		"<cStat>107</cStat>", "<cStat>108</cStat>", 1),
		"Servico em Operacao", "Servico Paralisado Momentaneamente", 1))

	var out bytes.Buffer
	err := sefaz(context.Background(), sf, []string{"status", "--pfx", pfx}, &out)
	if want := "a SEFAZ não está em operação (esperado 107)"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if !strings.Contains(out.String(), "cStat 108: Servico Paralisado Momentaneamente") {
		t.Errorf("out = %q", out.String())
	}
}

func TestSefazNoPfx(t *testing.T) {
	var out bytes.Buffer
	err := sefaz(context.Background(), liveSefaz(), []string{"status"}, &out)
	if err == nil || !strings.Contains(err.Error(), "--pfx é obrigatório") {
		t.Errorf("err = %v", err)
	}
}

// infCad returns one registration of testCNPJ with ie and cSit, for cadXML.
func infCad(ie, cSit string) string {
	return `<infCad><IE>` + ie + `</IE><CNPJ>` + testCNPJ + `</CNPJ><UF>PR</UF><cSit>` + cSit + `</cSit>` +
		`<xNome>EMPRESA TESTE LTDA</xNome><ender><xLgr>RUA DAS FLORES</xLgr><nro>100</nro>` +
		`<xBairro>CENTRO</xBairro><cMun>4106902</cMun><xMun>CURITIBA</xMun><CEP>80010000</CEP></ender></infCad>`
}

// cadXML wraps the registrations in a CadConsultaCadastro answer.
func cadXML(infCads ...string) string {
	return `<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/CadConsultaCadastro4">` +
		`<retConsCad xmlns="http://www.portalfiscal.inf.br/nfe" versao="2.00"><infCons><verAplic>PR</verAplic><cStat>111</cStat>` +
		`<xMotivo>Consulta cadastro com ocorrencias</xMotivo><UF>PR</UF><CNPJ>` + testCNPJ + `</CNPJ>` +
		strings.Join(infCads, "") + `</infCons></retConsCad></nfeResultMsg>`
}

func TestSefazCadastroEmitenteNeedsOneEnabledIE(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr string
		wantIE  string
	}{
		{
			name:    "none-enabled",
			body:    cadXML(infCad("1111111111", "0")),
			wantErr: "nenhuma IE habilitada; emitente.json não foi gravado",
		},
		{
			name:    "two-enabled",
			body:    cadXML(infCad("1111111111", "1"), infCad("2222222222", "1")),
			wantErr: "2 IEs habilitadas (1111111111, 2222222222); emitente.json não foi gravado",
		},
		{
			name:   "one-enabled-among-others",
			body:   cadXML(infCad("1111111111", "0"), infCad("2222222222", "1")),
			wantIE: "2222222222",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sf, pfx := fakeSefaz(t, tt.body)
			file := filepath.Join(t.TempDir(), "emitente.json")

			var out bytes.Buffer
			err := sefaz(context.Background(), sf, []string{"cadastro", "--pfx", pfx, "--emitente", file}, &out)
			if !strings.Contains(out.String(), "IE 1111111111") {
				t.Errorf("out = %q, want the registrations printed", out.String())
			}

			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Errorf("err = %v, want %q", err, tt.wantErr)
				}
				if _, err := os.Stat(file); err == nil {
					t.Error("emitente file written")
				}
				return
			}

			if err != nil {
				t.Fatalf("sefaz cadastro: %v", err)
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if want := `"ie": "` + tt.wantIE + `"`; !strings.Contains(string(data), want) {
				t.Errorf("file = %s, want it to contain %q", data, want)
			}
		})
	}
}

func TestSefazCadastroOtherCNPJ(t *testing.T) {
	const other = "99888777000166"

	t.Run("emitente-refused", func(t *testing.T) {
		sf, pfx := fakeSefaz(t, cadFoundXML)
		file := filepath.Join(t.TempDir(), "emitente.json")

		var out bytes.Buffer
		err := sefaz(context.Background(), sf, []string{"cadastro", "--pfx", pfx, "--cnpj", other, "--emitente", file}, &out)
		want := "--emitente só grava o emitente do próprio certificado (" + testCNPJ + "), não de " + other
		if err == nil || err.Error() != want {
			t.Errorf("err = %v, want %q", err, want)
		}
		if _, err := os.Stat(file); err == nil {
			t.Error("emitente file written for another CNPJ")
		}
	})

	t.Run("query-allowed", func(t *testing.T) {
		sf, pfx := fakeSefaz(t, cadFoundXML)

		var out bytes.Buffer
		if err := sefaz(context.Background(), sf, []string{"cadastro", "--pfx", pfx, "--cnpj", other}, &out); err != nil {
			t.Fatalf("sefaz cadastro: %v", err)
		}
		if !strings.Contains(out.String(), "IE 1234567890") {
			t.Errorf("out = %q", out.String())
		}
	})
}

func TestSefazErrorsHaveContext(t *testing.T) {
	tests := []struct {
		name string
		body string
		args func(pfx string) []string
		pass string
		want func(pfx string) string
	}{
		{
			name: "wrong-password",
			body: statusXML,
			args: func(pfx string) []string { return []string{"status", "--pfx", pfx} },
			pass: "errada",
			want: func(pfx string) string { return "abrindo " + pfx + ": " },
		},
		{
			name: "status-call",
			body: `<nfeResultMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4"/>`,
			args: func(pfx string) []string { return []string{"status", "--pfx", pfx} },
			want: func(string) string { return "sefaz status: " },
		},
		{
			name: "cadastro-call",
			body: cadFoundXML,
			args: func(pfx string) []string { return []string{"cadastro", "--pfx", pfx, "--cnpj", "123"} },
			want: func(string) string { return "sefaz cadastro: cnpj[123]: " },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sf, pfx := fakeSefaz(t, tt.body)
			if tt.pass != "" {
				t.Setenv("FOLIO_PFX_PASSWORD", tt.pass)
			}

			var out bytes.Buffer
			err := sefaz(context.Background(), sf, tt.args(pfx), &out)
			if want := tt.want(pfx); err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("err = %v, want it to start with %q", err, want)
			}
		})
	}
}
