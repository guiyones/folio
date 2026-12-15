package account

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/platform/crypt"
)

// Errors about the certificate of an account.
var (
	// ErrExpired is returned when the uploaded or stored certificate is no
	// longer valid.
	ErrExpired = errors.New("o certificado está vencido")

	// ErrCannotOpen wraps why a stored certificate did not open, like a
	// seal from another key.
	ErrCannotOpen = errors.New("o certificado guardado não abre")
)

// CNPJMismatchError is returned when the certificate belongs to another
// CNPJ than the account.
type CNPJMismatchError struct {
	Cert    string
	Account string
}

// Error implements the error interface.
func (e *CNPJMismatchError) Error() string {
	return fmt.Sprintf("o certificado é do CNPJ %s, e a conta é do CNPJ %s", e.Cert, e.Account)
}

// UploadCertificate opens pfx with password, checks that it belongs to the
// account and is still valid, seals it with box and stores it, replacing the
// previous certificate. Errors never carry the password.
func UploadCertificate(ctx context.Context, st *Store, box *crypt.Box, a Account, pfx []byte, password string, now time.Time) (StoredCert, error) {
	cert, err := dfe.LoadPFX(pfx, password)
	if err != nil {
		return StoredCert{}, err
	}
	if cert.CNPJ != a.CNPJ {
		return StoredCert{}, &CNPJMismatchError{Cert: cert.CNPJ, Account: a.CNPJ}
	}
	if !cert.NotAfter.After(now) {
		return StoredCert{}, ErrExpired
	}

	sealedPFX, err := box.Seal(pfx, label(a, "pfx"))
	if err != nil {
		return StoredCert{}, fmt.Errorf("selando o certificado: %w", err)
	}
	sealedPass, err := box.Seal([]byte(password), label(a, "password"))
	if err != nil {
		return StoredCert{}, fmt.Errorf("selando a senha: %w", err)
	}

	sc := StoredCert{
		Holder:     cert.Holder,
		CNPJ:       cert.CNPJ,
		NotAfter:   cert.NotAfter,
		UploadedAt: now,
		KeyID:      box.KeyID(),
		PFX:        sealedPFX,
		Password:   sealedPass,
	}
	if err := st.PutCertificate(ctx, a.ID, sc); err != nil {
		return StoredCert{}, err
	}
	return sc, nil
}

// OpenCertificate unseals the stored certificate of a and opens it, checking
// again that it belongs to the account's CNPJ.
func OpenCertificate(a Account, sc StoredCert, box *crypt.Box) (*dfe.Certificate, error) {
	if sc.KeyID != box.KeyID() {
		return nil, fmt.Errorf("o certificado foi selado com a chave %q, e a chave atual é %q", sc.KeyID, box.KeyID())
	}

	pfx, err := box.Open(sc.PFX, label(a, "pfx"))
	if err != nil {
		return nil, fmt.Errorf("abrindo o certificado selado: %w", err)
	}
	pass, err := box.Open(sc.Password, label(a, "password"))
	if err != nil {
		return nil, fmt.Errorf("abrindo a senha selada: %w", err)
	}

	cert, err := dfe.LoadPFX(pfx, string(pass))
	if err != nil {
		return nil, fmt.Errorf("lendo o certificado guardado: %w", err)
	}
	if cert.CNPJ != a.CNPJ {
		return nil, &CNPJMismatchError{Cert: cert.CNPJ, Account: a.CNPJ}
	}
	return cert, nil
}

// OpenUsable reads the stored certificate of a and opens it with box, for
// a run that talks to SEFAZ at now. The error is ErrNoCertificate when a has
// none, ErrExpired when it is past its validity, or wraps ErrCannotOpen when
// it does not open; the stored certificate comes back with the last two, for
// the log. Any other error is the database's.
func OpenUsable(ctx context.Context, st *Store, box *crypt.Box, a Account, now time.Time) (*dfe.Certificate, StoredCert, error) {
	stored, err := st.Certificate(ctx, a.ID)
	if err != nil {
		return nil, StoredCert{}, err
	}
	if stored.Expired(now) {
		return nil, stored, ErrExpired
	}

	cert, err := OpenCertificate(a, stored, box)
	if err != nil {
		return nil, stored, fmt.Errorf("%w: %w", ErrCannotOpen, err)
	}
	return cert, stored, nil
}

// label names where a sealed value lives, so it opens only there.
func label(a Account, field string) string {
	return a.ID.String() + "/" + field
}
