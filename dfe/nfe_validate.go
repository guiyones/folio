package dfe

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// maxItems is the limit of det elements in an NF-e.
const maxItems = 990

// Tax codes folio can issue: CSOSN without credit or ST, and the PIS/COFINS
// CSTs without tax or with a fixed 99.
var (
	csosnOK = []string{"102", "103", "300", "400", "500"}
	cstOK   = []string{"04", "05", "06", "07", "08", "09", "49", "99"}
)

// modFreteOK are the freight modes of the layout.
var modFreteOK = []int{0, 1, 2, 3, 4, 9}

// maxPayments is the limit of detPag elements in an NF-e.
const maxPayments = 100

// tPagOK are the payment kinds (tPag) of the current layout. The schema only
// asks for 2 digits; the list comes from the NF-e technical notes.
var tPagOK = []string{
	"01", "02", "03", "04", "05", "10", "11", "12", "13", "15",
	"16", "17", "18", "19", "20", "21", "22", "90", "91", "99",
}

// Problems lists what is wrong with a note, in Portuguese, in field order.
type Problems []string

// Error joins the problems with "; ".
func (p Problems) Error() string {
	return strings.Join(p, "; ")
}

// Validate checks n against what folio can issue today. It returns nil when
// there is nothing wrong; otherwise every problem found, so the client fixes
// them in one round.
func Validate(n NoteInput, e Emitter) Problems {
	var p Problems
	add := func(format string, args ...any) { p = append(p, fmt.Sprintf(format, args...)) }
	n, e = n.clean(), e.clean()

	checkText("natureza da operação", n.NatOp, 1, 60, add)

	switch e.CRT {
	case 1, 4:
	case 2:
		add("CRT 2 (Simples com excesso de sublimite) ainda não suportado")
	case 3:
		add("regime normal (CRT 3) ainda não suportado")
	default:
		add("CRT %d do emitente inválido", e.CRT)
	}
	checkText("emitente: nome", e.Name, 2, 60, add)
	checkText("emitente: nome fantasia", e.Fantasy, 1, 60, add)
	checkIE("emitente", e.IE, add)
	checkAddress("emitente", e.Address, add)
	checkCity("emitente", e.Address, add)

	r := n.Recipient
	if !validCNPJ(r.CNPJ) {
		add("CNPJ do destinatário inválido")
	}
	checkText("destinatário: nome", r.Name, 2, 60, add)
	checkText("destinatário: e-mail", r.Email, 1, 60, add)
	checkAddress("destinatário", r.Address, add)
	switch {
	case r.IE == "":
		add("destinatário sem IE: venda a não contribuinte ainda não suportada")
	case strings.EqualFold(strings.TrimSpace(r.IE), "ISENTO"):
		add("destinatário precisa ser contribuinte com IE")
	default:
		checkIE("destinatário", r.IE, add)
	}
	if r.Address.UF != e.Address.UF {
		add("venda para outra UF ainda não suportada")
	}
	checkCity("destinatário", r.Address, add)

	switch {
	case len(n.Items) == 0:
		add("a nota precisa de pelo menos um item")
	case len(n.Items) > maxItems:
		add("a nota pode ter no máximo %d itens", maxItems)
	default:
		for i, it := range n.Items {
			validateItem(i+1, it, add)
		}
	}

	notNegative("", n.DiscountCents, n.FreightCents, n.InsuranceCents, n.OtherCents, add)
	if m := n.Transport.Mode; m == nil || !slices.Contains(modFreteOK, *m) {
		add("transporte: informe o modo do frete (0, 1, 2, 3, 4 ou 9)")
	}
	if c := n.Transport.CarrierCNPJ; c != "" && !validCNPJ(c) {
		add("CNPJ do transportador inválido")
	}
	checkText("transporte: nome do transportador", n.Transport.CarrierName, 2, 60, add)
	validatePayments(n.Payments, add)
	checkText("informações complementares", n.Extra, 1, 5000, add)
	validateTotals(n, add)
	return p
}

// checkCity reports an IBGE municipality code that does not have 7 digits
// or whose first two are not the code of the address's UF. An unknown UF is
// left for Build, which refuses it.
func checkCity(who string, a Address, add func(string, ...any)) {
	if a.CityCode < 1000000 || a.CityCode > 9999999 {
		add("código IBGE do município do %s precisa ter 7 dígitos", who)
		return
	}
	if uf, ok := ufCodes[a.UF]; ok && a.CityCode/100000 != uf {
		add("código do município do %s não é da UF %s", who, a.UF)
	}
}

// checkIE reports an IE that is not 2 to 14 digits (TIeDestNaoIsento).
func checkIE(who, ie string, add func(string, ...any)) {
	switch {
	case ie != "" && !allDigits(ie):
		add("IE do %s deve ter só números", who)
	case len(ie) < 2 || len(ie) > 14:
		add("IE do %s deve ter de 2 a 14 dígitos", who)
	}
}

// notNegative reports the discount, freight, insurance and other expenses
// below zero, prefixed by where they are ("item 2: ").
func notNegative(where string, discount, freight, insurance, other int64, add func(string, ...any)) {
	for _, f := range []struct {
		value int64
		msg   string
	}{
		{discount, "desconto não pode ser negativo"},
		{freight, "frete não pode ser negativo"},
		{insurance, "seguro não pode ser negativo"},
		{other, "outras despesas não podem ser negativas"},
	} {
		if f.value < 0 {
			add("%s%s", where, f.msg)
		}
	}
}

