package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/guiyones/folio/dfe"
)

// sefazDeps is how the sefaz and nfe modes reach SEFAZ: main passes
// liveSefaz, the tests a fake SEFAZ and a wait that does not sleep.
type sefazDeps struct {
	// roots gives the roots trusted for SEFAZ, read only when a command
	// calls it.
	roots func() (*x509.CertPool, error)
	// authorizer gives the endpoints of the authorizer of a UF.
	authorizer func(uf int, env dfe.Env) (dfe.Authorizer, error)
	// wait pauses between lot lookups.
	wait func(ctx context.Context, d time.Duration) error
}

// liveSefaz is the real SEFAZ: the roots of sefazRoots and the authorizers
// of dfe.
func liveSefaz() sefazDeps {
	return sefazDeps{roots: sefazRoots, authorizer: dfe.AuthorizerFor, wait: sleep}
}

// sleep waits for d, or until ctx is done.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// client is the client for the authorizer of the IBGE code uf in the
// environment amb, and that authorizer.
func (s sefazDeps) client(cert *dfe.Certificate, amb, uf int) (*dfe.Client, dfe.Authorizer, error) {
	a, err := s.authorizer(uf, dfe.Env(amb))
	if err != nil {
		return nil, dfe.Authorizer{}, fmt.Errorf("autorizador: uf[%d]: %w", uf, err)
	}
	roots, err := s.roots()
	if err != nil {
		return nil, dfe.Authorizer{}, fmt.Errorf("raízes da SEFAZ: %w", err)
	}
	client, err := dfe.NewClient(cert, dfe.Env(amb), dfe.WithRootCAs(roots), dfe.WithAuthorizer(a))
	if err != nil {
		return nil, dfe.Authorizer{}, fmt.Errorf("cliente da SEFAZ: %w", err)
	}
	return client, a, nil
}

// keyClient is client for the authorizer of the emitter's UF, the cUF of
// key.
func (s sefazDeps) keyClient(cert *dfe.Certificate, amb int, key string) (*dfe.Client, error) {
	uf, err := dfe.KeyUF(key)
	if err != nil {
		return nil, err
	}
	client, _, err := s.client(cert, amb, uf)
	return client, err
}

// sefaz runs the read-only queries against the authorizer: the service
// status and the registration of a CNPJ. Neither issues anything fiscal.
func sefaz(ctx context.Context, sf sefazDeps, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(out, "uso: folio sefaz <status|cadastro> --pfx arquivo.pfx [--uf 41] [--amb 2]")
		if len(args) == 0 {
			return errors.New("informe o subcomando: status ou cadastro")
		}
		return nil
	}

	sub := args[0]
	if sub != "status" && sub != "cadastro" {
		return fmt.Errorf("subcomando %q desconhecido (use status ou cadastro)", sub)
	}

	flags := flag.NewFlagSet("sefaz "+sub, flag.ContinueOnError)
	flags.SetOutput(out)
	pfxPath := flags.String("pfx", "", "arquivo .pfx do certificado A1 (obrigatório)")
	uf := flags.Int("uf", 41, "código IBGE da UF (41 = PR)")
	amb := flags.Int("amb", 2, "ambiente: 1 produção, 2 homologação")
	var cnpj, emitFile *string
	if sub == "cadastro" {
		cnpj = flags.String("cnpj", "", "CNPJ consultado (padrão: o do certificado)")
		emitFile = flags.String("emitente", "", "grava os dados do emitente neste arquivo .json")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil // Parse already printed the options
		}
		return fmt.Errorf("sefaz %s: %w", sub, err)
	}
	if *pfxPath == "" {
		flags.Usage()
		return errors.New("--pfx é obrigatório")
	}

	cert, err := loadCert(*pfxPath)
	if err != nil {
		return err
	}
	if sub == "cadastro" && *emitFile != "" && *cnpj != "" && *cnpj != cert.CNPJ {
		return fmt.Errorf("--emitente só grava o emitente do próprio certificado (%s), não de %s", cert.CNPJ, *cnpj)
	}

	client, a, err := sf.client(cert, *amb, *uf)
	if err != nil {
		return err
	}

	if sub == "status" {
		r, err := client.StatusServico(ctx)
		if err != nil {
			return fmt.Errorf("sefaz status: %w", err)
		}
		fmt.Fprintf(out, "cStat %s: %s\n", r.CStat, r.Motivo)
		if r.CStat != "107" {
			return errors.New("a SEFAZ não está em operação (esperado 107)")
		}
		return nil
	}

	if *cnpj == "" {
		*cnpj = cert.CNPJ
	}
	return cadastro(ctx, client, *cnpj, *emitFile, a.Sigla, out)
}

