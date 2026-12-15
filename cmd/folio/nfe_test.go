package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
	"github.com/guiyones/folio/internal/danfe"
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
	if err := nfe(context.Background(), liveSefaz(), args, &out); err != nil {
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
	if err := nfe(context.Background(), liveSefaz(), args, &out); err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(out.String(), "a nota precisa de pelo menos um item") {
		t.Errorf("problems not printed: %q", out.String())
	}
	if files := glob(t, filepath.Join(outDir, "*")); len(files) != 0 {
		t.Errorf("files written: %v", files)
	}
}

func TestNfeMontarNoRespTec(t *testing.T) {
	for _, v := range []string{"CNPJ", "CONTATO", "EMAIL", "FONE"} {
		t.Setenv("FOLIO_RESPTEC_"+v, "")
	}
	args, _ := nfeArgs(t, "../../docs/exemplos/nota.json")

	err := nfe(context.Background(), liveSefaz(), args, &bytes.Buffer{})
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

	err := nfe(context.Background(), liveSefaz(), args, &bytes.Buffer{})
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

	err := nfe(context.Background(), liveSefaz(), args, &bytes.Buffer{})
	want := "certificado vencido em " + expired.Format("02/01/2006")
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want %q", err, want)
	}
	if files := glob(t, filepath.Join(outDir, "*")); len(files) != 0 {
		t.Errorf("files written: %v", files)
	}
}

var keyInBody = regexp.MustCompile(`Id="NFe([0-9]{44})"`)

// fakeAuthorizer returns a fake SEFAZ for the nfe mode whose handler gets
// the access key of the note in the request (empty when the call has none),
// and whose wait between lot lookups is instant.
func fakeAuthorizer(t *testing.T, h func(action, key string) []byte) sefazDeps {
	t.Helper()

	srv := dfetest.NewServer(t, func(action string, body []byte) (int, []byte) {
		var key string
		if m := keyInBody.FindSubmatch(body); m != nil {
			key = string(m[1])
		} else if i := bytes.Index(body, []byte("<chNFe>")); i >= 0 {
			key = string(body[i+7 : i+7+44])
		}
		resp := h(action, key)
		if resp == nil {
			return 500, dfetest.Fault("Server", "falha")
		}
		return 200, resp
	})

	return sefazDeps{
		roots: func() (*x509.CertPool, error) { return srv.Roots, nil },
		authorizer: func(uf int, env dfe.Env) (dfe.Authorizer, error) {
			a, err := dfe.AuthorizerFor(uf, env)
			if err != nil {
				return dfe.Authorizer{}, err
			}
			a.Autorizacao, a.RetAutorizacao, a.ConsultaProtocolo = srv.URL, srv.URL, srv.URL
			return a, nil
		},
		wait: func(context.Context, time.Duration) error { return nil },
	}
}

const (
	actAutorizacao    = "http://www.portalfiscal.inf.br/nfe/wsdl/NFeAutorizacao4/nfeAutorizacaoLote"
	actRetAutorizacao = "http://www.portalfiscal.inf.br/nfe/wsdl/NFeRetAutorizacao4/nfeRetAutorizacaoLote"
	actConsulta       = "http://www.portalfiscal.inf.br/nfe/wsdl/NFeConsultaProtocolo4/nfeConsultaNF"
)

// emitirArgs is nfeArgs for the emitir subcommand.
func emitirArgs(t *testing.T, notePath string) ([]string, string) {
	t.Helper()
	args, outDir := nfeArgs(t, notePath)
	args[0] = "emitir"
	return args, outDir
}

func TestNfeEmitirAuthorized(t *testing.T) {
	setRespTec(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.AutorizacaoResponse("104", "Lote processado", "", dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", "141260000000001"))
	})
	args, outDir := emitirArgs(t, "../../docs/exemplos/nota.json")

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, args, &out); err != nil {
		t.Fatalf("nfe emitir: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "autorizada, protocolo 141260000000001") {
		t.Errorf("out = %q", out.String())
	}
	for _, pat := range []string{"*-assinada.xml", "*-proc.xml"} {
		files, err := filepath.Glob(filepath.Join(outDir, pat))
		if err != nil || len(files) != 1 {
			t.Fatalf("%s: files = %v, err = %v", pat, files, err)
		}
		if st, err := os.Stat(files[0]); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode = %v, err = %v", pat, st, err)
		}
	}
}

