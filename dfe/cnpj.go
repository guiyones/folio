package dfe

import "regexp"

// cnpjRE matches the 14 digits of a CNPJ, without punctuation.
var cnpjRE = regexp.MustCompile(`^[0-9]{14}$`)

// validCNPJ checks the 14 digits and the two check digits.
func validCNPJ(s string) bool {
	if !cnpjRE.MatchString(s) {
		return false
	}
	return checkDigit(s[:12]) == int(s[12]-'0') && checkDigit(s[:13]) == int(s[13]-'0')
}
