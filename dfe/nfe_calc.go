package dfe

import (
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

// Compute spreads the note's discount, freight, insurance and other expenses
// over the items in proportion to their value (largest remainder, see
// spread), and sums the totals. Amounts the client already put on an item are
// added on top of its share. It fails only on arithmetic overflow; business
// problems are for Validate.
func Compute(n NoteInput) ([]ItemValues, Totals, error) {
	vals := make([]ItemValues, len(n.Items))
	var t Totals
	for i, it := range n.Items {
		p, err := MulCents(it.Qty, it.UnitPrice)
		if err != nil {
			return nil, Totals{}, fmt.Errorf("item %d: %w", i+1, err)
		}
		vals[i].ProdCents = p
		vals[i].DiscountCents = it.DiscountCents
		vals[i].FreightCents = it.FreightCents
		vals[i].InsuranceCents = it.InsuranceCents
		vals[i].OtherCents = it.OtherCents
		t.ProdCents += p
	}

	spread(vals, t.ProdCents, n.DiscountCents, func(v *ItemValues) *int64 { return &v.DiscountCents })
	spread(vals, t.ProdCents, n.FreightCents, func(v *ItemValues) *int64 { return &v.FreightCents })
	spread(vals, t.ProdCents, n.InsuranceCents, func(v *ItemValues) *int64 { return &v.InsuranceCents })
	spread(vals, t.ProdCents, n.OtherCents, func(v *ItemValues) *int64 { return &v.OtherCents })

	for _, v := range vals {
		t.DiscountCents += v.DiscountCents
		t.FreightCents += v.FreightCents
		t.InsuranceCents += v.InsuranceCents
		t.OtherCents += v.OtherCents
	}
	t.NFCents = t.ProdCents - t.DiscountCents + t.FreightCents + t.InsuranceCents + t.OtherCents

	for _, py := range n.Payments {
		t.PaidCents += py.AmountCents
	}
	if t.PaidCents > t.NFCents && !noPayment(n.Payments) {
		t.ChangeCents = t.PaidCents - t.NFCents
	}
	return vals, t, nil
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
