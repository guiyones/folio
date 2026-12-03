package dfe

import (
	"errors"
	"fmt"
)

// ErrUFNotSupported is returned for a state whose authorizer addresses are
// not known yet.
var ErrUFNotSupported = errors.New("UF ainda não suportada na emissão")

// ErrNoAuthorizer is returned by the authorizer services when the Client was
// built without WithAuthorizer.
var ErrNoAuthorizer = errors.New("cliente sem endereços do autorizador (use WithAuthorizer)")

// Authorizer holds the addresses of the web services of a state authorizer.
// UF is the IBGE code of the state, sent as cUF in the messages.
type Authorizer struct {
	UF                                              int
	Autorizacao, RetAutorizacao, ConsultaProtocolo  string
	StatusServico, RecepcaoEvento, ConsultaCadastro string
}

// ufSigla maps the IBGE code of the supported states to their acronym.
var ufSigla = map[int]string{41: "PR"}

// AuthorizerFor returns the authorizer addresses of uf in env. Only PR is
// supported for now.
func AuthorizerFor(uf int, env Env) (Authorizer, error) {
	if uf != 41 {
		return Authorizer{}, fmt.Errorf("UF %d: %w", uf, ErrUFNotSupported)
	}

	host := "https://nfe.sefa.pr.gov.br"
	if env != Production {
		host = "https://homologacao.nfe.sefa.pr.gov.br"
	}
	return Authorizer{
		UF:                uf,
		Autorizacao:       host + "/nfe/NFeAutorizacao4",
		RetAutorizacao:    host + "/nfe/NFeRetAutorizacao4",
		ConsultaProtocolo: host + "/nfe/NFeConsultaProtocolo4",
		StatusServico:     host + "/nfe/NFeStatusServico4",
		RecepcaoEvento:    host + "/nfe/NFeRecepcaoEvento4",
		ConsultaCadastro:  host + "/nfe/CadConsultaCadastro4",
	}, nil
}
