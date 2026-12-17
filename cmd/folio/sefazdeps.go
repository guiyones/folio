package main

import (
	"context"
	"crypto/x509"
	"fmt"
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
