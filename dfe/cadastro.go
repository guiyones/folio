package dfe

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

const cadastroAction = "http://www.portalfiscal.inf.br/nfe/wsdl/CadConsultaCadastro4/consultaCadastro"

// Cadastro is one registration (infCad) SEFAZ has for a taxpayer.
// Situation is the cSit: "1" habilitado, "0" não habilitado.
type Cadastro struct {
	CNPJ, IE, Name, Fantasy, Situation                  string
	Street, Number, Complement, District, CityName, CEP string
	CityCode                                            int
}

// CadastroResult is the answer of CadConsultaCadastro. Found is empty when
// SEFAZ has no registration (cStat 259).
type CadastroResult struct {
	CStat, Motivo string
	Found         []Cadastro
}

// ConsultaCadastro looks up the registrations of cnpj in the state of the
// authorizer.
func (c *Client) ConsultaCadastro(ctx context.Context, cnpj string) (CadastroResult, error) {
	if c.auth == nil {
		return CadastroResult{}, ErrNoAuthorizer
	}
	if !cnpjRE.MatchString(cnpj) {
		return CadastroResult{}, fmt.Errorf("CNPJ %q precisa ter 14 dígitos", cnpj)
	}
	if c.auth.Sigla == "" {
		return CadastroResult{}, fmt.Errorf("UF %d sem sigla no autorizador: %w", c.auth.UF, ErrUFNotSupported)
	}

	msg := fmt.Sprintf(`<ConsCad xmlns="http://www.portalfiscal.inf.br/nfe" versao="2.00"><infCons>`+
		`<xServ>CONS-CAD</xServ><UF>%s</UF><CNPJ>%s</CNPJ></infCons></ConsCad>`, c.auth.Sigla, cnpj)
	body := `<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/CadConsultaCadastro4">` + msg + `</nfeDadosMsg>`

	data, err := c.call(ctx, c.auth.ConsultaCadastro, cadastroAction, []byte(body))
	if err != nil {
		return CadastroResult{}, fmt.Errorf("CadConsultaCadastro: %w", err)
	}

	var ret struct {
		CStat   string `xml:"infCons>cStat"`
		XMotivo string `xml:"infCons>xMotivo"`
		InfCad  []struct {
			CNPJ  string `xml:"CNPJ"`
			IE    string `xml:"IE"`
			XNome string `xml:"xNome"`
			XFant string `xml:"xFant"`
			CSit  string `xml:"cSit"`
			Ender struct {
				XLgr    string `xml:"xLgr"`
				Nro     string `xml:"nro"`
				XCpl    string `xml:"xCpl"`
				XBairro string `xml:"xBairro"`
				CMun    string `xml:"cMun"`
				XMun    string `xml:"xMun"`
				CEP     string `xml:"CEP"`
			} `xml:"ender"`
		} `xml:"infCons>infCad"`
	}
	found, err := decodeFirst(data, "retConsCad", &ret)
	if err != nil {
		return CadastroResult{}, fmt.Errorf("lendo retConsCad: %w", err)
	}
	if !found {
		return CadastroResult{}, fmt.Errorf("a resposta não tem retConsCad")
	}

	r := CadastroResult{CStat: strings.TrimSpace(ret.CStat), Motivo: strings.TrimSpace(ret.XMotivo)}
	for _, i := range ret.InfCad {
		cad := Cadastro{
			CNPJ:       strings.TrimSpace(i.CNPJ),
			IE:         strings.TrimSpace(i.IE),
			Name:       strings.TrimSpace(i.XNome),
			Fantasy:    strings.TrimSpace(i.XFant),
			Situation:  strings.TrimSpace(i.CSit),
			Street:     strings.TrimSpace(i.Ender.XLgr),
			Number:     strings.TrimSpace(i.Ender.Nro),
			Complement: strings.TrimSpace(i.Ender.XCpl),
			District:   strings.TrimSpace(i.Ender.XBairro),
			CityName:   strings.TrimSpace(i.Ender.XMun),
			CEP:        strings.TrimSpace(i.Ender.CEP),
		}
		if s := strings.TrimSpace(i.Ender.CMun); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil {
				return CadastroResult{}, fmt.Errorf("cMun %q: %w", s, err)
			}
			cad.CityCode = n
		}
		r.Found = append(r.Found, cad)
	}
	return r, nil
}
