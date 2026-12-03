package dfe

import "testing"

func TestValidCNPJ(t *testing.T) {
	tests := []struct {
		cnpj string
		want bool
	}{
		{"11222333000181", true},
		{"12345678000195", true},
		{"00001000000106", true}, // second check digit 0
		{"00001001000150", true}, // remainder below 2
		{"11222333000182", false},
		{"11222333000191", false},
		{"1122233300018", false},
		{"112223330001810", false},
		{"11.222.333/0001-81", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := validCNPJ(tt.cnpj); got != tt.want {
			t.Errorf("validCNPJ(%q) = %v, want %v", tt.cnpj, got, tt.want)
		}
	}
}