func TestNfeEmitirRejected(t *testing.T) {
	setRespTec(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.AutorizacaoResponse("104", "Lote processado", "", dfetest.ProtNFe(key, "778", "NCM inexistente", "000000000000000"))
	})
	args, outDir := emitirArgs(t, "../../docs/exemplos/nota.json")

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, args, &out); err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(out.String(), "rejeitada (778): NCM inexistente") {
		t.Errorf("out = %q", out.String())
	}
	if files := glob(t, filepath.Join(outDir, "*-proc.xml")); len(files) != 0 {
		t.Errorf("proc written: %v", files)
	}
	if files := glob(t, filepath.Join(outDir, "*-assinada.xml")); len(files) != 1 {
		t.Errorf("signed not kept: %v", files)
	}
}

func TestNfeEmitirDenied(t *testing.T) {
	setRespTec(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.AutorizacaoResponse("104", "Lote processado", "", dfetest.ProtNFe(key, "302", "Uso Denegado: Irregularidade fiscal do destinatario", "141260000000002"))
	})
	args, outDir := emitirArgs(t, "../../docs/exemplos/nota.json")

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, args, &out); err == nil {
		t.Fatal("expected an error")
	}
	checkDenied(t, out.String(), outDir)
}

// checkDenied fails the test unless out tells the denial of note 7 of
// series 1 and its -proc.xml was written in outDir.
func checkDenied(t *testing.T, out, outDir string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(outDir, "*-proc.xml"))
	if err != nil || len(files) != 1 {
		t.Fatalf("proc files = %v, err = %v; out = %q", files, err, out)
	}
	if !bytes.Contains(mustRead(t, files[0]), []byte("<cStat>302</cStat>")) {
		t.Errorf("proc without the protNFe of the denial")
	}
	if st, err := os.Stat(files[0]); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, err = %v", st, err)
	}
	want := "denegada (302): Uso Denegado: Irregularidade fiscal do destinatario\n" +
		"o número 7 da série 1 foi gasto e não pode ser usado de novo\n" + files[0] + "\n"
	if !strings.Contains(out, want) {
		t.Errorf("out = %q, want %q", out, want)
	}
}

func TestNfeConsultarDenied(t *testing.T) {
	pfx, signed := signedFile(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.ConsultaResponse("302", "x", key, dfetest.ProtNFe(key, "302", "Uso Denegado: Irregularidade fiscal do destinatario", "141260000000006"), "")
	})

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, []string{"consultar", "--pfx", pfx, "--xml", signed}, &out); err == nil {
		t.Fatal("expected an error")
	}
	checkDenied(t, out.String(), filepath.Dir(signed))
}

func TestNfeEmitirNumberUsed(t *testing.T) {
	setRespTec(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.AutorizacaoResponse("104", "Lote processado", "", dfetest.ProtNFe(key, "539", "Duplicidade de NF-e com diferenca na Chave de Acesso", "000000000000000"))
	})
	args, outDir := nfeArgs(t, "../../docs/exemplos/nota.json")

	// An earlier note with the same number (another cNF, so another key) and
	// one with another number.
	if err := nfe(context.Background(), sf, args, &bytes.Buffer{}); err != nil {
		t.Fatalf("montar 7: %v", err)
	}
	earlier, err := filepath.Glob(filepath.Join(outDir, "*-assinada.xml"))
	if err != nil || len(earlier) != 1 {
		t.Fatalf("earlier = %v, err = %v", earlier, err)
	}
	other := slices.Clone(args)
	other[slices.Index(other, "--numero")+1] = "8"
	if err := nfe(context.Background(), sf, other, &bytes.Buffer{}); err != nil {
		t.Fatalf("montar 8: %v", err)
	}

	args[0] = "emitir"
	var out bytes.Buffer
	if err := nfe(context.Background(), sf, args, &out); err == nil {
		t.Fatal("expected an error")
	}
	got := out.String()
	if !strings.Contains(got, "número 7 da série 1 já usado com outra chave (539).") {
		t.Errorf("out = %q", got)
	}
	if want := "antes de trocar de número, consulte:\n  folio nfe consultar --pfx " + args[2] + " --xml " + earlier[0] + "\n"; !strings.Contains(got, want) {
		t.Errorf("out = %q, want %q", got, want)
	}
	if n := strings.Count(got, "folio nfe consultar"); n != 1 {
		t.Errorf("%d notes suggested, want only the earlier one: %q", n, got)
	}
}

