package dfe

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
)

func loadExample(t *testing.T) (NoteInput, Emitter) {
	t.Helper()
	var n NoteInput
	var e Emitter
	for path, v := range map[string]any{"../docs/exemplos/nota.json": &n, "../docs/exemplos/emitente.json": &e} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, v); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	return n, e
}

func wantProblem(t *testing.T, p Problems, sub string) {
	t.Helper()
	for _, m := range p {
		if strings.Contains(m, sub) {
			return
		}
	}
	t.Errorf("faltou %q em %q", sub, p)
}

func TestValidateExampleOK(t *testing.T) {
	n, e := loadExample(t)
	if p := Validate(n, e); p != nil {
		t.Fatalf("problemas: %v", p)
	}
}

func TestValidateRules(t *testing.T) {
	tests := []struct {
		name string
		mod  func(n *NoteInput, e *Emitter)
		want string
	}{
		{"RecipientCNPJ", func(n *NoteInput, e *Emitter) { n.Recipient.CNPJ = "12345678000196" }, "CNPJ do destinatário inválido"},
		{"RecipientNoIE", func(n *NoteInput, e *Emitter) { n.Recipient.IE = "" }, "destinatário sem IE: venda a não contribuinte ainda não suportada"},
		{"OtherUF", func(n *NoteInput, e *Emitter) { n.Recipient.Address.UF = "SC" }, "venda para outra UF ainda não suportada"},
		{"CSOSN", func(n *NoteInput, e *Emitter) { n.Items[0].CSOSN = "101" }, "CSOSN 101 ainda não suportado"},
		{"PISCST", func(n *NoteInput, e *Emitter) { n.Items[0].PISCST = "01" }, "CST de PIS 01 ainda não suportado"},
		{"COFINSCST", func(n *NoteInput, e *Emitter) { n.Items[0].COFINSCST = "01" }, "CST de COFINS 01 ainda não suportado"},
		{"CRT2", func(n *NoteInput, e *Emitter) { e.CRT = 2 }, "CRT 2 (Simples com excesso de sublimite) ainda não suportado"},
		{"CRTInvalid", func(n *NoteInput, e *Emitter) { e.CRT = 9 }, "CRT 9 do emitente inválido"},
		{"CRT", func(n *NoteInput, e *Emitter) { e.CRT = 3 }, "regime normal (CRT 3) ainda não suportado"},
		{"NCM", func(n *NoteInput, e *Emitter) { n.Items[0].NCM = "1234" }, "item 1: NCM precisa ter 8 dígitos"},
		{"CityCode", func(n *NoteInput, e *Emitter) { n.Recipient.Address.CityCode = 123 }, "código IBGE do município do destinatário precisa ter 7 dígitos"},
		{"NoItems", func(n *NoteInput, e *Emitter) { n.Items = nil }, "a nota precisa de pelo menos um item"},
		{"TooManyItems", func(n *NoteInput, e *Emitter) { n.Items = make([]Item, 991) }, "no máximo 990 itens"},
		{"NoPaymentKind", func(n *NoteInput, e *Emitter) {
			n.Payments = []Payment{{Kind: "90"}, {Kind: "01", AmountCents: 100}}
		}, `"90" (sem pagamento) não pode vir com outra forma`},
		{"XPag", func(n *NoteInput, e *Emitter) { n.Payments[0].Kind = "99" }, "forma de pagamento 99 precisa de descrição"},
		{"CFOP", func(n *NoteInput, e *Emitter) { n.Items[0].CFOP = "6102" }, "item 1: CFOP 6102 é interestadual"},
		{"TransportModeMissing", func(n *NoteInput, e *Emitter) { n.Transport.Mode = nil }, "transporte: informe o modo do frete (0, 1, 2, 3, 4 ou 9)"},
		{"TransportModeInvalid", func(n *NoteInput, e *Emitter) { five := 5; n.Transport.Mode = &five }, "transporte: informe o modo do frete (0, 1, 2, 3, 4 ou 9)"},
		{"PriceZero", func(n *NoteInput, e *Emitter) { n.Items[1].UnitPrice = Decimal{} }, "item 2: preço precisa ser maior que zero"},
		{"NoteDiscountNegative", func(n *NoteInput, e *Emitter) { n.DiscountCents = -1 }, "desconto não pode ser negativo"},
		{"NoteFreightNegative", func(n *NoteInput, e *Emitter) { n.FreightCents = -1 }, "frete não pode ser negativo"},
		{"NoteInsuranceNegative", func(n *NoteInput, e *Emitter) { n.InsuranceCents = -1 }, "seguro não pode ser negativo"},
		{"NoteOtherNegative", func(n *NoteInput, e *Emitter) { n.OtherCents = -1 }, "outras despesas não podem ser negativas"},
		{"ItemDiscountNegative", func(n *NoteInput, e *Emitter) { n.Items[0].DiscountCents = -1 }, "item 1: desconto não pode ser negativo"},
		{"ItemFreightNegative", func(n *NoteInput, e *Emitter) { n.Items[1].FreightCents = -1 }, "item 2: frete não pode ser negativo"},
		{"ItemInsuranceNegative", func(n *NoteInput, e *Emitter) { n.Items[2].InsuranceCents = -1 }, "item 3: seguro não pode ser negativo"},
		{"ItemOtherNegative", func(n *NoteInput, e *Emitter) { n.Items[0].OtherCents = -1 }, "item 1: outras despesas não podem ser negativas"},
		{"PaymentNegative", func(n *NoteInput, e *Emitter) { n.Payments[1].AmountCents = -1 }, "pagamento 2: valor não pode ser negativo"},
		{"QtyZero", func(n *NoteInput, e *Emitter) { n.Items[0].Qty = Decimal{} }, "item 1: quantidade precisa ser maior que zero"},
		{"TotalOverLimit", func(n *NoteInput, e *Emitter) {
			n.Items[0].Qty, n.Items[0].UnitPrice = Decimal{units: 1}, Decimal{units: 999999999999999, scale: 2}
		}, "total da nota acima do limite"},
		{"TotalOverflow", func(n *NoteInput, e *Emitter) {
			n.Items[0].FreightCents, n.Items[1].FreightCents = math.MaxInt64, math.MaxInt64
		}, "total da nota acima do limite"},
		{"CSOSN500WithoutCEST", func(n *NoteInput, e *Emitter) { n.Items[1].CSOSN = "500" }, "item 2: CSOSN 500 exige o CEST (7 dígitos)"},
		{"CESTLength", func(n *NoteInput, e *Emitter) { n.Items[0].CEST = "123456" }, "item 1: CEST precisa ter 7 dígitos"},
		{"CESTDigits", func(n *NoteInput, e *Emitter) { n.Items[0].CEST = "12345a7" }, "item 1: CEST precisa ter 7 dígitos"},
		{"PaymentKind", func(n *NoteInput, e *Emitter) { n.Payments[1].Kind = "14" }, "pagamento 2: forma de pagamento 14 inválida"},
		{"PaymentKindFormat", func(n *NoteInput, e *Emitter) { n.Payments[0].Kind = "1" }, "pagamento 1: forma de pagamento 1 inválida"},
		{"PaymentTerm", func(n *NoteInput, e *Emitter) { n.Payments[0].Term = 2 }, "pagamento 1: indicador de pagamento 2 inválido (0 à vista, 1 a prazo)"},
		{"TooManyPayments", func(n *NoteInput, e *Emitter) {
			n.Payments = make([]Payment, 101)
			for i := range n.Payments {
				n.Payments[i] = Payment{Kind: "01", AmountCents: 100}
			}
		}, "a nota pode ter no máximo 100 pagamentos"},
		{"NoPaymentWithAmount", func(n *NoteInput, e *Emitter) { n.Payments = []Payment{{Kind: "90", AmountCents: 4825}} }, `pagamento 1: "sem pagamento" não pode ter valor`},
		{"Origin", func(n *NoteInput, e *Emitter) { n.Items[2].Origin = 9 }, "item 3: origem 9 inválida (0 a 8)"},
		{"OriginNegative", func(n *NoteInput, e *Emitter) { n.Items[0].Origin = -1 }, "item 1: origem -1 inválida (0 a 8)"},
		{"RecipientIEIsento", func(n *NoteInput, e *Emitter) { n.Recipient.IE = "ISENTO" }, "destinatário precisa ser contribuinte com IE"},
		{"RecipientIELetters", func(n *NoteInput, e *Emitter) { n.Recipient.IE = "90.123.456-7" }, "IE do destinatário deve ter só números"},
		{"RecipientIEShort", func(n *NoteInput, e *Emitter) { n.Recipient.IE = "1" }, "IE do destinatário deve ter de 2 a 14 dígitos"},
		{"RecipientIELong", func(n *NoteInput, e *Emitter) { n.Recipient.IE = "123456789012345" }, "IE do destinatário deve ter de 2 a 14 dígitos"},
		{"EmitterIELetters", func(n *NoteInput, e *Emitter) { e.IE = "ISENTO" }, "IE do emitente deve ter só números"},
		{"EmitterIEEmpty", func(n *NoteInput, e *Emitter) { e.IE = "" }, "IE do emitente deve ter de 2 a 14 dígitos"},
		{"CarrierCNPJ", func(n *NoteInput, e *Emitter) { n.Transport.CarrierCNPJ = "11222333000182" }, "CNPJ do transportador inválido"},
		{"EmitterCityUF", func(n *NoteInput, e *Emitter) { e.Address.CityCode = 3550308 }, "código do município do emitente não é da UF PR"},
		{"EmitterCityCode", func(n *NoteInput, e *Emitter) { e.Address.CityCode = 41069 }, "código IBGE do município do emitente precisa ter 7 dígitos"},
		{"RecipientCityUF", func(n *NoteInput, e *Emitter) { n.Recipient.Address.CityCode = 4205407 }, "código do município do destinatário não é da UF PR"},
		{"CFOPInvalid", func(n *NoteInput, e *Emitter) { n.Items[0].CFOP = "51" }, "item 1: CFOP 51 inválido"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, e := loadExample(t)
			tt.mod(&n, &e)
			wantProblem(t, Validate(n, e), tt.want)
		})
	}
}

