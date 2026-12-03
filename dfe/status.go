package dfe

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const statusAction = "http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4/nfeStatusServicoNF"

// StatusResult is the answer of NFeStatusServico. CStat 107 means the
// service is operating.
type StatusResult struct {
	CStat      string
	Motivo     string
	At         time.Time
	AvgSeconds int
}

// StatusServico asks the authorizer whether its services are up.
func (c *Client) StatusServico(ctx context.Context) (StatusResult, error) {
	if c.auth == nil {
		return StatusResult{}, ErrNoAuthorizer
	}

	msg := fmt.Sprintf(`<consStatServ xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00">`+
		`<tpAmb>%d</tpAmb><cUF>%d</cUF><xServ>STATUS</xServ></consStatServ>`, c.env, c.auth.UF)
	body := `<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4">` + msg + `</nfeDadosMsg>`

	data, err := c.call(ctx, c.auth.StatusServico, statusAction, []byte(body))
	if err != nil {
		return StatusResult{}, fmt.Errorf("NFeStatusServico: %w", err)
	}

	var ret struct {
		CStat    string `xml:"cStat"`
		XMotivo  string `xml:"xMotivo"`
		DhRecbto string `xml:"dhRecbto"`
		TMed     string `xml:"tMed"`
	}
	found, err := decodeFirst(data, "retConsStatServ", &ret)
	if err != nil {
		return StatusResult{}, fmt.Errorf("lendo retConsStatServ: %w", err)
	}
	if !found {
		return StatusResult{}, fmt.Errorf("a resposta não tem retConsStatServ")
	}

	r := StatusResult{CStat: strings.TrimSpace(ret.CStat), Motivo: strings.TrimSpace(ret.XMotivo)}
	if s := strings.TrimSpace(ret.DhRecbto); s != "" {
		at, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return StatusResult{}, fmt.Errorf("dhRecbto %q: %w", s, err)
		}
		r.At = at
	}
	if s := strings.TrimSpace(ret.TMed); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			return StatusResult{}, fmt.Errorf("tMed %q: %w", s, err)
		}
		r.AvgSeconds = n
	}
	return r, nil
}
