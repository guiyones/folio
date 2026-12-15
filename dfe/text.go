package dfe

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// typography swaps the characters that editors put in free text for the
// plain ones SEFAZ accepts.
var typography = strings.NewReplacer(
	"–", "-", "—", "-",
	"‘", "'", "’", "'",
	"“", `"`, "”", `"`,
)

// cleanText is the one normalization of free text in dfe: dashes and curly
// quotes become plain ones, line breaks, tabs and other spaces become a
// single space, and the ends are trimmed. Validate checks the cleaned text
// and Build writes it.
func cleanText(s string) string {
	return strings.Join(strings.Fields(typography.Replace(s)), " ")
}

// sefazRune reports whether r fits TString: printable Latin-1, that is,
// space to "~" and NBSP to "ÿ". cleanText already took the spaces off the
// ends.
func sefazRune(r rune) bool {
	return (r >= ' ' && r <= '~') || (r >= 0xA0 && r <= 0xFF)
}

// checkText reports a character SEFAZ refuses or a length outside min..max,
// naming the field. Empty text is not checked: whether a field is required
// is up to the caller.
func checkText(field, s string, min, max int, add func(string, ...any)) {
	if s == "" {
		return
	}
	for _, r := range s {
		if !sefazRune(r) {
			add("%s: caractere não aceito pela SEFAZ: %q", field, r)
			return
		}
	}
	switch n := utf8.RuneCountInString(s); {
	case n > max:
		add("%s com %d caracteres (máximo %d)", field, n, max)
	case n < min:
		add("%s com %s (mínimo %d)", field, plural(n, "caractere", "caracteres"), min)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// checkAddress checks the free text of an address against the sizes of
// TEnderEmi and TEndereco, and the CEP and phone, which Build writes with
// only their digits. An empty CEP or phone is left out of the XML.
func checkAddress(who string, a Address, add func(string, ...any)) {
	checkText(who+": logradouro", a.Street, 2, 60, add)
	checkText(who+": número", a.Number, 1, 60, add)
	checkText(who+": complemento", a.Complement, 1, 60, add)
	checkText(who+": bairro", a.District, 2, 60, add)
	checkText(who+": município", a.CityName, 2, 60, add)
	if strings.TrimSpace(a.CEP) != "" && len(digits(a.CEP)) != 8 {
		add("%s: CEP precisa ter 8 dígitos", who)
	}
	if strings.TrimSpace(a.Phone) != "" {
		checkPhone(who, a.Phone, add)
	}
}

// checkPhone reports a phone whose digits are not 6 to 14 (TFone).
func checkPhone(who, phone string, add func(string, ...any)) {
	if n := len(digits(phone)); n < 6 || n > 14 {
		add("%s: telefone precisa ter de 6 a 14 dígitos", who)
	}
}

// =============================================================================

func (a Address) clean() Address {
	a.Street, a.Number, a.Complement = cleanText(a.Street), cleanText(a.Number), cleanText(a.Complement)
	a.District, a.CityName = cleanText(a.District), cleanText(a.CityName)
	return a
}

func (e Emitter) clean() Emitter {
	e.Name, e.Fantasy, e.Address = cleanText(e.Name), cleanText(e.Fantasy), e.Address.clean()
	return e
}

func (r RespTec) clean() RespTec {
	r.Contact, r.Email = cleanText(r.Contact), cleanText(r.Email)
	return r
}

// clean returns a copy of n with its free text cleaned. The items and
// payments are copied, so the caller's slices stay as they were.
func (n NoteInput) clean() NoteInput {
	n.NatOp, n.Extra = cleanText(n.NatOp), cleanText(n.Extra)
	n.Recipient.Name, n.Recipient.Email = cleanText(n.Recipient.Name), cleanText(n.Recipient.Email)
	n.Recipient.Address = n.Recipient.Address.clean()
	n.Transport.CarrierName = cleanText(n.Transport.CarrierName)

	n.Items = slices.Clone(n.Items)
	for i := range n.Items {
		it := &n.Items[i]
		it.Code, it.Description, it.Unit = cleanText(it.Code), cleanText(it.Description), cleanText(it.Unit)
	}
	n.Payments = slices.Clone(n.Payments)
	for i := range n.Payments {
		n.Payments[i].Description = cleanText(n.Payments[i].Description)
	}
	return n
}
