package dfe_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/guiyones/folio/dfe"
)

// mustDec parses s as a decimal with up to 4 places or fails the test.
func mustDec(t *testing.T, s string) dfe.Decimal {
	t.Helper()
	d, err := dfe.ParseDecimal(s, 4)
	if err != nil {
		t.Fatalf("ParseDecimal(%q): %v", s, err)
	}
	return d
}

// loadExample reads docs/exemplos/nota.json and emitente.json.
func loadExample(t *testing.T) (dfe.NoteInput, dfe.Emitter) {
	t.Helper()
	var n dfe.NoteInput
	var e dfe.Emitter
	for path, v := range map[string]any{"../docs/exemplos/nota.json": &n, "../docs/exemplos/emitente.json": &e} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, v); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	return n, e
}

// wantProblem fails the test when no problem in p contains sub.
func wantProblem(t *testing.T, p dfe.Problems, sub string) {
	t.Helper()
	for _, m := range p {
		if strings.Contains(m, sub) {
			return
		}
	}
	t.Errorf("faltou %q em %q", sub, p)
}

// exampleIssue is docs/exemplos/nota.json issued by docs/exemplos/emitente.json.
func exampleIssue(t *testing.T, env dfe.Env) dfe.Issue {
	t.Helper()
	n, e := loadExample(t)
	return dfe.Issue{
		Env:     env,
		Emitter: e,
		Serie:   1,
		Numero:  123,
		CNF:     12345678,
		At:      time.Date(2026, 12, 3, 13, 30, 0, 0, time.UTC),
		Note:    n,
		RespTec: dfe.RespTec{CNPJ: "11222333000181", Contact: "Fulano de Tal", Email: "suporte@example.com", Phone: "41999990000"},
	}
}
