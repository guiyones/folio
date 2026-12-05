package danfe

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/guiyones/folio/dfe"
)

// ErrNotAuthorized is returned by Render for a nfeProc whose protocol is not
// an authorization: a denied note has a proc too, but no DANFE.
var ErrNotAuthorized = errors.New("a nota não está autorizada")

// homologation is the tpAmb of a note without fiscal value.
const homologation = "2"

// CRT of the emitters of the Simples Nacional, whose items carry a CSOSN
// in the place of the CST: the Simples itself and the MEI.
const (
	crtSimples = "1"
	crtMEI     = "4"
)

// The structs below are the part of the nfeProc the DANFE shows. They read
// more than folio issues today (CPF, CST, IPI, vehicle, weights), so that a
// note with those fields still prints them.

type nfeProc struct {
	XMLName xml.Name `xml:"nfeProc"`
	NFe     struct {
		Inf infNFe `xml:"infNFe"`
	} `xml:"NFe"`
	Prot struct {
		Inf infProt `xml:"infProt"`
	} `xml:"protNFe"`
}

type infProt struct {
	DhRecbto string `xml:"dhRecbto"`
	NProt    string `xml:"nProt"`
	CStat    string `xml:"cStat"`
}

type infNFe struct {
	ID  string `xml:"Id,attr"`
	Ide struct {
		NatOp    string `xml:"natOp"`
		Serie    string `xml:"serie"`
		NNF      string `xml:"nNF"`
		DhEmi    string `xml:"dhEmi"`
		DhSaiEnt string `xml:"dhSaiEnt"`
		TpNF     string `xml:"tpNF"`
		TpAmb    string `xml:"tpAmb"`
	} `xml:"ide"`
	Emit struct {
		party
		Ender address `xml:"enderEmit"`
		IEST  string  `xml:"IEST"`
		CRT   string  `xml:"CRT"`
	} `xml:"emit"`
	Dest struct {
		party
		Ender address `xml:"enderDest"`
	} `xml:"dest"`
	Det   []det `xml:"det"`
	Total struct {
		VBC    string `xml:"vBC"`
		VICMS  string `xml:"vICMS"`
		VBCST  string `xml:"vBCST"`
		VST    string `xml:"vST"`
		VProd  string `xml:"vProd"`
		VFrete string `xml:"vFrete"`
		VSeg   string `xml:"vSeg"`
		VDesc  string `xml:"vDesc"`
		VIPI   string `xml:"vIPI"`
		VOutro string `xml:"vOutro"`
		VNF    string `xml:"vNF"`
	} `xml:"total>ICMSTot"`
	Transp struct {
		ModFrete string `xml:"modFrete"`
		Carrier  struct {
			party
			XEnder string `xml:"xEnder"`
			XMun   string `xml:"xMun"`
			UF     string `xml:"UF"`
		} `xml:"transporta"`
		Vehicle struct {
			Placa string `xml:"placa"`
			UF    string `xml:"UF"`
			RNTC  string `xml:"RNTC"`
		} `xml:"veicTransp"`
		Vol []struct {
			QVol  string `xml:"qVol"`
			Esp   string `xml:"esp"`
			Marca string `xml:"marca"`
			NVol  string `xml:"nVol"`
			PesoL string `xml:"pesoL"`
			PesoB string `xml:"pesoB"`
		} `xml:"vol"`
	} `xml:"transp"`
	InfAdic struct {
		InfAdFisco string `xml:"infAdFisco"`
		InfCpl     string `xml:"infCpl"`
	} `xml:"infAdic"`
}

// party is who a block of the DANFE identifies: a company or a person.
type party struct {
	CNPJ  string `xml:"CNPJ"`
	CPF   string `xml:"CPF"`
	XNome string `xml:"xNome"`
	IE    string `xml:"IE"`
}

type address struct {
	XLgr    string `xml:"xLgr"`
	Nro     string `xml:"nro"`
	XCpl    string `xml:"xCpl"`
	XBairro string `xml:"xBairro"`
	XMun    string `xml:"xMun"`
	UF      string `xml:"UF"`
	CEP     string `xml:"CEP"`
	Fone    string `xml:"fone"`
}

type det struct {
	Prod struct {
		CProd  string `xml:"cProd"`
		XProd  string `xml:"xProd"`
		NCM    string `xml:"NCM"`
		CFOP   string `xml:"CFOP"`
		UCom   string `xml:"uCom"`
		QCom   string `xml:"qCom"`
		VUnCom string `xml:"vUnCom"`
		VProd  string `xml:"vProd"`
	} `xml:"prod"`
	Imposto struct {
		// The ICMS element has one child, named after the tax situation
		// (ICMSSN102, ICMS00...); all of them use the same field names.
		ICMS struct {
			Groups []struct {
				Orig  string `xml:"orig"`
				CST   string `xml:"CST"`
				CSOSN string `xml:"CSOSN"`
				VBC   string `xml:"vBC"`
				PICMS string `xml:"pICMS"`
				VICMS string `xml:"vICMS"`
			} `xml:",any"`
		} `xml:"ICMS"`
		IPI struct {
			VIPI string `xml:"vIPI"`
			PIPI string `xml:"pIPI"`
		} `xml:"IPI>IPITrib"`
	} `xml:"imposto"`
}

