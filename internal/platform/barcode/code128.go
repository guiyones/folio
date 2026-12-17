// Package barcode encodes barcodes as modules, the bars and spaces a
// drawing turns into rectangles.
package barcode

import (
	"errors"
	"fmt"
)

// Symbol values of Code 128 that are not data.
const (
	startC  = 105
	modulus = 103
)

// stop is the Stop pattern, the only one with 7 widths (13 modules).
const stop = "2331112"

// patterns are the Code 128 symbols by value, 0 to 105. Each is the width,
// in modules, of bar, space, bar, space, bar, space, and adds up to 11
// modules. In set C the value of a symbol is the pair of digits it stands
// for.
var patterns = [106]string{
	"212222", "222122", "222221", "121223", "121322", "131222", "122213", "122312", "132212", "221213",
	"221312", "231212", "112232", "122132", "122231", "113222", "123122", "123221", "223211", "221132",
	"221231", "213212", "223112", "312131", "311222", "321122", "321221", "312212", "322112", "322211",
	"212123", "212321", "232121", "111323", "131123", "131321", "112313", "132113", "132311", "211313",
	"231113", "231311", "112133", "112331", "132131", "113123", "113321", "133121", "313121", "211331",
	"231131", "213113", "213311", "213131", "311123", "311321", "331121", "312113", "312311", "332111",
	"314111", "221411", "431111", "111224", "111422", "121124", "121421", "141122", "141221", "112214",
	"112412", "122114", "122411", "142112", "142211", "241211", "221114", "413111", "241112", "134111",
	"111242", "121142", "121241", "114212", "124112", "124211", "411212", "421112", "421211", "212141",
	"214121", "412121", "111143", "111341", "131141", "114113", "114311", "411113", "411311", "113141",
	"114131", "311141", "411131", "211412", "211214", "211232",
}

// Code128C encodes digits in Code 128 set C, which packs two digits in each
// symbol: Start C, the pairs, the checksum and Stop. It returns the modules
// from left to right, true for a bar, without the quiet zones. The number of
// digits must be even, as the 44 of an access key are.
func Code128C(digits string) ([]bool, error) {
	if digits == "" {
		return nil, errors.New("code128: no digits")
	}
	if len(digits)%2 != 0 {
		return nil, fmt.Errorf("code128: %d digits, set C needs an even number", len(digits))
	}
	for i := range len(digits) {
		if digits[i] < '0' || digits[i] > '9' {
			return nil, fmt.Errorf("code128: %q is not a digit", digits[i])
		}
	}

	// The checksum is the start value plus each symbol value times its
	// position, starting at 1, modulo 103.
	symbols := []int{startC}
	sum := startC
	for i := 0; i < len(digits); i += 2 {
		value := int(digits[i]-'0')*10 + int(digits[i+1]-'0')
		symbols = append(symbols, value)
		sum += value * (i/2 + 1)
	}
	symbols = append(symbols, sum%modulus)

	bars := make([]bool, 0, len(symbols)*11+13)
	for _, s := range symbols {
		bars = appendPattern(bars, patterns[s])
	}
	return appendPattern(bars, stop), nil
}

// appendPattern adds the modules of one pattern: its widths alternate bar
// and space, starting with a bar.
func appendPattern(bars []bool, pattern string) []bool {
	for i, c := range pattern {
		for range int(c - '0') {
			bars = append(bars, i%2 == 0)
		}
	}
	return bars
}
