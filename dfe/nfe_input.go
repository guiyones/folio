package dfe

import (
	"encoding/json"
	"fmt"
	"time"
)

// Address is a postal address as the NF-e carries it. CityCode is the
// 7-digit IBGE code of the municipality.
type Address struct {
	Street     string `json:"street"`
	Number     string `json:"number"`
	Complement string `json:"complement"`
	District   string `json:"district"`
	CityCode   int    `json:"city_code"`
	CityName   string `json:"city_name"`
	UF         string `json:"uf"`
	CEP        string `json:"cep"`
	Phone      string `json:"phone"`
}

// Emitter is the company that issues the note. Its JSON is the file written
// by "folio sefaz cadastro --emitente".
type Emitter struct {
	CNPJ    string  `json:"cnpj"`
	Name    string  `json:"name"`
	Fantasy string  `json:"fantasy"`
	IE      string  `json:"ie"`
	CRT     int     `json:"crt"`
	Address Address `json:"address"`
}

// Recipient is the buyer.
type Recipient struct {
	CNPJ    string  `json:"cnpj"`
	Name    string  `json:"name"`
	IE      string  `json:"ie"`
	Email   string  `json:"email"`
	Address Address `json:"address"`
}

// Item is one line of the note. Qty and UnitPrice travel as JSON strings.
type Item struct {
	Code           string  `json:"code"`
	Description    string  `json:"description"`
	GTIN           string  `json:"gtin"`
	NCM            string  `json:"ncm"`
	CEST           string  `json:"cest"`
	CFOP           string  `json:"cfop"`
	Unit           string  `json:"unit"`
	Qty            Decimal `json:"qty"`
	UnitPrice      Decimal `json:"unit_price"`
	DiscountCents  int64   `json:"discount_cents"`
	FreightCents   int64   `json:"freight_cents"`
	InsuranceCents int64   `json:"insurance_cents"`
	OtherCents     int64   `json:"other_cents"`
	Origin         int     `json:"origin"`
	CSOSN          string  `json:"csosn"`
	PISCST         string  `json:"pis_cst"`
	COFINSCST      string  `json:"cofins_cst"`
}

// Transport is the freight data. Mode is modFrete; it is a pointer so a JSON
// without "mode" is told apart from mode 0 and refused.
type Transport struct {
	Mode        *int   `json:"mode"`
	CarrierCNPJ string `json:"carrier_cnpj"`
	CarrierName string `json:"carrier_name"`
	Volumes     int    `json:"volumes"`
}

// Payment is one form of payment. Kind is tPag, Term is indPag (0 or 1).
type Payment struct {
	Kind        string `json:"kind"`
	Description string `json:"description"`
	AmountCents int64  `json:"amount_cents"`
	Term        int    `json:"term"`
}

// NoteInput is what the client sends. The totals-level amounts are spread over
// the items when the note is built.
type NoteInput struct {
	NatOp          string    `json:"nat_op"`
	Presence       int       `json:"presence"` // indPres
	Recipient      Recipient `json:"recipient"`
	Items          []Item    `json:"items"`
	DiscountCents  int64     `json:"discount_cents"`
	FreightCents   int64     `json:"freight_cents"`
	InsuranceCents int64     `json:"insurance_cents"`
	OtherCents     int64     `json:"other_cents"`
	Transport      Transport `json:"transport"`
	Payments       []Payment `json:"payments"`
	Extra          string    `json:"extra"` // infCpl
}

// RespTec identifies the technical contact (responsável técnico).
type RespTec struct {
	CNPJ    string `json:"cnpj"`
	Contact string `json:"contact"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
}

// Issue is the complete note to build: the client's Note plus what the
// server decides.
type Issue struct {
	Env     Env
	Emitter Emitter
	Serie   int
	Numero  int
	CNF     int
	At      time.Time
	Note    NoteInput
	RespTec RespTec
}

// MarshalJSON writes d as a string with 4 decimals ("2.0000").
func (d Decimal) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(d.String(4))
	if err != nil {
		return nil, fmt.Errorf("decimal para JSON: %w", err)
	}
	return b, nil
}

// UnmarshalJSON reads d from a string with up to 4 decimals.
func (d *Decimal) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("número precisa ser texto, como \"2.0000\": %w", err)
	}
	v, err := ParseDecimal(s, 4)
	if err != nil {
		return fmt.Errorf("lendo decimal: %w", err)
	}
	*d = v
	return nil
}