func TestValidateAccepted(t *testing.T) {
	tests := []struct {
		name string
		mod  func(n *NoteInput, e *Emitter)
	}{
		{"CRT4", func(n *NoteInput, e *Emitter) { e.CRT = 4 }},
		{"CSOSN500", func(n *NoteInput, e *Emitter) { n.Items[0].CSOSN, n.Items[0].CEST = "500", "0100100" }},
		{"CESTWithCSOSN102", func(n *NoteInput, e *Emitter) { n.Items[0].CEST = "0100100" }},
		{"CSOSN400", func(n *NoteInput, e *Emitter) { n.Items[0].CSOSN = "400" }},
		{"CST07", func(n *NoteInput, e *Emitter) { n.Items[0].PISCST, n.Items[0].COFINSCST = "07", "07" }},
		{"Origin8", func(n *NoteInput, e *Emitter) { n.Items[0].Origin = 8 }},
		{"PaymentTerm1", func(n *NoteInput, e *Emitter) { n.Payments[0].Term = 1 }},
		{"PaymentKinds", func(n *NoteInput, e *Emitter) {
			n.Payments = nil
			for _, k := range []string{"01", "02", "03", "04", "05", "10", "11", "12", "13", "15", "16", "17", "18", "19", "20", "21", "22", "91"} {
				n.Payments = append(n.Payments, Payment{Kind: k, AmountCents: 300})
			}
		}},
		{"NoPaymentZero", func(n *NoteInput, e *Emitter) { n.Payments = []Payment{{Kind: "90"}} }},
		{"CarrierCNPJValid", func(n *NoteInput, e *Emitter) { n.Transport.CarrierCNPJ = "12345678000195" }},
		{"CST49", func(n *NoteInput, e *Emitter) { n.Items[0].PISCST, n.Items[0].COFINSCST = "49", "49" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, e := loadExample(t)
			tt.mod(&n, &e)
			if p := Validate(n, e); p != nil {
				t.Fatalf("problemas: %v", p)
			}
		})
	}
}

