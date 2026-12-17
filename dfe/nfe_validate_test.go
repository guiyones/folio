package dfe_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/guiyones/folio/dfe"
)

func TestValidateExampleOK(t *testing.T) {
	n, e := loadExample(t)
	if p := dfe.Validate(n, e); p != nil {
		t.Fatalf("problemas: %v", p)
	}
}

func TestValidateRules(t *testing.T) {
	one, maxPrice := mustDec(t, "1"), mustDec(t, "9999999999999.99") // 999999999999999 centavos
	tests := []struct {
		name string
		mod  func(n *dfe.NoteInput, e *dfe.Emitter)
		want string
	}{
		{"RecipientCNPJ", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.CNPJ = "12345678000196" }, "CNPJ do destinatário inválido"},
		{"RecipientNoIE", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.IE = "" }, "destinatário sem IE: venda a não contribuinte ainda não suportada"},
		{"OtherUF", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.Address.UF = "SC" }, "venda para outra UF ainda não suportada"},
		{"CSOSN", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].CSOSN = "101" }, "CSOSN 101 ainda não suportado"},
		{"PISCST", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].PISCST = "01" }, "CST de PIS 01 ainda não suportado"},
		{"COFINSCST", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].COFINSCST = "01" }, "CST de COFINS 01 ainda não suportado"},
		{"CRT2", func(n *dfe.NoteInput, e *dfe.Emitter) { e.CRT = 2 }, "CRT 2 (Simples com excesso de sublimite) ainda não suportado"},
		{"CRTInvalid", func(n *dfe.NoteInput, e *dfe.Emitter) { e.CRT = 9 }, "CRT 9 do emitente inválido"},
		{"CRT", func(n *dfe.NoteInput, e *dfe.Emitter) { e.CRT = 3 }, "regime normal (CRT 3) ainda não suportado"},
		{"NCM", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].NCM = "1234" }, "item 1: NCM precisa ter 8 dígitos"},
		{"CityCode", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.Address.CityCode = 123 }, "código IBGE do município do destinatário precisa ter 7 dígitos"},
		{"NoItems", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items = nil }, "a nota precisa de pelo menos um item"},
		{"TooManyItems", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items = make([]dfe.Item, 991) }, "no máximo 990 itens"},
		{"NoPaymentKind", func(n *dfe.NoteInput, e *dfe.Emitter) {
			n.Payments = []dfe.Payment{{Kind: "90"}, {Kind: "01", AmountCents: 100}}
		}, `"90" (sem pagamento) não pode vir com outra forma`},
		{"XPag", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Payments[0].Kind = "99" }, "forma de pagamento 99 precisa de descrição"},
		{"CFOP", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].CFOP = "6102" }, "item 1: CFOP 6102 é interestadual"},
		{"TransportModeMissing", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Transport.Mode = nil }, "transporte: informe o modo do frete (0, 1, 2, 3, 4 ou 9)"},
		{"TransportModeInvalid", func(n *dfe.NoteInput, e *dfe.Emitter) { five := 5; n.Transport.Mode = &five }, "transporte: informe o modo do frete (0, 1, 2, 3, 4 ou 9)"},
		{"PriceZero", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[1].UnitPrice = dfe.Decimal{} }, "item 2: preço precisa ser maior que zero"},
		{"NoteDiscountNegative", func(n *dfe.NoteInput, e *dfe.Emitter) { n.DiscountCents = -1 }, "desconto não pode ser negativo"},
		{"NoteFreightNegative", func(n *dfe.NoteInput, e *dfe.Emitter) { n.FreightCents = -1 }, "frete não pode ser negativo"},
		{"NoteInsuranceNegative", func(n *dfe.NoteInput, e *dfe.Emitter) { n.InsuranceCents = -1 }, "seguro não pode ser negativo"},
		{"NoteOtherNegative", func(n *dfe.NoteInput, e *dfe.Emitter) { n.OtherCents = -1 }, "outras despesas não podem ser negativas"},
		{"ItemDiscountNegative", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].DiscountCents = -1 }, "item 1: desconto não pode ser negativo"},
		{"ItemFreightNegative", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[1].FreightCents = -1 }, "item 2: frete não pode ser negativo"},
		{"ItemInsuranceNegative", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[2].InsuranceCents = -1 }, "item 3: seguro não pode ser negativo"},
		{"ItemOtherNegative", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].OtherCents = -1 }, "item 1: outras despesas não podem ser negativas"},
		{"PaymentNegative", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Payments[1].AmountCents = -1 }, "pagamento 2: valor não pode ser negativo"},
		{"QtyZero", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].Qty = dfe.Decimal{} }, "item 1: quantidade precisa ser maior que zero"},
		{"TotalOverLimit", func(n *dfe.NoteInput, e *dfe.Emitter) {
			n.Items[0].Qty, n.Items[0].UnitPrice = one, maxPrice
		}, "total da nota acima do limite"},
		{"TotalOverflow", func(n *dfe.NoteInput, e *dfe.Emitter) {
			n.Items[0].FreightCents, n.Items[1].FreightCents = math.MaxInt64, math.MaxInt64
		}, "total da nota acima do limite"},
		{"CSOSN500WithoutCEST", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[1].CSOSN = "500" }, "item 2: CSOSN 500 exige o CEST (7 dígitos)"},
		{"CESTLength", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].CEST = "123456" }, "item 1: CEST precisa ter 7 dígitos"},
		{"CESTDigits", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].CEST = "12345a7" }, "item 1: CEST precisa ter 7 dígitos"},
		{"PaymentKind", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Payments[1].Kind = "14" }, "pagamento 2: forma de pagamento 14 inválida"},
		{"PaymentKindFormat", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Payments[0].Kind = "1" }, "pagamento 1: forma de pagamento 1 inválida"},
		{"PaymentTerm", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Payments[0].Term = 2 }, "pagamento 1: indicador de pagamento 2 inválido (0 à vista, 1 a prazo)"},
		{"TooManyPayments", func(n *dfe.NoteInput, e *dfe.Emitter) {
			n.Payments = make([]dfe.Payment, 101)
			for i := range n.Payments {
				n.Payments[i] = dfe.Payment{Kind: "01", AmountCents: 100}
			}
		}, "a nota pode ter no máximo 100 pagamentos"},
		{"NoPaymentWithAmount", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Payments = []dfe.Payment{{Kind: "90", AmountCents: 4825}} }, `pagamento 1: "sem pagamento" não pode ter valor`},
		{"Origin", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[2].Origin = 9 }, "item 3: origem 9 inválida (0 a 8)"},
		{"OriginNegative", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].Origin = -1 }, "item 1: origem -1 inválida (0 a 8)"},
		{"RecipientIEIsento", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.IE = "ISENTO" }, "destinatário precisa ser contribuinte com IE"},
		{"RecipientIELetters", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.IE = "90.123.456-7" }, "IE do destinatário deve ter só números"},
		{"RecipientIEShort", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.IE = "1" }, "IE do destinatário deve ter de 2 a 14 dígitos"},
		{"RecipientIELong", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.IE = "123456789012345" }, "IE do destinatário deve ter de 2 a 14 dígitos"},
		{"EmitterIELetters", func(n *dfe.NoteInput, e *dfe.Emitter) { e.IE = "ISENTO" }, "IE do emitente deve ter só números"},
		{"EmitterIEEmpty", func(n *dfe.NoteInput, e *dfe.Emitter) { e.IE = "" }, "IE do emitente deve ter de 2 a 14 dígitos"},
		{"CarrierCNPJ", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Transport.CarrierCNPJ = "11222333000182" }, "CNPJ do transportador inválido"},
		{"EmitterCityUF", func(n *dfe.NoteInput, e *dfe.Emitter) { e.Address.CityCode = 3550308 }, "código do município do emitente não é da UF PR"},
		{"EmitterCityCode", func(n *dfe.NoteInput, e *dfe.Emitter) { e.Address.CityCode = 41069 }, "código IBGE do município do emitente precisa ter 7 dígitos"},
		{"RecipientCityUF", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.Address.CityCode = 4205407 }, "código do município do destinatário não é da UF PR"},
		{"CFOPInvalid", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].CFOP = "51" }, "item 1: CFOP 51 inválido"},
		{"EmitterCEPShort", func(n *dfe.NoteInput, e *dfe.Emitter) { e.Address.CEP = "8001000" }, "emitente: CEP precisa ter 8 dígitos"},
		{"EmitterCEPNoDigits", func(n *dfe.NoteInput, e *dfe.Emitter) { e.Address.CEP = "abc" }, "emitente: CEP precisa ter 8 dígitos"},
		{"RecipientCEPLong", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.Address.CEP = "80420-0000" }, "destinatário: CEP precisa ter 8 dígitos"},
		{"EmitterPhoneShort", func(n *dfe.NoteInput, e *dfe.Emitter) { e.Address.Phone = "12345" }, "emitente: telefone precisa ter de 6 a 14 dígitos"},
		{"RecipientPhoneLong", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.Address.Phone = "123456789012345" }, "destinatário: telefone precisa ter de 6 a 14 dígitos"},
		{"GTINLength", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].GTIN = "1234567890" }, "item 1: GTIN precisa ter 8, 12, 13 ou 14 dígitos"},
		{"GTINDigits", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[1].GTIN = "7891234-67895" }, "item 2: GTIN precisa ter 8, 12, 13 ou 14 dígitos"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, e := loadExample(t)
			tt.mod(&n, &e)
			wantProblem(t, dfe.Validate(n, e), tt.want)
		})
	}
}

