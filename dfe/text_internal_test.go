package dfe

import "testing"

func TestCleanText(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Panela – 20cm — inox", "Panela - 20cm - inox"},
		{"“Top” e ‘x’", `"Top" e 'x'`},
		{"  linha 1\r\nlinha 2\tfim  ", "linha 1 linha 2 fim"},
		{"a    b", "a b"},
		{"Ação ç ÿ", "Ação ç ÿ"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := cleanText(tt.in); got != tt.want {
			t.Errorf("cleanText(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
