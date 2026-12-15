package dfe

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"time"
)

// KeyParts are the fields that make up an NF-e access key (model 55,
// normal emission).
type KeyParts struct {
	UF     int // IBGE state code (cUF)
	At     time.Time
	CNPJ   string // issuer, 14 digits
	Serie  int
	Numero int // nNF
	CNF    int // cNF, 8 digits
}

// AccessKey builds the 44-digit access key:
// cUF(2) AAMM(4) CNPJ(14) mod(2)=55 serie(3) nNF(9) tpEmis(1)=1 cNF(8) cDV(1).
// AAMM is the month of At in Brasília time, the zone dhEmi is written in.
func AccessKey(p KeyParts) (string, error) {
	switch {
	case p.UF < 11 || p.UF > 99:
		return "", fmt.Errorf("UF %d inválida", p.UF)
	case !cnpjRE.MatchString(p.CNPJ):
		return "", errors.New("CNPJ deve ter 14 dígitos")
	case p.Serie < 0 || p.Serie > 999:
		return "", fmt.Errorf("série %d fora de 0 a 999", p.Serie)
	case p.Numero < 1 || p.Numero > 999999999:
		return "", fmt.Errorf("número %d fora de 1 a 999999999", p.Numero)
	case p.CNF < 0 || p.CNF > 99999999:
		return "", fmt.Errorf("cNF %d fora de 8 dígitos", p.CNF)
	}
	base := fmt.Sprintf("%02d%s%s55%03d%09d1%08d",
		p.UF, p.At.In(brazil).Format("0601"), p.CNPJ, p.Serie, p.Numero, p.CNF)
	return base + string(rune('0'+checkDigit(base))), nil
}

// The layout of the 44-digit access key, as AccessKey writes it. Code
// outside dfe reads the key only through ValidKey, KeyCNPJ and
// KeySerieNumero, so the alphanumeric CNPJ (pendência 52) changes it here.
const (
	keyCNPJStart, keyCNPJEnd     = 6, 20
	keySerieStart, keySerieEnd   = 22, 25
	keyNumeroStart, keyNumeroEnd = 25, 34
)

// ValidKey reports whether key has the shape of an NF-e access key: 44
// digits. The check digit is not verified.
func ValidKey(key string) bool {
	return keyRE.MatchString(key)
}

// KeyCNPJ returns the issuer's CNPJ in the access key, digits 7 to 20, or
// "" when key does not have 44 characters.
func KeyCNPJ(key string) string {
	if len(key) != 44 {
		return ""
	}
	return key[keyCNPJStart:keyCNPJEnd]
}

// KeySerieNumero returns the series and the number (nNF) in the access key,
// or zeros when key is not valid.
func KeySerieNumero(key string) (serie, numero int) {
	if !ValidKey(key) {
		return 0, 0
	}
	serie, _ = strconv.Atoi(key[keySerieStart:keySerieEnd])    // digits: cannot fail
	numero, _ = strconv.Atoi(key[keyNumeroStart:keyNumeroEnd]) // digits: cannot fail
	return serie, numero
}

// KeyUF returns the IBGE code of the state (cUF) in the first two digits of
// the 44-digit access key: the emitter's UF.
func KeyUF(key string) (int, error) {
	if !keyRE.MatchString(key) {
		return 0, fmt.Errorf("chave %q não tem 44 dígitos", key)
	}
	return int(key[0]-'0')*10 + int(key[1]-'0'), nil
}

// checkDigit is the modulo 11 digit, weights 2 to 9 from right to left.
// A remainder of 0 or 1 gives 0.
func checkDigit(digits string) int {
	sum, w := 0, 2
	for i := len(digits) - 1; i >= 0; i-- {
		sum += int(digits[i]-'0') * w
		if w == 9 {
			w = 2
		} else {
			w++
		}
	}
	if r := sum % 11; r > 1 {
		return 11 - r
	}
	return 0
}

// RandomCNF returns an 8-digit random code that differs from numero and is
// not an obvious sequence, as the MOC requires.
func RandomCNF(numero int) (int, error) {
	max := big.NewInt(100000000)
	for {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return 0, fmt.Errorf("gerando cNF: %w", err)
		}
		if c := int(n.Int64()); validCNF(c, numero) {
			return c, nil
		}
	}
}

// validCNF reports whether cnf may go in a key: not equal to the note's
// number, not eight equal digits and not 12345678 or 87654321.
func validCNF(cnf, numero int) bool {
	if cnf == numero || cnf == 12345678 || cnf == 87654321 {
		return false
	}
	return cnf%11111111 != 0 // 00000000, 11111111, ..., 99999999
}