func TestNfeEmitirNumberUsedNoEarlier(t *testing.T) {
	setRespTec(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.AutorizacaoResponse("104", "Lote processado", "", dfetest.ProtNFe(key, "539", "Duplicidade de NF-e com diferenca na Chave de Acesso", "000000000000000"))
	})
	args, outDir := emitirArgs(t, "../../docs/exemplos/nota.json")

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, args, &out); err == nil {
		t.Fatal("expected an error")
	}
	want := "não achei nota anterior com este número em " + outDir
	if !strings.Contains(out.String(), want) || !strings.Contains(out.String(), "outro sistema") {
		t.Errorf("out = %q, want %q", out.String(), want)
	}
}

func TestNfeEmitirTimeoutSuggestsConsultar(t *testing.T) {
	setRespTec(t)
	sf := fakeAuthorizer(t, func(string, string) []byte { return nil })
	args, outDir := emitirArgs(t, "../../docs/exemplos/nota.json")

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, args, &out); err == nil {
		t.Fatal("expected an error")
	}
	signed, err := filepath.Glob(filepath.Join(outDir, "*-assinada.xml"))
	if err != nil || len(signed) != 1 {
		t.Fatalf("signed not written before sending: %v, err = %v", signed, err)
	}
	if want := "folio nfe consultar --pfx " + args[2] + " --xml " + signed[0]; !strings.Contains(out.String(), want) {
		t.Errorf("out = %q", out.String())
	}
}

func TestNfeEmitirPendingThenAuthorized(t *testing.T) {
	setRespTec(t)
	calls := 0
	var sent string // the lot lookup carries only the receipt, so keep the key sent
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		switch action {
		case actAutorizacao:
			sent = key
			return dfetest.AutorizacaoResponse("103", "Lote recebido com sucesso", "411000000000001", "")
		case actRetAutorizacao:
			calls++
			if calls < 3 {
				return dfetest.RetAutorizacaoResponse("105", "Lote em processamento", "411000000000001", "")
			}
			return dfetest.RetAutorizacaoResponse("104", "Lote processado", "411000000000001", dfetest.ProtNFe(sent, "100", "Autorizado o uso da NF-e", "141260000000003"))
		}
		return nil
	})
	waits := 0
	sf.wait = func(context.Context, time.Duration) error { waits++; return nil }
	args, outDir := emitirArgs(t, "../../docs/exemplos/nota.json")

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, args, &out); err != nil {
		t.Fatalf("nfe emitir: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "autorizada, protocolo 141260000000003") || calls != 3 || waits != 3 {
		t.Errorf("out = %q, calls = %d, waits = %d", out.String(), calls, waits)
	}
	if files := glob(t, filepath.Join(outDir, "*-proc.xml")); len(files) != 1 {
		t.Errorf("proc files = %v", files)
	}
}

func TestNfeEmitirPendingForever(t *testing.T) {
	setRespTec(t)
	calls := 0
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		if action == actAutorizacao {
			return dfetest.AutorizacaoResponse("103", "Lote recebido com sucesso", "411000000000001", "")
		}
		calls++
		return dfetest.RetAutorizacaoResponse("105", "Lote em processamento", "411000000000001", "")
	})
	args, _ := emitirArgs(t, "../../docs/exemplos/nota.json")

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, args, &out); err == nil {
		t.Fatal("expected an error")
	}
	if calls != 5 || !strings.Contains(out.String(), "folio nfe consultar") {
		t.Errorf("calls = %d, out = %q", calls, out.String())
	}
}

