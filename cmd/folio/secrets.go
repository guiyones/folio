package main

import (
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/guiyones/folio/dfe"
	"golang.org/x/term"
)

// pfxPassword reads the certificate password from FOLIO_PFX_PASSWORD or,
// when it is empty, asks for it on the terminal without echo. It is never a
// flag, because flags end up in the shell history.
func pfxPassword() (string, error) {
	if p := os.Getenv("FOLIO_PFX_PASSWORD"); p != "" {
		return p, nil
	}

	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("defina FOLIO_PFX_PASSWORD ou rode num terminal para digitar a senha")
	}

	fmt.Fprint(os.Stderr, "senha do certificado: ")
	p, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", fmt.Errorf("lendo a senha: %w", err)
	}
	return string(p), nil
}

// readPFX reads the certificate file at path and asks for its password
// through pfxPassword.
func readPFX(path string) ([]byte, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", fmt.Errorf("lendo o certificado: %w", err)
	}
	pass, err := pfxPassword()
	if err != nil {
		return nil, "", fmt.Errorf("senha do certificado: %w", err)
	}
	return data, pass, nil
}

// loadCert opens the A1 certificate at path with the password from
// pfxPassword.
func loadCert(path string) (*dfe.Certificate, error) {
	data, pass, err := readPFX(path)
	if err != nil {
		return nil, err
	}
	cert, err := dfe.LoadPFX(data, pass)
	if err != nil {
		return nil, fmt.Errorf("abrindo %s: %w", path, err)
	}
	return cert, nil
}

// sefazRoots returns the system roots plus the ICP-Brasil root, plus the PEM
// file in FOLIO_SEFAZ_CA when the variable is set.
func sefazRoots() (*x509.CertPool, error) {
	roots, err := dfe.ICPBrasilRoots()
	if err != nil {
		return nil, err
	}

	path := os.Getenv("FOLIO_SEFAZ_CA")
	if path == "" {
		return roots, nil
	}

	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("lendo FOLIO_SEFAZ_CA: %w", err)
	}
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("FOLIO_SEFAZ_CA (%s) não tem certificado PEM", path)
	}
	return roots, nil
}

// respTecFromEnv reads the technical contact from FOLIO_RESPTEC_CNPJ,
// _CONTATO, _EMAIL and _FONE, naming the ones that are missing, and refuses
// a contact dfe.Build would refuse in every note.
func respTecFromEnv() (dfe.RespTec, error) {
	var r dfe.RespTec
	vars := []struct {
		name string
		dst  *string
	}{
		{"FOLIO_RESPTEC_CNPJ", &r.CNPJ},
		{"FOLIO_RESPTEC_CONTATO", &r.Contact},
		{"FOLIO_RESPTEC_EMAIL", &r.Email},
		{"FOLIO_RESPTEC_FONE", &r.Phone},
	}
	var missing []string
	for _, v := range vars {
		if *v.dst = strings.TrimSpace(os.Getenv(v.name)); *v.dst == "" {
			missing = append(missing, v.name)
		}
	}
	if len(missing) > 0 {
		return dfe.RespTec{}, fmt.Errorf("responsável técnico: faltam as variáveis %s", strings.Join(missing, ", "))
	}
	if err := dfe.CheckRespTec(r); err != nil {
		return dfe.RespTec{}, fmt.Errorf("variáveis FOLIO_RESPTEC_*: %w", err)
	}
	return r, nil
}
