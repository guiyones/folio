package dfe

import "testing"

func TestSiglaOf(t *testing.T) {
	if len(ufCodes) != 27 {
		t.Errorf("ufCodes has %d states, want 27", len(ufCodes))
	}
	for s, c := range ufCodes {
		if got := siglaOf(c); got != s {
			t.Errorf("siglaOf(%d) = %q, want %q", c, got, s)
		}
	}
	if got := siglaOf(99); got != "" {
		t.Errorf("siglaOf(99) = %q, want empty", got)
	}
}