func TestNfeEmitirReciboLost(t *testing.T) {
	setRespTec(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		if action == actAutorizacao {
			return dfetest.AutorizacaoResponse("103", "Lote recebido com sucesso", "411000000000001", "")
		}
		return dfetest.RetAutorizacaoResponse("106", "Lote nao localizado", "411000000000001", "")
	})
	args, _ := emitirArgs(t, "../../docs/exemplos/nota.json")

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, args, &out); err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(out.String(), "folio nfe consultar") {
		t.Errorf("out = %q", out.String())
	}
}

func TestNfeEmitirDuplicate(t *testing.T) {
	setRespTec(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.AutorizacaoResponse("104", "Lote processado", "", dfetest.ProtNFe(key, "204", "Duplicidade de NF-e", "000000000000000"))
	})
	args, _ := emitirArgs(t, "../../docs/exemplos/nota.json")

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, args, &out); err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(out.String(), "nota já autorizada com esta chave (204)") || !strings.Contains(out.String(), "folio nfe consultar --pfx "+args[2]+" --xml ") {
		t.Errorf("out = %q", out.String())
	}
}

// signedFile runs emitir against a timeout and returns the pfx path and the
// signed XML it left behind.
func signedFile(t *testing.T) (pfx, signed string) {
	t.Helper()
	return signedFileEnv(t, "2")
}

// signedFileEnv is signedFile for a note built with --amb amb.
func signedFileEnv(t *testing.T, amb string) (pfx, signed string) {
	t.Helper()
	setRespTec(t)
	sf := fakeAuthorizer(t, func(string, string) []byte { return nil })
	args, outDir := emitirArgs(t, "../../docs/exemplos/nota.json")
	args[slices.Index(args, "--amb")+1] = amb
	if err := nfe(context.Background(), sf, args, &bytes.Buffer{}); err == nil {
		t.Fatal("expected a timeout")
	}
	files, err := filepath.Glob(filepath.Join(outDir, "*-assinada.xml"))
	if err != nil || len(files) != 1 {
		t.Fatalf("files = %v, err = %v", files, err)
	}
	return args[2], files[0]
}

func TestNfeConsultarWritesProc(t *testing.T) {
	pfx, signed := signedFile(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.ConsultaResponse("100", "Autorizado o uso da NF-e", key, dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", "141260000000004"), "")
	})

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, []string{"consultar", "--pfx", pfx, "--xml", signed}, &out); err != nil {
		t.Fatalf("nfe consultar: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "autorizada, protocolo 141260000000004") {
		t.Errorf("out = %q", out.String())
	}
	proc := strings.TrimSuffix(signed, "-assinada.xml") + "-proc.xml"
	data, err := os.ReadFile(proc)
	if err != nil || !bytes.Contains(data, []byte("<nfeProc")) {
		t.Errorf("proc = %.40q, err = %v", data, err)
	}
	if st, err := os.Stat(proc); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, err = %v", st, err)
	}
}

func TestNfeConsultarCancelled(t *testing.T) {
	pfx, signed := signedFile(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.ConsultaResponse("101", "Cancelamento de NF-e homologado", key, dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", "141260000000004"), "")
	})

	var out bytes.Buffer
	err := nfe(context.Background(), sf, []string{"consultar", "--pfx", pfx, "--xml", signed}, &out)
	if err == nil || !strings.Contains(err.Error(), "nota cancelada") {
		t.Errorf("err = %v, want nota cancelada", err)
	}
	if out.String() != "cancelada (101): Cancelamento de NF-e homologado\n" {
		t.Errorf("out = %q", out.String())
	}
	proc := strings.TrimSuffix(signed, "-assinada.xml") + "-proc.xml"
	if _, err := os.Stat(proc); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the -proc.xml of a cancelled note was written as if authorized (stat err = %v)", err)
	}
}

