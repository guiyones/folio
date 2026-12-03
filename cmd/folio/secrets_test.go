package main

import (
	"strings"
	"testing"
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
}
