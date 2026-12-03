package dfe_test

import (
	"testing"

	"github.com/guiyones/folio/dfe"
)

// itemOf builds an item worth cents (quantity 1).
func itemOf(t *testing.T, price string) dfe.Item {
	return dfe.Item{Qty: mustDec(t, "1"), UnitPrice: mustDec(t, price)}
}

func TestComputeSimple(t *testing.T) {
	n := dfe.NoteInput{Items: []dfe.Item{
		{Qty: mustDec(t, "2"), UnitPrice: mustDec(t, "10.00")},
		{Qty: mustDec(t, "1"), UnitPrice: mustDec(t, "5.50")},
	}}
	_, tot, err := dfe.Compute(n)
	if err != nil {
		t.Fatal(err)
	}
	if tot.ProdCents != 2550 || tot.NFCents != 2550 {
		t.Fatalf("totais: %+v", tot)
	}
}

func TestComputeRateioRemainder(t *testing.T) {
	n := dfe.NoteInput{DiscountCents: 100, Items: []dfe.Item{itemOf(t, "10"), itemOf(t, "10"), itemOf(t, "10")}}
	vals, tot, err := dfe.Compute(n)
	if err != nil {
		t.Fatal(err)
	}
	got := []int64{vals[0].DiscountCents, vals[1].DiscountCents, vals[2].DiscountCents}
	if got[0] != 34 || got[1] != 33 || got[2] != 33 || tot.DiscountCents != 100 { // tie: first item
		t.Fatalf("descontos %v, total %d", got, tot.DiscountCents)
	}
}

func TestComputeRateioProportional(t *testing.T) {
	n := dfe.NoteInput{FreightCents: 1000, Items: []dfe.Item{itemOf(t, "30"), itemOf(t, "10")}}
	vals, tot, err := dfe.Compute(n)
	if err != nil {
		t.Fatal(err)
	}
	if vals[0].FreightCents != 750 || vals[1].FreightCents != 250 {
		t.Fatalf("frete: %+v", vals)
	}
	if tot.NFCents != 4000+1000 {
		t.Fatalf("NF: %d", tot.NFCents)
	}
}

func TestComputeItemLevelAddsOnTop(t *testing.T) {
	a := itemOf(t, "10")
	a.DiscountCents = 50
	n := dfe.NoteInput{DiscountCents: 100, Items: []dfe.Item{a, itemOf(t, "10")}}
	vals, tot, err := dfe.Compute(n)
	if err != nil {
		t.Fatal(err)
	}
	if vals[0].DiscountCents != 100 || vals[1].DiscountCents != 50 || tot.DiscountCents != 150 {
		t.Fatalf("descontos: %+v %+v", vals, tot)
	}
}

func TestComputeRateioLargestRemainder(t *testing.T) {
	n, e := loadExample(t)
	for i, price := range []string{"10.00", "10.00", "0.01"} {
		n.Items[i].Qty, n.Items[i].UnitPrice = mustDec(t, "1"), mustDec(t, price)
	}
	n.DiscountCents = 2000
	n.Payments = []dfe.Payment{{Kind: "01", AmountCents: 1}}
	vals, tot, err := dfe.Compute(n)
	if err != nil {
		t.Fatal(err)
	}
	got := []int64{vals[0].DiscountCents, vals[1].DiscountCents, vals[2].DiscountCents}
	if got[0] != 1000 || got[1] != 999 || got[2] != 1 || tot.DiscountCents != 2000 {
		t.Fatalf("descontos %v, total %d; quer [1000 999 1]", got, tot.DiscountCents)
	}
	if p := dfe.Validate(n, e); p != nil {
		t.Fatalf("problemas: %v", p)
	}
}

// With the largest remainder no item gets more than its exact share rounded
// up, so a discount only exceeds an item when it exceeds the whole note.
func TestComputeDiscountOverItem(t *testing.T) {
	n, e := loadExample(t)
	n.Items = []dfe.Item{itemOf(t, "99.00"), itemOf(t, "0.50")}
	n.DiscountCents = 10000
	vals, _, err := dfe.Compute(n)
	if err != nil {
		t.Fatal(err)
	}
	if vals[0].DiscountCents <= vals[0].ProdCents {
		t.Fatalf("esperava desconto maior que o item: %+v", vals)
	}
	wantProblem(t, dfe.Validate(n, e), "desconto maior que o valor do item 1")
}

func TestComputeChange(t *testing.T) {
	n := dfe.NoteInput{
		Items:    []dfe.Item{{Qty: mustDec(t, "2"), UnitPrice: mustDec(t, "10.00")}, itemOf(t, "5.50")},
		Payments: []dfe.Payment{{Kind: "01", AmountCents: 3000}},
	}
	_, tot, err := dfe.Compute(n)
	if err != nil {
		t.Fatal(err)
	}
	if tot.ChangeCents != 450 {
		t.Fatalf("troco: %d", tot.ChangeCents)
	}
}

func TestComputeNoPaymentKind90(t *testing.T) {
	n := dfe.NoteInput{Items: []dfe.Item{itemOf(t, "10")}, Payments: []dfe.Payment{{Kind: "90"}}}
	_, tot, err := dfe.Compute(n)
	if err != nil {
		t.Fatal(err)
	}
	if tot.ChangeCents != 0 {
		t.Fatalf("troco: %d", tot.ChangeCents)
	}
}

func TestComputePaidCents(t *testing.T) {
	n := dfe.NoteInput{
		Items:    []dfe.Item{itemOf(t, "25.50")},
		Payments: []dfe.Payment{{Kind: "01", AmountCents: 2000}, {Kind: "17", AmountCents: 1000}},
	}
	_, tot, err := dfe.Compute(n)
	if err != nil {
		t.Fatal(err)
	}
	if tot.PaidCents != 3000 || tot.ChangeCents != 450 {
		t.Fatalf("pago %d, troco %d; quer 3000 e 450", tot.PaidCents, tot.ChangeCents)
	}
}