func TestNfeConsultarNotFound(t *testing.T) {
	pfx, signed := signedFile(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.ConsultaResponse("217", "NF-e nao consta na base de dados da SEFAZ", key, "", "")
	})

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, []string{"consultar", "--pfx", pfx, "--xml", signed}, &out); err != nil {
		t.Fatalf("217 is information, not an error: %v", err)
	}
	want := "a SEFAZ não conhece esta nota (217): reenvie a mesma nota com\n  folio nfe emitir --pfx " + pfx + " --xml " + signed + "\n"
	if !strings.Contains(out.String(), want) {
		t.Errorf("out = %q", out.String())
	}
}

func TestNfeConsultarRejected(t *testing.T) {
	pfx, signed := signedFile(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.ConsultaResponse("100", "x", key, dfetest.ProtNFe(key, "778", "NCM inexistente", "0"), "")
	})

	var out bytes.Buffer
	err := nfe(context.Background(), sf, []string{"consultar", "--pfx", pfx, "--xml", signed}, &out)
	if err == nil || !strings.Contains(out.String(), "rejeitada (778): NCM inexistente") {
		t.Errorf("err = %v, out = %q", err, out.String())
	}
}

func TestExampleNCMInvalid(t *testing.T) {
	var n dfe.NoteInput
	if err := readJSON("../../docs/exemplos/nota-ncm-invalido.json", &n); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(n.Items, func(it dfe.Item) bool { return it.NCM == "99999999" }) {
		t.Error("no item with NCM 99999999")
	}
}

func TestNfeEmitirUnavailable(t *testing.T) {
	setRespTec(t)
	sf := fakeAuthorizer(t, func(string, string) []byte {
		return dfetest.AutorizacaoResponse("108", "Servico Paralisado Momentaneamente", "", "")
	})
	args, _ := emitirArgs(t, "../../docs/exemplos/nota.json")

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, args, &out); err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(out.String(), "SEFAZ indisponível (108): Servico Paralisado Momentaneamente") || !strings.Contains(out.String(), "folio nfe consultar") {
		t.Errorf("out = %q", out.String())
	}
}

func TestNfeEmitirNotFoundIsAnError(t *testing.T) {
	var out bytes.Buffer
	err := report(dfe.AuthResult{Outcome: dfe.OutcomeNotFound, CStat: "217", Motivo: "nao consta"}, "k", "cert.pfx", "x-assinada.xml", false, &out)
	if err == nil || !strings.Contains(out.String(), "folio nfe consultar") {
		t.Errorf("err = %v, out = %q", err, out.String())
	}
}

func TestNfeEmitirUFWithoutAuthorizer(t *testing.T) {
	setRespTec(t)
	requests := 0
	sf := fakeAuthorizer(t, func(string, string) []byte { requests++; return nil })
	var note dfe.NoteInput
	if err := readJSON("../../docs/exemplos/nota.json", &note); err != nil {
		t.Fatal(err)
	}
	note.Recipient.Address.UF, note.Recipient.Address.CityCode = "SP", 3550308
	nd, err := json.Marshal(note)
	if err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(t.TempDir(), "nota.json")
	if err := os.WriteFile(notePath, nd, 0o600); err != nil {
		t.Fatal(err)
	}
	args, _ := emitirArgs(t, notePath)

	var em dfe.Emitter
	if err := readJSON("../../docs/exemplos/emitente.json", &em); err != nil {
		t.Fatal(err)
	}
	em.Address.UF, em.Address.CityCode = "SP", 3550308
	data, err := json.Marshal(em)
	if err != nil {
		t.Fatal(err)
	}
	emitPath := filepath.Join(t.TempDir(), "emitente.json")
	if err := os.WriteFile(emitPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	for i, a := range args {
		if a == "--emitente" {
			args[i+1] = emitPath
		}
	}

	err = nfe(context.Background(), sf, args, &bytes.Buffer{})
	if !errors.Is(err, dfe.ErrUFNotSupported) || requests != 0 {
		t.Errorf("err = %v, requests = %d", err, requests)
	}
}

func TestNfeConsultarUFWithoutAuthorizer(t *testing.T) {
	pfx, signed := signedFile(t)
	requests := 0
	sf := fakeAuthorizer(t, func(string, string) []byte { requests++; return nil })
	data, err := os.ReadFile(signed)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`Id="NFe41`), []byte(`Id="NFe35`), 1)
	if err := os.WriteFile(signed, data, 0o600); err != nil {
		t.Fatal(err)
	}

	err = nfe(context.Background(), sf, []string{"consultar", "--pfx", pfx, "--xml", signed}, &bytes.Buffer{})
	if !errors.Is(err, dfe.ErrUFNotSupported) || requests != 0 {
		t.Errorf("err = %v, requests = %d", err, requests)
	}
}

