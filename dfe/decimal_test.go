package dfe_test

import (
	"math"
	"strings"
	"testing"

	"github.com/guiyones/folio/dfe"
)

func mustDec(t *testing.T, s string) dfe.Decimal {
	t.Helper()
	d, err := dfe.ParseDecimal(s, 4)
	if err != nil {
		t.Fatalf("ParseDecimal(%q): %v", s, err)
	}
	return d
}

func TestParseDecimal(t *testing.T) {
	for in, want := range map[string]string{"10": "10.0000", "10.5": "10.5000", "0.0050": "0.0050"} {
		if got := mustDec(t, in).String(4); got != want {
			t.Errorf("%q -> %s, want %s", in, got, want)
		}
	}
	bad := map[string]string{
		"1.23456": "mais de 4 casas",
		"":        "",
		"-1":      "",
		"1,5":     "",
		"1e3":     "",
		"+1":      "",
		".5":      "",
		"1.":      "",
	}
	for in, msg := range bad {
		_, err := dfe.ParseDecimal(in, 4)
		if err == nil {
			t.Errorf("%q: expected error", in)
			continue
		}
		if !strings.Contains(err.Error(), msg) {
			t.Errorf("%q: error %q lacks %q", in, err, msg)
		}
	}
}

func TestMulCents(t *testing.T) {
	tests := []struct {
		q, unit string
		want    int64
	}{
		{"2.5000", "10.0000", 2500},
		{"3", "0.3333", 100},
		{"0.0050", "1", 1},
		{"999999.9999", "999999.9999", 99999999980000},
	}
	for _, tt := range tests {
		got, err := dfe.MulCents(mustDec(t, tt.q), mustDec(t, tt.unit))
		if err != nil {
			t.Errorf("%s x %s: %v", tt.q, tt.unit, err)
			continue
		}
		if got != tt.want {
			t.Errorf("%s x %s = %d, want %d", tt.q, tt.unit, got, tt.want)
		}
	}
}

func TestFormatCents(t *testing.T) {
	for in, want := range map[int64]string{
		0: "0.00", 5: "0.05", 1234: "12.34", 100: "1.00",
		-5: "-0.05", -1234: "-12.34", math.MinInt64: "-92233720368547758.08",
	} {
		if got := dfe.FormatCents(in); got != want {
			t.Errorf("FormatCents(%d) = %s, want %s", in, got, want)
		}
	}
}
