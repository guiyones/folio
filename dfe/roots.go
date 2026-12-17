package dfe

import (
	"crypto/x509"
	_ "embed"
	"fmt"
)

// icpV10SHA256 is the SHA-256 of the DER of the ICP-Brasil v10 root, as
// published by ITI (WebTrust audit report at gov.br/iti, and the file
// https://acraiz.icpbrasil.gov.br/credenciadas/RAIZ/ICP-Brasilv10.crt).
const icpV10SHA256 = "6e0bff069a26994c15de2c4888cc54af84882e5495b7fbf66be9ccffec7489f6"

//go:embed icpbrasil/raiz-v10.pem
var icpV10PEM []byte

// ICPBrasilRoots returns the system roots plus the ICP-Brasil v10 root, which
// signs the chain of the SEFAZ-PR servers and is not in the system roots.
func ICPBrasilRoots() (*x509.CertPool, error) {
	pool, err := x509.SystemCertPool()
	if err != nil {
		return nil, fmt.Errorf("lendo as raízes do sistema: %w", err)
	}
	if !pool.AppendCertsFromPEM(icpV10PEM) {
		return nil, fmt.Errorf("a raiz ICP-Brasil v10 embutida não é um PEM válido")
	}
	return pool, nil
}
