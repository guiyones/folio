package dfe_test

import (
	"encoding/xml"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/guiyones/folio/dfe"
)

func TestAccessKeyKnown(t *testing.T) {
	raw, err := os.ReadFile("testdata/procNFe.xml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Inf struct {
			ID    string `xml:"Id,attr"`
			CUF   int    `xml:"ide>cUF"`
			Serie int    `xml:"ide>serie"`
			NNF   int    `xml:"ide>nNF"`
			DhEmi string `xml:"ide>dhEmi"`
		} `xml:"NFe>infNFe"`
	}
	if err := xml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	id := strings.TrimPrefix(doc.Inf.ID, "NFe")
	at, err := time.Parse(time.RFC3339, doc.Inf.DhEmi)
	if err != nil {
		t.Fatal(err)
	}
	// The synthetic fixture carries a check digit that is not valid mod 11
	// (it ends in 4, the real one is 8), and its CNPJ and cNF are not in
	// the XML fields we read. So the CNPJ and cNF come from the Id itself
	// and only the first 43 digits are compared with the Id.
	cnf, err := strconv.Atoi(id[35:43])
	if err != nil {
		t.Fatal(err)
	}
	got, err := dfe.AccessKey(dfe.KeyParts{
		UF: doc.Inf.CUF, At: at, CNPJ: id[6:20],
		Serie: doc.Inf.Serie, Numero: doc.Inf.NNF, CNF: cnf,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got[:43] != id[:43] {
		t.Fatalf("key = %s, fixture Id = %s", got, id)
	}
	if got[43] != '8' {
		t.Fatalf("check digit = %c, want 8", got[43])
	}
}

func TestAccessKeyDV(t *testing.T) {
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		parts dfe.KeyParts
		want  string
	}{
		{"resto 3", dfe.KeyParts{UF: 41, At: time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC), CNPJ: "11222333000181", Serie: 1, Numero: 123, CNF: 123}, "41261011222333000181550010000001231000001238"},
		{"resto 3 b", dfe.KeyParts{UF: 35, At: at, CNPJ: "12345678000195", Serie: 1, Numero: 1, CNF: 7}, "35261212345678000195550010000000011000000078"},
		{"resto 0", dfe.KeyParts{UF: 11, At: at, CNPJ: "00000000000001", Serie: 1, Numero: 2, CNF: 2}, "11261200000000000001550010000000021000000020"},
		{"resto 1", dfe.KeyParts{UF: 11, At: at, CNPJ: "00000000000001", Serie: 1, Numero: 2, CNF: 8}, "11261200000000000001550010000000021000000080"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := dfe.AccessKey(tt.parts)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("key = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestAccessKeyRejects(t *testing.T) {
	ok := dfe.KeyParts{UF: 41, At: time.Now(), CNPJ: "11222333000181", Serie: 1, Numero: 1, CNF: 1}
	tests := map[string]func(p *dfe.KeyParts){
		"cnpj 13 digitos": func(p *dfe.KeyParts) { p.CNPJ = "1122233300018" },
		"serie 1000":      func(p *dfe.KeyParts) { p.Serie = 1000 },
		"numero 1e9":      func(p *dfe.KeyParts) { p.Numero = 1000000000 },
		"numero zero":     func(p *dfe.KeyParts) { p.Numero = 0 },
		"cnf 9 digitos":   func(p *dfe.KeyParts) { p.CNF = 100000000 },
	}
	for name, mut := range tests {
		t.Run(name, func(t *testing.T) {
			p := ok
			mut(&p)
			if _, err := dfe.AccessKey(p); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestRandomCNF(t *testing.T) {
	for i := 0; i < 1000; i++ {
		n := 1 + i%50
		c, err := dfe.RandomCNF(n)
		if err != nil {
			t.Fatal(err)
		}
		if c < 0 || c > 99999999 {
			t.Fatalf("cNF %d out of 8 digits", c)
		}
		if c == n {
			t.Fatalf("cNF %d equals numero", c)
		}
	}
}

func TestKeyUF(t *testing.T) {
	uf, err := dfe.KeyUF("41261211222333000181550010000000071123456780")
	if err != nil || uf != 41 {
		t.Errorf("KeyUF = %d, %v, want 41", uf, err)
	}
	for _, bad := range []string{"", "41", "4126121122233300018155001000000007112345678x"} {
		if _, err := dfe.KeyUF(bad); err == nil {
			t.Errorf("KeyUF(%q): no error", bad)
		}
	}
}

// TestAccessKeyMonthInBrazil: the AAMM of the key is the month of dhEmi,
// which is written in Brasília time, so 01:00 UTC of December 1st is still
// November.
func TestAccessKeyMonthInBrazil(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	key, err := dfe.AccessKey(dfe.KeyParts{UF: 41, At: at, CNPJ: "11222333000181", Serie: 1, Numero: 7, CNF: 123})
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	if got := key[2:6]; got != "2611" {
		t.Errorf("AAMM = %s, want 2611", got)
	}
}

func TestKeyParts(t *testing.T) {
	key, err := dfe.AccessKey(dfe.KeyParts{UF: 41, At: time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC),
		CNPJ: "11222333000181", Serie: 7, Numero: 123456789, CNF: 12345670})
	if err != nil {
		t.Fatal(err)
	}
	if !dfe.ValidKey(key) {
		t.Errorf("ValidKey(%s) = false", key)
	}
	if got := dfe.KeyCNPJ(key); got != "11222333000181" {
		t.Errorf("KeyCNPJ = %q, want 11222333000181", got)
	}
	if serie, numero := dfe.KeySerieNumero(key); serie != 7 || numero != 123456789 {
		t.Errorf("KeySerieNumero = %d, %d; want 7, 123456789", serie, numero)
	}

	for _, bad := range []string{"", key[:43], key + "1", "A" + key[1:]} {
		if dfe.ValidKey(bad) {
			t.Errorf("ValidKey(%q) = true", bad)
		}
	}
	if got := dfe.KeyCNPJ(key[:43]); got != "" {
		t.Errorf("KeyCNPJ of a short key = %q, want empty", got)
	}
	if serie, numero := dfe.KeySerieNumero(key[:43]); serie != 0 || numero != 0 {
		t.Errorf("KeySerieNumero of a short key = %d, %d; want 0, 0", serie, numero)
	}
}
