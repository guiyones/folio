package dfe_test

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
)

func TestAuthorizerForPR(t *testing.T) {
	hom, err := dfe.AuthorizerFor(41, dfe.Homologation)
	if err != nil {
		t.Fatalf("hom: %v", err)
	}
	if hom.Autorizacao != "https://homologacao.nfe.sefa.pr.gov.br/nfe/NFeAutorizacao4" || hom.UF != 41 || hom.Sigla != "PR" || hom.Env != dfe.Homologation {
		t.Errorf("hom = %+v", hom)
	}
	prod, err := dfe.AuthorizerFor(41, dfe.Production)
	if err != nil {
		t.Fatalf("prod: %v", err)
	}
	if prod.Autorizacao != "https://nfe.sefa.pr.gov.br/nfe/NFeAutorizacao4" || prod.Env != dfe.Production {
		t.Errorf("prod = %+v", prod)
	}
	for got, suffix := range map[string]string{
		prod.RetAutorizacao: "/nfe/NFeRetAutorizacao4", prod.ConsultaProtocolo: "/nfe/NFeConsultaProtocolo4",
		prod.StatusServico: "/nfe/NFeStatusServico4", prod.RecepcaoEvento: "/nfe/NFeRecepcaoEvento4",
		prod.ConsultaCadastro: "/nfe/CadConsultaCadastro4",
	} {
		if got != "https://nfe.sefa.pr.gov.br"+suffix {
			t.Errorf("got %q, want suffix %q", got, suffix)
		}
	}
}

func TestAuthorizerForOtherUF(t *testing.T) {
	if _, err := dfe.AuthorizerFor(35, dfe.Homologation); !errors.Is(err, dfe.ErrUFNotSupported) {
		t.Errorf("err = %v", err)
	}
}

func TestNewClientAuthorizerEnvMismatch(t *testing.T) {
	pfx, pass := dfetest.NewCert(t, cnpj, time.Now().AddDate(1, 0, 0))
	cert, err := dfe.LoadPFX(pfx, pass)
	if err != nil {
		t.Fatalf("load pfx: %v", err)
	}
	prod, err := dfe.AuthorizerFor(41, dfe.Production)
	if err != nil {
		t.Fatal(err)
	}

	_, err = dfe.NewClient(cert, dfe.Homologation, dfe.WithAuthorizer(prod))
	if want := "o autorizador é de produção e o cliente de homologação"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestICPBrasilRootsHasV10(t *testing.T) {
	data, err := os.ReadFile("icpbrasil/raiz-v10.pem")
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		t.Fatal("no PEM block")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if cn := cert.Subject.CommonName; cn != "Autoridade Certificadora Raiz Brasileira v10" {
		t.Errorf("CN = %q", cn)
	}
	sum := sha256.Sum256(block.Bytes)
	if got := hex.EncodeToString(sum[:]); got != dfe.ICPV10SHA256 {
		t.Errorf("sha256 = %s, want %s", got, dfe.ICPV10SHA256)
	}

	pool, err := dfe.ICPBrasilRoots()
	if err != nil || pool == nil {
		t.Fatalf("roots: %v", err)
	}
}

func TestAuthorizerMissing(t *testing.T) {
	c, _ := newClient(t, answer(nil))
	if _, err := c.StatusServico(context.Background()); !errors.Is(err, dfe.ErrNoAuthorizer) {
		t.Errorf("status err = %v", err)
	}
	if _, err := c.ConsultaCadastro(context.Background(), cnpj); !errors.Is(err, dfe.ErrNoAuthorizer) {
		t.Errorf("cadastro err = %v", err)
	}
}

// authClient returns a client whose authorizer points at a fake SEFAZ that
// answers with h.
func authClient(t *testing.T, h dfetest.Handler) (*dfe.Client, *dfetest.Server) {
	t.Helper()

	srv := dfetest.NewServer(t, h)
	pfx, pass := dfetest.NewCert(t, cnpj, time.Now().AddDate(1, 0, 0))
	cert, err := dfe.LoadPFX(pfx, pass)
	if err != nil {
		t.Fatalf("load pfx: %v", err)
	}
	a, err := dfe.AuthorizerFor(41, dfe.Homologation)
	if err != nil {
		t.Fatal(err)
	}
	a.StatusServico, a.ConsultaCadastro = srv.URL, srv.URL

	c, err := dfe.NewClient(cert, dfe.Homologation, dfe.WithAuthorizer(a), dfe.WithRootCAs(srv.Roots))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return c, srv
}

func contains(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("request lacks %s", w)
		}
	}
}