func validateItem(num int, it Item, add func(string, ...any)) {
	checkText(fmt.Sprintf("item %d: código", num), it.Code, 1, 60, add)
	checkText(fmt.Sprintf("item %d: descrição", num), it.Description, 1, 120, add)
	checkText(fmt.Sprintf("item %d: unidade", num), it.Unit, 1, 6, add)
	if !allDigits(it.NCM) || len(it.NCM) != 8 {
		add("item %d: NCM precisa ter 8 dígitos", num)
	}
	switch {
	case len(it.CFOP) == 4 && allDigits(it.CFOP) && it.CFOP[0] == '5':
	case len(it.CFOP) == 4 && allDigits(it.CFOP) && (it.CFOP[0] == '6' || it.CFOP[0] == '7'):
		add("item %d: CFOP %s é interestadual", num, it.CFOP)
	default:
		add("item %d: CFOP %s inválido", num, it.CFOP)
	}
	if it.Qty.isZero() {
		add("item %d: quantidade precisa ser maior que zero", num)
	}
	if it.UnitPrice.isZero() {
		add("item %d: preço precisa ser maior que zero", num)
	}
	notNegative(fmt.Sprintf("item %d: ", num), it.DiscountCents, it.FreightCents, it.InsuranceCents, it.OtherCents, add)
	switch {
	case it.CEST != "" && (len(it.CEST) != 7 || !allDigits(it.CEST)):
		add("item %d: CEST precisa ter 7 dígitos", num)
	case it.CEST == "" && it.CSOSN == "500":
		add("item %d: CSOSN 500 exige o CEST (7 dígitos)", num)
	}
	if it.Origin < 0 || it.Origin > 8 {
		add("item %d: origem %d inválida (0 a 8)", num, it.Origin)
	}
	if !slices.Contains(csosnOK, it.CSOSN) {
		add("item %d: CSOSN %s ainda não suportado", num, it.CSOSN)
	}
	if !slices.Contains(cstOK, it.PISCST) {
		add("item %d: CST de PIS %s ainda não suportado", num, it.PISCST)
	}
	if !slices.Contains(cstOK, it.COFINSCST) {
		add("item %d: CST de COFINS %s ainda não suportado", num, it.COFINSCST)
	}
}

func validatePayments(pays []Payment, add func(string, ...any)) {
	switch {
	case len(pays) == 0:
		add("a nota precisa de pelo menos uma forma de pagamento")
		return
	case len(pays) > maxPayments:
		add("a nota pode ter no máximo %d pagamentos", maxPayments)
		return
	}
	for i, py := range pays {
		num := i + 1
		if !slices.Contains(tPagOK, py.Kind) {
			add("pagamento %d: forma de pagamento %s inválida", num, py.Kind)
		}
		if py.Term != 0 && py.Term != 1 {
			add("pagamento %d: indicador de pagamento %d inválido (0 à vista, 1 a prazo)", num, py.Term)
		}
		checkText(fmt.Sprintf("pagamento %d: descrição", num), py.Description, 2, 60, add)
		switch {
		case py.AmountCents < 0:
			add("pagamento %d: valor não pode ser negativo", num)
		case py.Kind == "90" && py.AmountCents != 0:
			add(`pagamento %d: "sem pagamento" não pode ter valor`, num)
		}
	}
	if len(pays) > 1 && noPayment(pays) {
		add(`"90" (sem pagamento) não pode vir com outra forma`)
	}
	for _, py := range pays {
		if py.Kind == "99" && py.Description == "" {
			add("forma de pagamento 99 precisa de descrição")
			break
		}
	}
}

// validateTotals reports the problems that come from the arithmetic of the
// note: a discount larger than its item and payments below the total.
func validateTotals(n NoteInput, add func(string, ...any)) {
	if len(n.Items) == 0 || len(n.Items) > maxItems {
		return
	}
	vals, tot, err := Compute(n)
	switch {
	case errors.Is(err, errTooLarge):
		add("total da nota acima do limite")
		return
	case err != nil:
		add("%v", err)
		return
	case tot.ProdCents > maxCents || tot.NFCents > maxCents || tot.PaidCents > maxCents:
		add("total da nota acima do limite")
		return
	}
	for i, v := range vals {
		if v.DiscountCents > v.ProdCents {
			add("desconto maior que o valor do item %d", i+1)
		}
	}
	if len(n.Payments) == 0 || noPayment(n.Payments) {
		return
	}
	if tot.PaidCents < tot.NFCents {
		add("pagamentos (R$ %s) menores que o total da nota (R$ %s)", FormatCents(tot.PaidCents), FormatCents(tot.NFCents))
	}
}

// RespTecFromEnv reads the technical contact from FOLIO_RESPTEC_CNPJ,
// _CONTATO, _EMAIL and _FONE, naming the ones that are missing.
func RespTecFromEnv() (RespTec, error) {
	var r RespTec
	vars := []struct {
		name string
		dst  *string
	}{
		{"FOLIO_RESPTEC_CNPJ", &r.CNPJ},
		{"FOLIO_RESPTEC_CONTATO", &r.Contact},
		{"FOLIO_RESPTEC_EMAIL", &r.Email},
		{"FOLIO_RESPTEC_FONE", &r.Phone},
	}
	var missing []string
	for _, v := range vars {
		if *v.dst = strings.TrimSpace(os.Getenv(v.name)); *v.dst == "" {
			missing = append(missing, v.name)
		}
	}
	if len(missing) > 0 {
		return RespTec{}, fmt.Errorf("responsável técnico: faltam as variáveis %s", strings.Join(missing, ", "))
	}
	return r, nil
}
