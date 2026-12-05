package danfe_test

import (
	"slices"
	"testing"

	"github.com/guiyones/folio/internal/danfe"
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
