// Package accounttest seeds what the tests of other packages need from an
// account without going through the upload of a real certificate.
package accounttest

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/platform/db"
	"github.com/jmoiron/sqlx"
)

// PutCert stores a certificate row for the account that expires at
// notAfter, with a PFX that does not open: enough for whatever only looks
// at whether there is one in date (the API, Queue and Claim).
func PutCert(t *testing.T, conn *sqlx.DB, accountID uuid.UUID, notAfter time.Time) {
	t.Helper()
	ctx := context.Background()
	st := account.NewStore(conn)

	a, err := st.ByID(ctx, accountID)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	err = st.PutCertificate(ctx, accountID, account.StoredCert{
		Holder: a.Name, CNPJ: a.CNPJ, NotAfter: notAfter, UploadedAt: notAfter.AddDate(-1, 0, 0),
		KeyID: "k1", PFX: []byte{1}, Password: []byte{1},
	})
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
}

// SetScanEnabled turns the scan of the account on or off with
// account.SetScanEnabledTx, in a transaction of its own.
func SetScanEnabled(t *testing.T, conn *sqlx.DB, id uuid.UUID, on bool) {
	t.Helper()
	err := db.WithTx(context.Background(), conn, func(tx *sqlx.Tx) error {
		return account.SetScanEnabledTx(context.Background(), tx, id, on)
	})
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
}
