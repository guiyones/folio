package danfe_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/guiyones/folio/internal/danfe"
	"github.com/guiyones/folio/internal/platform/pdf"
)

func TestFlexWidths(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		total  float64
		widths []float64
		want   []float64
	}{
		"OneFlex":  {100, []float64{20, 0, 30}, []float64{20, 50, 30}},
		"NoFlex":   {100, []float64{20, 30}, []float64{20, 30}},
		"OnlyFlex": {100, []float64{0}, []float64{100}},
		"TwoFlex":  {100, []float64{0, 40, 0}, []float64{30, 40, 30}},
		"Empty":    {100, nil, nil},
	} {
		if got := danfe.FlexWidths(tt.total, tt.widths...); !slices.Equal(got, tt.want) {
			t.Errorf("%s: flexWidths(%v, %v) = %v, want %v", name, tt.total, tt.widths, got, tt.want)
		}
	}
}

// TestFitValue checks the order a value that does not fit gives in: it
// shrinks, then breaks, and never loses a character.
func TestFitValue(t *testing.T) {
	t.Parallel()

	address := strings.Repeat("Rua Abc ", 22) + "Fim" // 179 characters

	for name, tt := range map[string]struct {
		size      float64
		s         string
		w         float64
		lines     int
		linesSize float64
		wantSize  float64
		wantLines int
	}{
		"Empty":             {8, "", 100, 1, 5, 8, 0},
		"Fits":              {8, "Curitiba", 100, 1, 5, 8, 1},
		"Shrinks":           {6, "999.999,9999", 32, 1, 6, 5, 1},
		"ShrinksPastMin":    {6, "9.999.999,9999", 32, 1, 6, 4.5, 1},
		"NumberBreaks":      {6, "1.234.567,1234567890", 36, 1, 6, 4, 2},
		"AddressTwoLines":   {8, address, 277, 2, 5, 5, 2},
		"TwoLinesBeatsTiny": {8, "Rua das Acacias Floridas do Norte, 1000", 80, 2, 5, 5, 2},
		"NeverCut":          {8, address, 100, 2, 5, 4, 4},
	} {
		size, lines := danfe.FitValue(tt.size, tt.s, tt.w, tt.lines, tt.linesSize)
		if size != tt.wantSize || len(lines) != tt.wantLines {
			t.Errorf("%s: size %v in %d lines, want %v in %d: %q", name, size, len(lines), tt.wantSize, tt.wantLines, lines)
		}
		if got, want := strings.Join(lines, ""), strings.Join(strings.Fields(tt.s), ""); strings.ReplaceAll(got, " ", "") != want {
			t.Errorf("%s: lines have %q, want all of %q", name, got, want)
		}
		for _, line := range lines {
			if pdf.TextWidth(pdf.Helvetica, size, line) > tt.w {
				t.Errorf("%s: line %q is wider than %v", name, line, tt.w)
			}
		}
	}
}
