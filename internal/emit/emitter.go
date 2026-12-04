package emit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/platform/db"
	"github.com/jmoiron/sqlx"
)

// Emitter is what an account needs to issue notes: the company data, the
// série and the number of the next note. A non-empty BlockedReason stops
// the emission until an operator fixes the numbering. The row is also the
// lock of the account's emission.
type Emitter struct {
	AccountID     uuid.UUID
	Data          dfe.Emitter
	Serie         int
	NextNumber    int64
	BlockedReason string
	UpdatedAt     time.Time
}

// Store keeps the emitters in Postgres.
type Store struct {
	db *sqlx.DB
}

// NewStore returns a Store over db.
func NewStore(db *sqlx.DB) *Store {
	return &Store{db: db}
}

// PutEmitter stores d as the emitter of a, replacing the previous one and
// clearing any block. The CNPJ is always the account's, and the UF of the
// address must be the account's.
func (s *Store) PutEmitter(ctx context.Context, a account.Account, d dfe.Emitter, serie int, next int64, now time.Time) error {
	if code, ok := dfe.UFCode(d.Address.UF); !ok || code != a.UF {
		return fmt.Errorf("put emitter: %w: a UF %q não é a da conta (%d)", ErrInvalid, d.Address.UF, a.UF)
	}
	d.CNPJ = a.CNPJ

	data, err := json.Marshal(d)
	if err != nil {
		return fmt.Errorf("put emitter: encoding data: %w", err)
	}

	const q = `
	INSERT INTO emitters (account_id, data, serie, next_number, blocked_reason, updated_at)
	VALUES ($1, CAST($2 AS JSONB), $3, $4, '', $5)
	ON CONFLICT (account_id) DO UPDATE SET
		data = EXCLUDED.data,
		serie = EXCLUDED.serie,
		next_number = EXCLUDED.next_number,
		blocked_reason = '',
		updated_at = EXCLUDED.updated_at`

	if _, err := s.db.ExecContext(ctx, q, a.ID.String(), string(data), serie, next, now); err != nil {
		return fmt.Errorf("put emitter: %w", mapErr(err))
	}
	return nil
}

// Emitter returns the emitter of the account, or ErrNoEmitter.
func (s *Store) Emitter(ctx context.Context, accountID uuid.UUID) (Emitter, error) {
	const q = `
	SELECT account_id, data, serie, next_number, blocked_reason, updated_at
	FROM emitters WHERE account_id = $1`

	var row dbEmitter
	if err := s.db.GetContext(ctx, &row, q, accountID.String()); err != nil {
		return Emitter{}, fmt.Errorf("querying emitter: %w", mapErr(err))
	}

	e, err := row.toEmitter()
	if err != nil {
		return Emitter{}, fmt.Errorf("querying emitter: %w", err)
	}
	return e, nil
}

type dbEmitter struct {
	AccountID     string    `db:"account_id"`
	Data          []byte    `db:"data"`
	Serie         int       `db:"serie"`
	NextNumber    int64     `db:"next_number"`
	BlockedReason string    `db:"blocked_reason"`
	UpdatedAt     time.Time `db:"updated_at"`
}

func (row dbEmitter) toEmitter() (Emitter, error) {
	accountID, err := uuid.Parse(row.AccountID)
	if err != nil {
		return Emitter{}, fmt.Errorf("parsing account id %q: %w", row.AccountID, err)
	}

	e := Emitter{
		AccountID:     accountID,
		Serie:         row.Serie,
		NextNumber:    row.NextNumber,
		BlockedReason: row.BlockedReason,
		UpdatedAt:     row.UpdatedAt,
	}
	if err := json.Unmarshal(row.Data, &e.Data); err != nil {
		return Emitter{}, fmt.Errorf("decoding emitter data: %w", err)
	}
	return e, nil
}

// mapErr translates database errors into the emit ones.
func mapErr(err error) error {
	err = db.Map(err)
	if errors.Is(err, db.ErrNotFound) {
		return ErrNoEmitter
	}

	var fk *db.ForeignKeyError
	if errors.As(err, &fk) {
		return account.ErrNotFound
	}
	return err
}