// cadastro prints what SEFAZ knows about cnpj and, when emitFile is set,
// saves it as the emitter file.
func cadastro(ctx context.Context, client *dfe.Client, cnpj, emitFile, uf string, out io.Writer) error {
	r, err := client.ConsultaCadastro(ctx, cnpj)
	if err != nil {
		return fmt.Errorf("sefaz cadastro: cnpj[%s]: %w", cnpj, err)
	}
	if len(r.Found) == 0 {
		fmt.Fprintf(out, "cStat %s: %s\n", r.CStat, r.Motivo)
		if emitFile != "" {
			return fmt.Errorf("nenhum cadastro encontrado; %s não foi gravado", filepath.Base(emitFile))
		}
		return errors.New("nenhum cadastro encontrado")
	}

	for _, c := range r.Found {
		situation := "não habilitado"
		if c.Situation == "1" {
			situation = "habilitado"
		}
		fmt.Fprintf(out, "%s\nCNPJ %s, IE %s, situação: %s\n%s, %s %s, %s, %s (%d), CEP %s\n",
			c.Name, c.CNPJ, c.IE, situation, c.Street, c.Number, c.Complement, c.District, c.CityName, c.CityCode, c.CEP)
	}
	if emitFile == "" {
		return nil
	}

	var enabled []dfe.Cadastro
	for _, c := range r.Found {
		if c.Situation == "1" {
			enabled = append(enabled, c)
		}
	}
	switch len(enabled) {
	case 0:
		return fmt.Errorf("nenhuma IE habilitada; %s não foi gravado", filepath.Base(emitFile))
	case 1:
		if err := writeEmitter(emitFile, emitterFrom(enabled[0], uf)); err != nil {
			return err
		}
		// SEFAZ does not say the CRT, and admin emitente refuses 0.
		fmt.Fprintf(out, "%s gravado com \"crt\": 0; preencha \"crt\" (1 Simples Nacional ou 4 MEI) antes de folio admin emitente\n",
			filepath.Base(emitFile))
		return nil
	default:
		ies := make([]string, len(enabled))
		for i, c := range enabled {
			ies[i] = c.IE
		}
		return fmt.Errorf("%d IEs habilitadas (%s); %s não foi gravado", len(enabled), strings.Join(ies, ", "), filepath.Base(emitFile))
	}
}

// emitterFrom fills what SEFAZ knows; CRT, fantasy name and phone are left
// for the owner to fill in.
func emitterFrom(c dfe.Cadastro, uf string) dfe.Emitter {
	return dfe.Emitter{
		CNPJ: c.CNPJ,
		Name: c.Name,
		IE:   c.IE,
		Address: dfe.Address{
			Street: c.Street, Number: c.Number, Complement: c.Complement, District: c.District,
			CityCode: c.CityCode, CityName: c.CityName, UF: uf, CEP: c.CEP,
		},
	}
}

// writeEmitter saves e as JSON with 0600, refusing to replace a file that
// is already there, since the owner may have filled in the empty fields.
func writeEmitter(path string, e dfe.Emitter) error {
	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return fmt.Errorf("montando o JSON do emitente: %w", err)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s já existe; apague-o ou escolha outro nome: %w", path, err)
	}
	if err != nil {
		return fmt.Errorf("criando %s: %w", path, err)
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close() // the write error is the one worth reporting
		return removePartial(path, fmt.Errorf("gravando %s: %w", path, err))
	}
	if err := f.Close(); err != nil {
		return removePartial(path, fmt.Errorf("gravando %s: %w", path, err))
	}
	return nil
}

// removePartial removes the half-written emitter file, so a new run is not
// refused because of it, and returns err joined with any removal error.
func removePartial(path string, err error) error {
	if rmErr := os.Remove(path); rmErr != nil {
		return errors.Join(err, fmt.Errorf("apagando %s: %w", path, rmErr))
	}
	return err
}