func TestValidateAccepted(t *testing.T) {
	tests := []struct {
		name string
		mod  func(n *dfe.NoteInput, e *dfe.Emitter)
	}{
		{"CRT4", func(n *dfe.NoteInput, e *dfe.Emitter) { e.CRT = 4 }},
		{"CSOSN500", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].CSOSN, n.Items[0].CEST = "500", "0100100" }},
		{"CESTWithCSOSN102", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].CEST = "0100100" }},
		{"CSOSN400", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].CSOSN = "400" }},
		{"CST07", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].PISCST, n.Items[0].COFINSCST = "07", "07" }},
		{"Origin8", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].Origin = 8 }},
		{"PaymentTerm1", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Payments[0].Term = 1 }},
		{"PaymentKinds", func(n *dfe.NoteInput, e *dfe.Emitter) {
			n.Payments = nil
			for _, k := range []string{"01", "02", "03", "04", "05", "10", "11", "12", "13", "15", "16", "17", "18", "19", "20", "21", "22", "91"} {
				n.Payments = append(n.Payments, dfe.Payment{Kind: k, AmountCents: 300})
			}
		}},
		{"NoPaymentZero", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Payments = []dfe.Payment{{Kind: "90"}} }},
		{"CarrierCNPJValid", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Transport.CarrierCNPJ = "12345678000195" }},
		{"CST49", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].PISCST, n.Items[0].COFINSCST = "49", "49" }},
		{"CEPAndPhoneEmpty", func(n *dfe.NoteInput, e *dfe.Emitter) {
			e.Address.CEP, e.Address.Phone, n.Recipient.Address.CEP, n.Recipient.Address.Phone = "", "", "", ""
		}},
		{"CEPAndPhoneFormatted", func(n *dfe.NoteInput, e *dfe.Emitter) {
			e.Address.CEP, e.Address.Phone = "80010-000", "(41) 3000-0000"
			n.Recipient.Address.Phone = "123456"
		}},
		{"PhoneMax", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Recipient.Address.Phone = "12345678901234" }},
		{"GTINs", func(n *dfe.NoteInput, e *dfe.Emitter) {
			n.Items[0].GTIN, n.Items[1].GTIN, n.Items[2].GTIN = "12345678", "123456789012", "7891234567895"
		}},
		{"GTIN14", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].GTIN = "17891234567892" }},
		{"SEMGTIN", func(n *dfe.NoteInput, e *dfe.Emitter) { n.Items[0].GTIN = "SEM GTIN" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, e := loadExample(t)
			tt.mod(&n, &e)
			if p := dfe.Validate(n, e); p != nil {
				t.Fatalf("problemas: %v", p)
			}
		})
	}
}

