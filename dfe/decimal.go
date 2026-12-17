package dfe

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Decimal is a non-negative fixed-point number: units / 10^scale. It is
// immutable and comparable.
type Decimal struct {
	units int64
	scale uint8
}

// ParseDecimal reads a plain decimal with a dot ("10", "10.5", "0.0050"),
// with at most maxScale fractional digits.
func ParseDecimal(s string, maxScale uint8) (Decimal, error) {
	whole, frac, hasDot := strings.Cut(s, ".")
	if !allDigits(whole) || (hasDot && !allDigits(frac)) {
		return Decimal{}, fmt.Errorf("número %q inválido: use dígitos e ponto decimal", s)
	}
	if len(frac) > int(maxScale) {
		return Decimal{}, fmt.Errorf("número %q tem mais de %d casas", s, maxScale)
	}
	units, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return Decimal{}, fmt.Errorf("número %q fora do limite: %w", s, err)
	}
	return Decimal{units: units, scale: uint8(len(frac))}, nil
}

// isZero reports whether d is zero, whatever its scale.
func (d Decimal) isZero() bool {
	return d.units == 0
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

var bigTen = big.NewInt(10)

func pow10(n int) *big.Int {
	return new(big.Int).Exp(bigTen, big.NewInt(int64(n)), nil)
}

// rescale returns d scaled to the given number of digits, rounding half up
// when digits are dropped.
func (d Decimal) rescale(scale uint8) *big.Int {
	u := big.NewInt(d.units)
	if scale >= d.scale {
		return u.Mul(u, pow10(int(scale-d.scale)))
	}
	return divRoundHalfUp(u, pow10(int(d.scale-scale)))
}

func divRoundHalfUp(n, div *big.Int) *big.Int {
	q, r := new(big.Int).QuoRem(n, div, new(big.Int))
	if r.Lsh(r, 1).Cmp(div) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

// String formats d with exactly scale fractional digits ("2.5000").
func (d Decimal) String(scale uint8) string {
	s := d.rescale(scale).String()
	if scale == 0 {
		return s
	}
	if len(s) <= int(scale) {
		s = strings.Repeat("0", int(scale)-len(s)+1) + s
	}
	return s[:len(s)-int(scale)] + "." + s[len(s)-int(scale):]
}

// MulCents returns q x unit in cents, rounded half up.
func MulCents(q, unit Decimal) (int64, error) {
	p := new(big.Int).Mul(big.NewInt(q.units), big.NewInt(unit.units))
	scale := int(q.scale) + int(unit.scale)
	if scale < 2 {
		p.Mul(p, pow10(2-scale))
	} else {
		p = divRoundHalfUp(p, pow10(scale-2))
	}
	if !p.IsInt64() {
		return 0, errors.New("valor total excede o limite")
	}
	return p.Int64(), nil
}

// FormatCents formats cents as "12.34", or "-12.34" for a negative amount.
func FormatCents(c int64) string {
	sign, u := "", uint64(c)
	if c < 0 {
		sign, u = "-", -u // two's complement: right even for math.MinInt64
	}
	return fmt.Sprintf("%s%d.%02d", sign, u/100, u%100)
}