func TestNfeConsultarEnvFromNote(t *testing.T) {
	pfx, signed := signedFileEnv(t, "1")
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.ConsultaResponse("217", "NF-e nao consta na base de dados da SEFAZ", key, "", "")
	})
	var envs []dfe.Env
	fake := sf.authorizer
	sf.authorizer = func(uf int, env dfe.Env) (dfe.Authorizer, error) {
		envs = append(envs, env)
		return fake(uf, env)
	}

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, []string{"consultar", "--pfx", pfx, "--xml", signed}, &out); err != nil {
		t.Fatalf("nfe consultar: %v\n%s", err, out.String())
	}
	if !slices.Equal(envs, []dfe.Env{dfe.Production}) {
		t.Errorf("authorizers asked for %v, want [1]", envs)
	}
}

func TestNfeConsultarHasNoAmb(t *testing.T) {
	pfx, signed := signedFile(t)
	err := nfe(context.Background(), liveSefaz(), []string{"consultar", "--pfx", pfx, "--amb", "2", "--xml", signed}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "-amb") {
		t.Errorf("err = %v, want unknown flag -amb", err)
	}
}

func TestNfeEmitirResend(t *testing.T) {
	pfx, signed := signedFile(t)
	want, err := dfe.NoteKey(mustRead(t, signed))
	if err != nil {
		t.Fatal(err)
	}
	var sent []string
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		sent = append(sent, key)
		return dfetest.AutorizacaoResponse("104", "Lote processado", "", dfetest.ProtNFe(key, "100", "Autorizado o uso da NF-e", "141260000000005"))
	})

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, []string{"emitir", "--pfx", pfx, "--xml", signed}, &out); err != nil {
		t.Fatalf("nfe emitir --xml: %v\n%s", err, out.String())
	}
	if !slices.Equal(sent, []string{want}) {
		t.Errorf("keys sent = %v, want [%s]", sent, want)
	}
	if !strings.Contains(out.String(), "autorizada, protocolo 141260000000005") {
		t.Errorf("out = %q", out.String())
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(signed), "*-assinada.xml"))
	if err != nil || len(files) != 1 {
		t.Errorf("signed files = %v, err = %v, want only the one resent", files, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(signed), want+"-proc.xml")); err != nil {
		t.Errorf("proc: %v", err)
	}
}

func TestNfeEmitirResendDuplicate(t *testing.T) {
	pfx, signed := signedFile(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.AutorizacaoResponse("104", "Lote processado", "", dfetest.ProtNFe(key, "204", "Duplicidade de NF-e", "000000000000000"))
	})

	var out bytes.Buffer
	if err := nfe(context.Background(), sf, []string{"emitir", "--pfx", pfx, "--xml", signed}, &out); err == nil {
		t.Fatal("expected an error")
	}
	if want := "nota já autorizada com esta chave (204); para buscar o protocolo, consulte:\n  folio nfe consultar --pfx " + pfx + " --xml " + signed; !strings.Contains(out.String(), want) {
		t.Errorf("out = %q", out.String())
	}
}

