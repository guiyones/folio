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
// over the items in proportion to their value, and sums the totals. Each
// share is rounded down and the last item takes the remainder, so the parts
// always add up to the whole. Amounts the client already put on an item are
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

// spread adds total to the items in proportion to their ProdCents: floor for
// all but the last, which takes what is left.
func spread(vals []ItemValues, sumProd, total int64, field func(*ItemValues) *int64) {
	if total == 0 || len(vals) == 0 {
		return
	}
	var given int64
	last := len(vals) - 1
	for i := range vals[:last] {
		share := new(big.Int).Mul(big.NewInt(total), big.NewInt(vals[i].ProdCents))
		if sumProd > 0 {
			share.Quo(share, big.NewInt(sumProd)) // inputs are non-negative: Quo is floor
		} else {
			share.SetInt64(0)
		}
		s := share.Int64() // share <= total, so it fits
		*field(&vals[i]) += s
		given += s
	}
	*field(&vals[last]) += total - given
}
