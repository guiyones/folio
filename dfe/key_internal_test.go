package dfe

import "testing"

func TestValidCNF(t *testing.T) {
	tests := []struct {
		cnf, numero int
		want        bool
	}{
		{48213907, 123, true},
		{123, 123, false},
		{0, 1, false},
		{11111111, 1, false},
		{55555555, 1, false},
		{99999999, 1, false},
		{12345678, 1, false},
		{87654321, 1, false},
		{1111111, 1, true}, // 01111111
	}
	for _, tt := range tests {
		if got := validCNF(tt.cnf, tt.numero); got != tt.want {
			t.Errorf("validCNF(%08d, %d) = %v, want %v", tt.cnf, tt.numero, got, tt.want)
		}
	}
}
