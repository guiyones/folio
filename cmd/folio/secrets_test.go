package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
)

func TestRespTecFromEnv(t *testing.T) {
	for _, k := range []string{"CNPJ", "CONTATO", "EMAIL", "FONE"} {
		t.Setenv("FOLIO_RESPTEC_"+k, "")
	}
	_, err := respTecFromEnv()
	if err == nil || !strings.Contains(err.Error(), "FOLIO_RESPTEC_CNPJ") || !strings.Contains(err.Error(), "FOLIO_RESPTEC_FONE") {
		t.Fatalf("err=%v", err)
	}
	t.Setenv("FOLIO_RESPTEC_CNPJ", "11222333000181")
	t.Setenv("FOLIO_RESPTEC_CONTATO", " Maria ")
	t.Setenv("FOLIO_RESPTEC_EMAIL", "m@example.com")
	t.Setenv("FOLIO_RESPTEC_FONE", "4130000000")
	r, err := respTecFromEnv()
	if err != nil || r.CNPJ != "11222333000181" || r.Contact != "Maria" || r.Email != "m@example.com" || r.Phone != "4130000000" {
		t.Fatalf("r=%+v err=%v", r, err)
	}

	// serve does not start with a contact every note would be refused for.
	t.Setenv("FOLIO_RESPTEC_CNPJ", "11222333000100")
	if _, err := respTecFromEnv(); err == nil || !strings.Contains(err.Error(), "responsável técnico: CNPJ inválido") {
		t.Errorf("invalid CNPJ: err = %v", err)
	}
	t.Setenv("FOLIO_RESPTEC_CNPJ", "11222333000181")
	t.Setenv("FOLIO_RESPTEC_FONE", "41300")
	if _, err := respTecFromEnv(); err == nil || !strings.Contains(err.Error(), "responsável técnico: telefone precisa ter de 6 a 14 dígitos") {
		t.Errorf("short phone: err = %v", err)
	}
}

func TestLoadCert(t *testing.T) {
	pfx, pass := dfetest.NewCert(t, "11222333000181", time.Now().AddDate(1, 0, 0))
	path := filepath.Join(t.TempDir(), "cert.pfx")
	if err := os.WriteFile(path, pfx, 0o600); err != nil {
		t.Fatalf("writing pfx: %v", err)
	}

	t.Setenv("FOLIO_PFX_PASSWORD", pass)
	cert, err := loadCert(path)
	if err != nil || cert.CNPJ != "11222333000181" {
		t.Fatalf("cert = %+v, err = %v", cert, err)
	}

	_, err = loadCert(filepath.Join(t.TempDir(), "nenhum.pfx"))
	if !errors.Is(err, fs.ErrNotExist) || !strings.HasPrefix(err.Error(), "lendo o certificado: ") {
		t.Errorf("missing file: err = %v", err)
	}

	t.Setenv("FOLIO_PFX_PASSWORD", pass+"x")
	_, err = loadCert(path)
	if !errors.Is(err, dfe.ErrBadPassword) || err.Error() != "abrindo "+path+": senha do certificado incorreta" {
		t.Errorf("wrong password: err = %v", err)
	}
}