func TestValidateTransportModeAbsentInJSON(t *testing.T) {
	n, e := loadExample(t)
	n.Transport = Transport{}
	if err := json.Unmarshal([]byte(`{"carrier_name": "", "volumes": 0}`), &n.Transport); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, Validate(n, e), "transporte: informe o modo do frete")

	if err := json.Unmarshal([]byte(`{"mode": 0}`), &n.Transport); err != nil {
		t.Fatal(err)
	}
	if p := Validate(n, e); p != nil {
		t.Fatalf("modo 0 (por conta do emitente) recusado: %v", p)
	}
}

func TestValidatePaymentShort(t *testing.T) {
	n, e := loadExample(t)
	n.Items = n.Items[:1]
	var err error
	if n.Items[0].Qty, err = ParseDecimal("1", 4); err != nil {
		t.Fatal(err)
	}
	if n.Items[0].UnitPrice, err = ParseDecimal("12.50", 4); err != nil {
		t.Fatal(err)
	}
	n.Payments = []Payment{{Kind: "01", AmountCents: 1000}}
	wantProblem(t, Validate(n, e), "pagamentos (R$ 10.00) menores que o total da nota (R$ 12.50)")
}

func TestValidateAllAtOnce(t *testing.T) {
	n, e := loadExample(t)
	e.CRT = 3
	n.Recipient.IE = ""
	n.Items[0].NCM = "1234"
	p := Validate(n, e)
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
	var it Item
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

func TestRespTecFromEnv(t *testing.T) {
	for _, k := range []string{"CNPJ", "CONTATO", "EMAIL", "FONE"} {
		t.Setenv("FOLIO_RESPTEC_"+k, "")
	}
	_, err := RespTecFromEnv()
	if err == nil || !strings.Contains(err.Error(), "FOLIO_RESPTEC_CNPJ") || !strings.Contains(err.Error(), "FOLIO_RESPTEC_FONE") {
		t.Fatalf("err=%v", err)
	}
	t.Setenv("FOLIO_RESPTEC_CNPJ", "11222333000181")
	t.Setenv("FOLIO_RESPTEC_CONTATO", "Maria")
	t.Setenv("FOLIO_RESPTEC_EMAIL", "m@example.com")
	t.Setenv("FOLIO_RESPTEC_FONE", "4130000000")
	r, err := RespTecFromEnv()
	if err != nil || r.Contact != "Maria" || r.Phone != "4130000000" {
		t.Fatalf("r=%+v err=%v", r, err)
	}
}
