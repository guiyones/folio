package main

import (
	"bytes"
	"context"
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

// nfeArgs prepares a test certificate, the example emitter and the given
// note, and returns the arguments of "nfe montar" plus the output folder.
func nfeArgs(t *testing.T, notePath string) ([]string, string) {
	t.Helper()

	pfx, pass := dfetest.NewCert(t, "11222333000181", time.Now().AddDate(1, 0, 0))
	t.Setenv("FOLIO_PFX_PASSWORD", pass)
	pfxPath := filepath.Join(t.TempDir(), "cert.pfx")
	if err := os.WriteFile(pfxPath, pfx, 0o600); err != nil {
		t.Fatalf("writing pfx: %v", err)
	}
	outDir := filepath.Join(t.TempDir(), "out")
	return []string{
		"montar", "--pfx", pfxPath,
		"--emitente", "../../docs/exemplos/emitente.json",
		"--nota", notePath,
		"--serie", "1", "--numero", "7", "--amb", "2", "--out", outDir,
	}, outDir
}

func setRespTec(t *testing.T) {
	t.Helper()
	t.Setenv("FOLIO_RESPTEC_CNPJ", "11222333000181")
	t.Setenv("FOLIO_RESPTEC_CONTATO", "Fulano de Tal")
	t.Setenv("FOLIO_RESPTEC_EMAIL", "fulano@example.com")
	t.Setenv("FOLIO_RESPTEC_FONE", "4130000000")
}

func TestNfeMontarWrites(t *testing.T) {
	setRespTec(t)
	args, outDir := nfeArgs(t, "../../docs/exemplos/nota.json")

	var out bytes.Buffer
	if err := nfe(context.Background(), args, &out); err != nil {
		t.Fatalf("nfe montar: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "chave ") {
		t.Errorf("output without chave: %q", out.String())
	}

	files, err := filepath.Glob(filepath.Join(outDir, "*-assinada.xml"))
	if err != nil || len(files) != 1 {
		t.Fatalf("files = %v, err = %v", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatalf("reading: %v", err)
	}
	if !bytes.HasPrefix(data, []byte("<NFe")) {
		t.Errorf("file starts with %.20q", data)
	}
	if !strings.Contains(out.String(), files[0]) {
		t.Errorf("output lacks the path %s: %q", files[0], out.String())
	}
	if st, err := os.Stat(files[0]); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, err = %v", st, err)
	}
}

func TestNfeMontarProblems(t *testing.T) {
	setRespTec(t)
	note := filepath.Join(t.TempDir(), "nota.json")
	if err := os.WriteFile(note, []byte(`{"nat_op":"Venda","items":[],"payments":[]}`), 0o600); err != nil {
		t.Fatalf("writing note: %v", err)
	}
	args, outDir := nfeArgs(t, note)

	var out bytes.Buffer
	if err := nfe(context.Background(), args, &out); err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(out.String(), "a nota precisa de pelo menos um item") {
		t.Errorf("problems not printed: %q", out.String())
	}
	if files, _ := filepath.Glob(filepath.Join(outDir, "*")); len(files) != 0 { // a missing folder just means nothing was written
		t.Errorf("files written: %v", files)
	}
}

func TestNfeMontarNoRespTec(t *testing.T) {
	for _, v := range []string{"CNPJ", "CONTATO", "EMAIL", "FONE"} {
		t.Setenv("FOLIO_RESPTEC_"+v, "")
	}
	args, _ := nfeArgs(t, "../../docs/exemplos/nota.json")

	err := nfe(context.Background(), args, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "FOLIO_RESPTEC_CNPJ") {
		t.Errorf("err = %v", err)
	}
}

func TestNfeMontarWrongCertificate(t *testing.T) {
	setRespTec(t)
	args, _ := nfeArgs(t, "../../docs/exemplos/nota.json")
	pfx, pass := dfetest.NewCert(t, "12345678000195", time.Now().AddDate(1, 0, 0))
	t.Setenv("FOLIO_PFX_PASSWORD", pass)
	if err := os.WriteFile(args[2], pfx, 0o600); err != nil {
		t.Fatalf("writing pfx: %v", err)
	}

	err := nfe(context.Background(), args, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "o emitente.json é de 11222333000181, mas o certificado é de 12345678000195") {
		t.Errorf("err = %v", err)
	}
}

func TestReadJSONRejects(t *testing.T) {
	tests := []struct {
		name, body, want string
	}{
		{"UnknownField", `{"nat_op":"Venda","natop":"x"}`, `lendo nota.json: json: unknown field "natop"`},
		{"TrailingData", `{"nat_op":"Venda"} {"nat_op":"Outra"}`, "lendo nota.json: dados depois do objeto JSON"},
		{"Malformed", `{"nat_op":`, "lendo nota.json: unexpected EOF"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "nota.json")
			if err := os.WriteFile(path, []byte(tt.body), 0o600); err != nil {
				t.Fatalf("writing note: %v", err)
			}
			var note dfe.NoteInput
			err := readJSON(path, &note)
			if err == nil || err.Error() != tt.want {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestReadJSONMissingFile(t *testing.T) {
	var note dfe.NoteInput
	err := readJSON(filepath.Join(t.TempDir(), "nota.json"), &note)
	if !errors.Is(err, fs.ErrNotExist) || !strings.HasPrefix(err.Error(), "lendo nota.json: ") {
		t.Errorf("err = %v", err)
	}
}

func TestNfeMontarExpiredCertificate(t *testing.T) {
	setRespTec(t)
	args, outDir := nfeArgs(t, "../../docs/exemplos/nota.json")
	expired := time.Now().AddDate(0, 0, -3)
	pfx, pass := dfetest.NewCert(t, "11222333000181", expired)
	t.Setenv("FOLIO_PFX_PASSWORD", pass)
	if err := os.WriteFile(args[2], pfx, 0o600); err != nil {
		t.Fatalf("writing pfx: %v", err)
	}

	err := nfe(context.Background(), args, &bytes.Buffer{})
	want := "certificado vencido em " + expired.Format("02/01/2006")
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want %q", err, want)
	}
	if files, _ := filepath.Glob(filepath.Join(outDir, "*")); len(files) != 0 { // a missing folder just means nothing was written
		t.Errorf("files written: %v", files)
	}
}
