// Package account manages the CNPJs folio queries at SEFAZ: the account
// itself, its scan state and its sealed A1 certificate.
package account

import (
	"errors"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
)

// Errors returned by the account store.
var (
	ErrNotFound      = errors.New("conta não encontrada")
	ErrDuplicate     = errors.New("já existe uma conta para este CNPJ neste ambiente")
	ErrUnknownClient = errors.New("cliente da API não encontrado")
	ErrNoCertificate = errors.New("a conta não tem certificado")
	ErrInvalid       = errors.New("conta inválida")
	ErrPaused        = errors.New("a conta está pausada")
	ErrTooSoon       = errors.New("a SEFAZ ainda não pode ser consultada de novo")
	ErrScanDisabled  = errors.New("a consulta da conta está desligada")
)

// Account is a CNPJ that folio queries in one SEFAZ environment. UltNSU is
// the last NSU already stored; NextScanAt is the earliest time the scan may
// call SEFAZ again. Notes issued before CienciaCutoff never get an automatic
// Ciência da Operação. An account with ScanEnabled false is never scanned
// (it only issues notes).
type Account struct {
	ID            uuid.UUID
	Name          string
	CNPJ          string
	UF            int
	Env           dfe.Env
	UltNSU        int64
	NextScanAt    time.Time
	LastScanAt    *time.Time
	LastCStat     string
	LastMessage   string
	Paused        bool
	ScanEnabled   bool
	AutoCiencia   bool
	CienciaCutoff time.Time
	CreatedAt     time.Time
}

// NewAccount is what is needed to register an account for an API client.
// StartNSU is where the scan starts; 0 brings everything SEFAZ still keeps.
// NoScan creates the account with the scan off (it only issues notes).
type NewAccount struct {
	Name     string
	CNPJ     string
	UF       int
	Env      dfe.Env
	StartNSU int64
	NoScan   bool
	ClientID uuid.UUID
}

// StoredCert is the certificate of an account. PFX and Password are sealed
// with the crypt.Box identified by KeyID.
type StoredCert struct {
	Holder     string
	CNPJ       string
	NotAfter   time.Time
	UploadedAt time.Time
	KeyID      string
	PFX        []byte
	Password   []byte
}

// CertWarn is how long before expiry a certificate counts as expiring soon:
// the scan warns in the log and the API shows expiring_soon.
const CertWarn = 30 * 24 * time.Hour

// Expired reports whether the certificate is no longer valid at now. The
// same rule, for SQL, is CertInDateSQL: keep the two together.
func (sc StoredCert) Expired(now time.Time) bool {
	return !sc.NotAfter.After(now)
}

// CertInDateSQL returns the SQL condition that the account whose id is in
// accountCol has a certificate in date at nowParam (a parameter, like
// "$1"): the rule of StoredCert.Expired, negated, for the queries of other
// packages.
func CertInDateSQL(accountCol, nowParam string) string {
	return `EXISTS (SELECT 1 FROM certificates cin WHERE cin.account_id = ` + accountCol + ` AND cin.not_after > ` + nowParam + `)`
}

// ExpiringSoon reports whether the certificate expires within CertWarn of
// now, or already has.
func (sc StoredCert) ExpiringSoon(now time.Time) bool {
	return sc.NotAfter.Sub(now) <= CertWarn
}