func TestValidateTransportModeAbsentInJSON(t *testing.T) {
	n, e := loadExample(t)
	n.Transport = dfe.Transport{}
	if err := json.Unmarshal([]byte(`{"carrier_name": "", "volumes": 0}`), &n.Transport); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, dfe.Validate(n, e), "transporte: informe o modo do frete")

	if err := json.Unmarshal([]byte(`{"mode": 0}`), &n.Transport); err != nil {
		t.Fatal(err)
	}
	if p := dfe.Validate(n, e); p != nil {
		t.Fatalf("modo 0 (por conta do emitente) recusado: %v", p)
	}
}

func TestValidatePaymentShort(t *testing.T) {
	n, e := loadExample(t)
	n.Items = n.Items[:1]
	var err error
	if n.Items[0].Qty, err = dfe.ParseDecimal("1", 4); err != nil {
		t.Fatal(err)
	}
	if n.Items[0].UnitPrice, err = dfe.ParseDecimal("12.50", 4); err != nil {
		t.Fatal(err)
	}
	n.Payments = []dfe.Payment{{Kind: "01", AmountCents: 1000}}
	wantProblem(t, dfe.Validate(n, e), "pagamentos (R$ 10.00) menores que o total da nota (R$ 12.50)")
}

func TestValidateAllAtOnce(t *testing.T) {
	n, e := loadExample(t)
	e.CRT = 3
	n.Recipient.IE = ""
	n.Items[0].NCM = "1234"
	p := dfe.Validate(n, e)
	want := []string{"regime normal", "destinatário sem IE", "item 1: NCM"}
	if len(p) != 3 {
		t.Fatalf("problemas: %q", p)
	}
	for i, w := range want {
		if !strings.Contains(p[i], w) {
			t.Errorf("p[%d]=%q, quer %q", i, p[i], w)
		}
	}
	if !strings.Contains(p.Error(), "; ") {
		t.Errorf("Error()=%q", p.Error())
	}
}

func TestDecimalJSON(t *testing.T) {
	var it dfe.Item
	if err := json.Unmarshal([]byte(`{"qty":"2","unit_price":"1.25"}`), &it); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(it) // Item always marshals
	if !strings.Contains(string(b), `"qty":"2.0000"`) || !strings.Contains(string(b), `"unit_price":"1.2500"`) {
		t.Errorf("json: %s", b)
	}
	if err := json.Unmarshal([]byte(`{"qty":2}`), &it); err == nil {
		t.Error("número sem aspas deveria falhar")
	}
	if err := json.Unmarshal([]byte(`{"qty":"1.23456"}`), &it); err == nil {
		t.Error("5 casas deveria falhar")
	}
}