func TestNfeEmitirResendRefusesBuildOptions(t *testing.T) {
	pfx, signed := signedFile(t)
	requests := 0
	sf := fakeAuthorizer(t, func(string, string) []byte { requests++; return nil })

	err := nfe(context.Background(), sf, []string{"emitir", "--pfx", pfx, "--xml", signed, "--numero", "8", "--amb", "1"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--amb, --numero") {
		t.Errorf("err = %v", err)
	}
	err = nfe(context.Background(), sf, []string{"montar", "--pfx", pfx, "--xml", signed}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "-xml") {
		t.Errorf("montar --xml: err = %v", err)
	}
	if requests != 0 {
		t.Errorf("%d requests reached SEFAZ", requests)
	}
}

func TestNfeEmitirResendWrongCertificate(t *testing.T) {
	pfx, signed := signedFile(t)
	requests := 0
	sf := fakeAuthorizer(t, func(string, string) []byte { requests++; return nil })
	other, pass := dfetest.NewCert(t, "12345678000195", time.Now().AddDate(1, 0, 0))
	t.Setenv("FOLIO_PFX_PASSWORD", pass)
	if err := os.WriteFile(pfx, other, 0o600); err != nil {
		t.Fatal(err)
	}

	err := nfe(context.Background(), sf, []string{"emitir", "--pfx", pfx, "--xml", signed}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "a nota é de 11222333000181, mas o certificado é de 12345678000195") || requests != 0 {
		t.Errorf("err = %v, requests = %d", err, requests)
	}
}

// glob is filepath.Glob failing the test on a bad pattern. A missing folder
// gives no files, as an empty one.
func glob(t *testing.T, pattern string) []string {
	t.Helper()
	files, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("glob %s: %v", pattern, err)
	}
	return files
}

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestNfeProcWriteFails(t *testing.T) {
	tests := []struct {
		name, cStat, motivo, say string
	}{
		{"Authorized", "100", "Autorizado o uso da NF-e", "autorizada, protocolo 141260000000007\na nota está autorizada"},
		{"Denied", "302", "Uso Denegado", "denegada (302): Uso Denegado\no número 7 da série 1 foi gasto e não pode ser usado de novo\na nota está denegada"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pfx, signed := signedFile(t)
			sf := fakeAuthorizer(t, func(action, key string) []byte {
				return dfetest.ConsultaResponse(tt.cStat, tt.motivo, key, dfetest.ProtNFe(key, tt.cStat, tt.motivo, "141260000000007"), "")
			})
			// A folder in the way of the -proc.xml makes the write fail.
			proc := strings.TrimSuffix(signed, "-assinada.xml") + "-proc.xml"
			if err := os.Mkdir(proc, 0o700); err != nil {
				t.Fatal(err)
			}

			var out bytes.Buffer
			err := nfe(context.Background(), sf, []string{"consultar", "--pfx", pfx, "--xml", signed}, &out)
			if err == nil || !strings.Contains(err.Error(), proc) {
				t.Errorf("err = %v, want the failed write of %s", err, proc)
			}
			want := tt.say + ", mas o -proc.xml não foi gravado; para recuperá-lo, consulte:\n  folio nfe consultar --pfx " + pfx + " --xml " + signed + "\n"
			if !strings.Contains(out.String(), want) {
				t.Errorf("out = %q, want %q", out.String(), want)
			}
		})
	}
}

func TestNfeConsultarLookupFailure(t *testing.T) {
	pfx, signed := signedFile(t)
	sf := fakeAuthorizer(t, func(action, key string) []byte {
		return dfetest.ConsultaResponse("226", "Rejeicao: Codigo da UF do Emitente diverge da UF autorizadora", key, "", "")
	})

	var out bytes.Buffer
	err := nfe(context.Background(), sf, []string{"consultar", "--pfx", pfx, "--xml", signed}, &out)
	if !errors.Is(err, dfe.ErrConsulta) || !strings.Contains(err.Error(), "226") {
		t.Errorf("err = %v, want ErrConsulta with 226", err)
	}
	if strings.Contains(out.String(), "rejeitada") || (err != nil && strings.Contains(err.Error(), "rejeitada")) {
		t.Errorf("a failed lookup called the note rejected: out = %q, err = %v", out.String(), err)
	}
}

