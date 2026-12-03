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

// Authorizer holds the addresses of the web services of the SEFAZ of the
// emitter's state. It serves the services about the emitter's own notes:
// authorization, its return, protocol lookup, service status, the events of
// the note itself (such as cancellation) and the registration lookup. The
// events the recipient sends, such as the Ciência, and NFeDistribuicaoDFe go
// to the Ambiente Nacional instead, in Endpoints.
//
// UF is the IBGE code of the state, sent as cUF in the messages, Sigla its
// acronym ("PR"), and Env the environment the addresses belong to.
type Authorizer struct {
	UF                                              int
	Sigla                                           string
	Env                                             Env
	Autorizacao, RetAutorizacao, ConsultaProtocolo  string
	StatusServico, RecepcaoEvento, ConsultaCadastro string
}

// authorizers maps the IBGE code of each supported state to its acronym and
// to the hosts of its authorizer. The paths below are the ones of PR; a new
// state with other paths needs them here too.
var authorizers = map[int]struct {
	sigla, prodHost, homHost string
}{
	41: {sigla: "PR", prodHost: "https://nfe.sefa.pr.gov.br", homHost: "https://homologacao.nfe.sefa.pr.gov.br"},
}

// AuthorizerFor returns the authorizer addresses of uf in env. Only PR is
// supported for now.
func AuthorizerFor(uf int, env Env) (Authorizer, error) {
	st, ok := authorizers[uf]
	if !ok {
		return Authorizer{}, fmt.Errorf("UF %d: %w", uf, ErrUFNotSupported)
	}

	host := st.prodHost
	if env != Production {
		host = st.homHost
	}
	return Authorizer{
		UF:                uf,
		Sigla:             st.sigla,
		Env:               env,
		Autorizacao:       host + "/nfe/NFeAutorizacao4",
		RetAutorizacao:    host + "/nfe/NFeRetAutorizacao4",
		ConsultaProtocolo: host + "/nfe/NFeConsultaProtocolo4",
		StatusServico:     host + "/nfe/NFeStatusServico4",
		RecepcaoEvento:    host + "/nfe/NFeRecepcaoEvento4",
		ConsultaCadastro:  host + "/nfe/CadConsultaCadastro4",
	}, nil
}

// envName returns the environment name used in messages.
func envName(env Env) string {
	switch env {
	case Production:
		return "produção"
	case Homologation:
		return "homologação"
	}
	return fmt.Sprintf("ambiente %d", env)
}
