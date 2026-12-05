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

// TestPaginateMore checks where the lines of the dados adicionais that did
// not fit the first sheet go.
func TestPaginateMore(t *testing.T) {
	t.Parallel()

	// A sheet after the first has 100 of height for items. The lines that
	// fit beside items and on a sheet of their own follow from it.
	const first, next = 50.0, 100.0
	lines := func(h float64) int { return int((h - danfe.MorePad) / danfe.ExtraLine) }
	shared := lines(next - danfe.MinItemsH - danfe.TitleH) // the items take less than the table keeps
	alone := lines(next + danfe.TableHead)
	if shared < 2 || alone <= shared {
		t.Fatalf("the heights of the test give %d lines beside the items and %d alone", shared, alone)
	}

	for name, tt := range map[string]struct {
		heights []float64
		more    int
		want    []danfe.Sheet
	}{
		"NoMore": {[]float64{10, 10}, 0, []danfe.Sheet{{2, true, 0}}},
		"OneSheetOfItems": {[]float64{10, 10}, 3, []danfe.Sheet{
			{2, true, 0}, {0, false, 3},
		}},
		"NoItems": {nil, alone + 1, []danfe.Sheet{
			{0, true, 0}, {0, false, alone}, {0, false, 1},
		}},
		"UnderTheLastItems": {[]float64{30, 30, 10}, shared, []danfe.Sheet{
			{1, true, 0}, {2, true, shared},
		}},
		"UnderTheLastItemsAndOn": {[]float64{30, 30, 10}, shared + alone + 2, []danfe.Sheet{
			{1, true, 0}, {2, true, shared}, {0, false, alone}, {0, false, 2},
		}},
		"LastSheetFull": {[]float64{30, 95}, 2, []danfe.Sheet{
			{1, true, 0}, {1, true, 0}, {0, false, 2},
		}},
		"ItemTallerThanSheet": {[]float64{30, 500}, 2, []danfe.Sheet{
			{1, true, 0}, {1, true, 0}, {0, false, 2},
		}},
	} {
		if got := danfe.Paginate(tt.heights, first, next, tt.more); !slices.Equal(got, tt.want) {
			t.Errorf("%s: sheets (items, table, lines) = %v, want %v", name, got, tt.want)
		}
	}
}

func TestAfter(t *testing.T) {
	t.Parallel()

	const s = "  um  dois\ntrês quatrocinco   seis "

	for name, tt := range map[string]struct {
		lines []string
		want  string
	}{
		"Nothing":       {nil, "um  dois\ntrês quatrocinco   seis"},
		"OneLine":       {[]string{"um dois"}, "três quatrocinco   seis"},
		"TwoLines":      {[]string{"um dois", "três"}, "quatrocinco   seis"},
		"InsideAWord":   {[]string{"um dois", "três quatro"}, "cinco   seis"},
		"Everything":    {[]string{"um dois", "três quatro", "cinco seis"}, ""},
		"MoreThanThere": {[]string{"um dois três quatrocinco seis sete"}, ""},
	} {
		if got := danfe.After(s, tt.lines); got != tt.want {
			t.Errorf("%s: after = %q, want %q", name, got, tt.want)
		}
	}
}