// procFixture is the proc the danfe tests keep: a note of homologação with
// a protocol SEFAZ never gave.
const procFixture = "../../internal/danfe/testdata/proc-homolog.xml"

func TestNfePDFWrites(t *testing.T) {
	name := filepath.Join(t.TempDir(), "out", "danfe.pdf")

	var out bytes.Buffer
	if err := nfe(context.Background(), liveSefaz(), []string{"pdf", "--proc", procFixture, "--out", name}, &out); err != nil {
		t.Fatalf("nfe pdf: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), name) {
		t.Errorf("output lacks the path %s: %q", name, out.String())
	}
	if data := mustRead(t, name); !bytes.HasPrefix(data, []byte("%PDF-1.4")) {
		t.Errorf("file starts with %.20q", data)
	}
}

// TestNfePDFDefaultOut checks that, without --out, the PDF goes beside the
// proc, named after it.
func TestNfePDFDefaultOut(t *testing.T) {
	dir := t.TempDir()
	proc := filepath.Join(dir, "4126-proc.xml")
	if err := os.WriteFile(proc, mustRead(t, procFixture), 0o600); err != nil {
		t.Fatalf("writing proc: %v", err)
	}

	if err := nfe(context.Background(), liveSefaz(), []string{"pdf", "--proc", proc}, &bytes.Buffer{}); err != nil {
		t.Fatalf("nfe pdf: %v", err)
	}
	if data := mustRead(t, filepath.Join(dir, "4126.pdf")); !bytes.HasPrefix(data, []byte("%PDF-1.4")) {
		t.Errorf("file starts with %.20q", data)
	}
}

// TestNfePDFCancelled checks that --cancelada stamps the DANFE: the mark is
// the only difference from the PDF drawn without the flag.
func TestNfePDFCancelled(t *testing.T) {
	dir := t.TempDir()
	plain, stamped := filepath.Join(dir, "plain.pdf"), filepath.Join(dir, "stamped.pdf")

	if err := nfe(context.Background(), liveSefaz(), []string{"pdf", "--proc", procFixture, "--out", plain}, &bytes.Buffer{}); err != nil {
		t.Fatalf("nfe pdf: %v", err)
	}
	var out bytes.Buffer
	if err := nfe(context.Background(), liveSefaz(), []string{"pdf", "--proc", procFixture, "--out", stamped, "--cancelada"}, &out); err != nil {
		t.Fatalf("nfe pdf --cancelada: %v\n%s", err, out.String())
	}

	want, err := danfe.Render(mustRead(t, procFixture), danfe.Cancelled)
	if err != nil {
		t.Fatalf("rendering: %v", err)
	}
	if !bytes.Equal(mustRead(t, stamped), want) {
		t.Error("--cancelada: the PDF is not the DANFE with the mark CANCELADA")
	}
	if bytes.Equal(mustRead(t, stamped), mustRead(t, plain)) {
		t.Error("--cancelada: the PDF is the same as without the flag")
	}
}

func TestNfePDFRefuses(t *testing.T) {
	dir := t.TempDir()
	signed := filepath.Join(dir, "assinada.xml")
	if err := os.WriteFile(signed, []byte(`<NFe xmlns="http://www.portalfiscal.inf.br/nfe"/>`), 0o600); err != nil {
		t.Fatalf("writing: %v", err)
	}
	out := filepath.Join(dir, "danfe.pdf")

	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"NoProc", []string{"pdf"}, "--proc é obrigatório"},
		{"MissingFile", []string{"pdf", "--proc", filepath.Join(dir, "nada-proc.xml"), "--out", out}, "lendo nada-proc.xml"},
		{"NotAProc", []string{"pdf", "--proc", signed, "--out", out}, "assinada.xml não é o -proc.xml de uma nota autorizada"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := nfe(context.Background(), liveSefaz(), tt.args, &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
			if _, statErr := os.Stat(out); !errors.Is(statErr, fs.ErrNotExist) {
				t.Errorf("a PDF was written: %v", statErr)
			}
		})
	}
}
