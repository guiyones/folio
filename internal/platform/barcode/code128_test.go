package barcode_test

import (
	"strings"
	"testing"

	"github.com/guiyones/folio/internal/platform/barcode"
)

// modules writes the bars as text: "1" is a bar module and "0" a space.
func modules(bars []bool) string {
	var sb strings.Builder
	for _, b := range bars {
		if b {
			sb.WriteByte('1')
		} else {
			sb.WriteByte('0')
		}
	}
	return sb.String()
}

func TestCode128CKnown(t *testing.T) {
	t.Parallel()

	bars, err := barcode.Code128C("12")
	if err != nil {
		t.Fatalf("Code128C: %v", err)
	}

	// Start C (105), the pair 12, the checksum (105 + 1×12) mod 103 = 14 and
	// Stop, as the pattern table of the standard prints them.
	want := "11010011100" + "10110011100" + "10011001110" + "1100011101011"
	if got := modules(bars); got != want {
		t.Errorf("modules\n got %s\nwant %s", got, want)
	}

	// The 44 digits of an access key are 22 data symbols: with Start C and
	// the checksum that is 24 symbols of 11 modules, plus the 13 of Stop.
	key := "41261211222333000181550010000001231123456780"
	bars, err = barcode.Code128C(key)
	if err != nil {
		t.Fatalf("Code128C(key): %v", err)
	}
	if want := (1+22+1)*11 + 13; len(bars) != want {
		t.Errorf("key: %d modules, want %d", len(bars), want)
	}
}

func TestCode128COdd(t *testing.T) {
	t.Parallel()

	for _, digits := range []string{"", "1", "123", "1a", "12 4"} {
		if _, err := barcode.Code128C(digits); err == nil {
			t.Errorf("Code128C(%q): expected an error", digits)
		}
	}
}

// TestCode128Patterns checks what every Code 128 pattern has in common, so a
// typo in the table shows up: 11 modules, an even number of them in bars,
// no two patterns alike.
func TestCode128Patterns(t *testing.T) {
	t.Parallel()

	seen := make(map[string]int)
	for value, p := range barcode.Patterns {
		if len(p) != 6 {
			t.Errorf("pattern %d: %q has %d widths, want 6", value, p, len(p))
			continue
		}
		var total, inBars int
		for i, c := range p {
			w := int(c - '0')
			if w < 1 || w > 4 {
				t.Errorf("pattern %d: width %d out of 1..4", value, w)
			}
			total += w
			if i%2 == 0 {
				inBars += w
			}
		}
		if total != 11 || inBars%2 != 0 {
			t.Errorf("pattern %d: %q has %d modules, %d in bars", value, p, total, inBars)
		}
		if other, dup := seen[p]; dup {
			t.Errorf("patterns %d and %d are the same: %q", other, value, p)
		}
		seen[p] = value
	}
}