// note is a parsed nfeProc, ready to draw.
type note struct {
	infNFe
	key      string
	protocol string
	received string
}

// parse reads the nfeProc of an authorized note.
func parse(proc []byte) (note, error) {
	var p nfeProc
	if err := xml.Unmarshal(proc, &p); err != nil {
		return note{}, fmt.Errorf("lendo o nfeProc: %w", err)
	}

	key := strings.TrimPrefix(p.NFe.Inf.ID, "NFe")
	if len(key) != 44 || strings.Trim(key, "0123456789") != "" {
		return note{}, fmt.Errorf("lendo o nfeProc: chave de acesso %q inválida", key)
	}

	if cStat := strings.TrimSpace(p.Prot.Inf.CStat); !dfe.IsAuthorized(cStat) {
		return note{}, fmt.Errorf("protocolo com cStat %q: %w", cStat, ErrNotAuthorized)
	}

	return note{
		infNFe:   p.NFe.Inf,
		key:      key,
		protocol: strings.TrimSpace(p.Prot.Inf.NProt),
		received: dateTime(p.Prot.Inf.DhRecbto),
	}, nil
}

// =============================================================================
// How the DANFE writes what the XML carries.

// dateTime, date and hour write a dhEmi-like value; an empty or unreadable
// one gives an empty field.
func dateTime(s string) string { return layout(s, "02/01/2006 15:04:05") }
func date(s string) string     { return layout(s, "02/01/2006") }
func hour(s string) string     { return layout(s, "15:04:05") }

// layout writes a date and time of the NF-e in format. The time stays in
// the offset the XML has, which is the emitter's.
func layout(s, format string) string {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return ""
	}
	return t.Format(format)
}

// number writes a decimal of the XML ("1518.7500") the Brazilian way
// ("1.518,7500"). An absent value stays empty.
func number(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	whole, frac, hasFrac := strings.Cut(s, ".")

	var sb strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 && whole[i-1] != '-' {
			sb.WriteByte('.')
		}
		sb.WriteRune(c)
	}
	if hasFrac {
		sb.WriteString("," + frac)
	}
	return sb.String()
}

// orZero is number for the columns the DANFE always fills: a value the note
// does not have, like the ICMS of the Simples Nacional, prints as zero.
func orZero(s string) string {
	if strings.TrimSpace(s) == "" {
		return "0,00"
	}
	return number(s)
}

// mask writes the digits of s over pattern, where each '#' takes one digit.
// A value with another number of digits is returned as it came.
func mask(s, pattern string) string {
	if len(s) != strings.Count(pattern, "#") {
		return s
	}
	var sb strings.Builder
	var i int
	for _, c := range pattern {
		if c == '#' {
			sb.WriteByte(s[i])
			i++
			continue
		}
		sb.WriteRune(c)
	}
	return sb.String()
}

// taxID writes the CNPJ, or the CPF when there is no CNPJ.
func (p party) taxID() string {
	if p.CNPJ != "" {
		return mask(p.CNPJ, "##.###.###/####-##")
	}
	return mask(p.CPF, "###.###.###-##")
}

func cep(s string) string { return mask(s, "#####-###") }

func phone(s string) string {
	if len(s) == 11 {
		return mask(s, "(##) #####-####")
	}
	return mask(s, "(##) ####-####")
}

// street is the first line of an address: street, number and complement.
func (a address) street() string {
	s := a.XLgr
	if a.Nro != "" {
		s += ", " + a.Nro
	}
	if a.XCpl != "" {
		s += " - " + a.XCpl
	}
	return s
}

// noteNumber writes the nNF with 9 digits in groups of 3.
func noteNumber(nNF string) string {
	return mask(zeros(nNF, 9), "###.###.###")
}

// series writes the série with 3 digits.
func series(serie string) string {
	return zeros(serie, 3)
}

// zeros pads s with zeros on the left up to n characters.
func zeros(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}

// spacedKey writes the access key in groups of 4 digits.
func spacedKey(key string) string {
	var sb strings.Builder
	for i := 0; i < len(key); i += 4 {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(key[i:min(i+4, len(key))])
	}
	return sb.String()
}

// freight names the modFrete.
func freight(mod string) string {
	switch mod {
	case "0":
		return "0 - Remetente (CIF)"
	case "1":
		return "1 - Destinatário (FOB)"
	case "2":
		return "2 - Terceiros"
	case "3":
		return "3 - Próprio remetente"
	case "4":
		return "4 - Próprio destinatário"
	case "9":
		return "9 - Sem frete"
	}
	return mod
}

// situationTitle is the title of the column of the tax situation, which is
// the origin of the goods followed by the CST or, when the emitter is of
// the Simples Nacional, by the CSOSN.
func (n note) situationTitle() string {
	switch strings.TrimSpace(n.Emit.CRT) {
	case crtSimples, crtMEI:
		return "O/CSOSN"
	}
	return "O/CST"
}
