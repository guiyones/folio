package dfe

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
)

// ItemValues is the money of one item, in cents, after the totals-level
// amounts were spread over the items.
type ItemValues struct {
	ProdCents, DiscountCents, FreightCents, InsuranceCents, OtherCents int64
}

// Totals is the sum of the items plus the total of the note (vNF), the sum
// of the payments and the change owed to the buyer.
type Totals struct {
	ProdCents, DiscountCents, FreightCents, InsuranceCents, OtherCents, NFCents int64
	PaidCents, ChangeCents                                                      int64
}

// maxCents is the largest amount the layout takes (TDec_1302: 13 integer
// digits and 2 decimals).
const maxCents = 999999999999999

// errTooLarge is returned when an amount or a total does not fit maxCents.
var errTooLarge = errors.New("total da nota acima do limite")

// Compute spreads the note's discount, freight, insurance and other expenses
// over the items in proportion to their value (largest remainder, see
// spread), and sums the totals. Amounts the client already put on an item are
// added on top of its share. It fails only when an amount or a total goes
// past maxCents (errTooLarge) or the arithmetic overflows; business problems
// are for Validate.
func Compute(n NoteInput) ([]ItemValues, Totals, error) {
	if err := withinLimit(n.DiscountCents, n.FreightCents, n.InsuranceCents, n.OtherCents); err != nil {
		return nil, Totals{}, fmt.Errorf("totais da nota: %w", err)
	}

	vals := make([]ItemValues, len(n.Items))
	var t Totals
	for i, it := range n.Items {
		p, err := MulCents(it.Qty, it.UnitPrice)
		if err != nil {
			return nil, Totals{}, fmt.Errorf("item %d: %w", i+1, err)
		}
		if err := withinLimit(p, it.DiscountCents, it.FreightCents, it.InsuranceCents, it.OtherCents); err != nil {
			return nil, Totals{}, fmt.Errorf("item %d: %w", i+1, err)
		}
		vals[i] = ItemValues{
			ProdCents: p, DiscountCents: it.DiscountCents, FreightCents: it.FreightCents,
			InsuranceCents: it.InsuranceCents, OtherCents: it.OtherCents,
		}
		if t.ProdCents, err = addCents(t.ProdCents, p); err != nil {
			return nil, Totals{}, fmt.Errorf("somando os produtos: %w", err)
		}
	}

	// Every input is within maxCents, so an item plus its share still fits.
	spread(vals, t.ProdCents, n.DiscountCents, func(v *ItemValues) *int64 { return &v.DiscountCents })
	spread(vals, t.ProdCents, n.FreightCents, func(v *ItemValues) *int64 { return &v.FreightCents })
	spread(vals, t.ProdCents, n.InsuranceCents, func(v *ItemValues) *int64 { return &v.InsuranceCents })
	spread(vals, t.ProdCents, n.OtherCents, func(v *ItemValues) *int64 { return &v.OtherCents })

	var err error
	for _, v := range vals {
		for _, f := range []struct {
			sum *int64
			add int64
		}{
			{&t.DiscountCents, v.DiscountCents}, {&t.FreightCents, v.FreightCents},
			{&t.InsuranceCents, v.InsuranceCents}, {&t.OtherCents, v.OtherCents},
		} {
			if *f.sum, err = addCents(*f.sum, f.add); err != nil {
				return nil, Totals{}, fmt.Errorf("somando os itens: %w", err)
			}
		}
	}
	nf := []int64{t.ProdCents, -t.DiscountCents, t.FreightCents, t.InsuranceCents, t.OtherCents}
	for _, c := range nf {
		if t.NFCents, err = addCents(t.NFCents, c); err != nil {
			return nil, Totals{}, fmt.Errorf("somando o total da nota: %w", err)
		}
	}

	for i, py := range n.Payments {
		if err := withinLimit(py.AmountCents); err != nil {
			return nil, Totals{}, fmt.Errorf("pagamento %d: %w", i+1, err)
		}
		if t.PaidCents, err = addCents(t.PaidCents, py.AmountCents); err != nil {
			return nil, Totals{}, fmt.Errorf("somando os pagamentos: %w", err)
		}
	}
	if t.PaidCents > t.NFCents && !noPayment(n.Payments) {
		t.ChangeCents = t.PaidCents - t.NFCents
	}
	return vals, t, nil
}

// withinLimit returns errTooLarge when an amount goes past maxCents either
// way. Negative amounts are for Validate to refuse; here they only must not
// overflow.
func withinLimit(amounts ...int64) error {
	for _, c := range amounts {
		if c > maxCents || c < -maxCents {
			return errTooLarge
		}
	}
	return nil
}

// addCents returns a+b, or errTooLarge when the sum overflows int64.
func addCents(a, b int64) (int64, error) {
	s := a + b
	if (b > 0 && s < a) || (b < 0 && s > a) {
		return 0, errTooLarge
	}
	return s, nil
}

// noPayment reports whether the note is marked "sem pagamento" (tPag 90).
func noPayment(pays []Payment) bool {
	return slices.ContainsFunc(pays, func(py Payment) bool { return py.Kind == "90" })
}

// spread adds total to the items in proportion to their ProdCents. Each item
// gets its share rounded down; the cents left over go one per item to the
// items with the largest remainder, ties in item order. So the parts add up
// to total and no item gets more than its exact share rounded up.
func spread(vals []ItemValues, sumProd, total int64, field func(*ItemValues) *int64) {
	if total == 0 || len(vals) == 0 {
		return
	}
	if sumProd <= 0 {
		*field(&vals[len(vals)-1]) += total // nothing to weigh by
		return
	}

	type part struct {
		idx int
		rem *big.Int
	}
	parts := make([]part, len(vals))
	bigTotal, bigSum := big.NewInt(total), big.NewInt(sumProd)
	left := total
	for i := range vals {
		share, rem := new(big.Int).DivMod(new(big.Int).Mul(bigTotal, big.NewInt(vals[i].ProdCents)), bigSum, new(big.Int))
		s := share.Int64() // |share| <= |total|, so it fits
		*field(&vals[i]) += s
		left -= s
		parts[i] = part{idx: i, rem: rem}
	}

	// DivMod is Euclidean: remainders are in [0, sumProd), so 0 <= left < len(vals).
	slices.SortStableFunc(parts, func(a, b part) int { return b.rem.Cmp(a.rem) })
	for _, p := range parts[:left] {
		*field(&vals[p.idx])++
	}
}
