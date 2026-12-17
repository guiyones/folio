package emit

import (
	"context"
	"database/sql"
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
// address must be the account's. A série of 890 to 999, or data dfe refuses
// for every note (dfe.ValidateEmitter), returns ErrInvalid with the reason:
// every note of the account would fail to build.
//
// The série and the next number of an existing emitter only change when the
// numbering is at rest: with a note in enviando or verificando it returns a
// NoteInFlightError, and with a next number folio already used in the série
// a NumberUsedError. The check and the write share one transaction with the
// emitters row locked, so no Claim reserves a number in between.
func (s *Store) PutEmitter(ctx context.Context, a account.Account, d dfe.Emitter, serie int, next int64, now time.Time) error {
	return s.putEmitter(ctx, a, d, serie, next, nil, now)
}

// PutEmitterAndScan is PutEmitter that also turns the scan of the account
// on or off, in the same transaction: a refused emitter leaves the flag as
// it was.
func (s *Store) PutEmitterAndScan(ctx context.Context, a account.Account, d dfe.Emitter, serie int, next int64, scan bool, now time.Time) error {
	return s.putEmitter(ctx, a, d, serie, next, &scan, now)
}

// putEmitter writes the emitter and, when scan is not nil, the scan flag.
func (s *Store) putEmitter(ctx context.Context, a account.Account, d dfe.Emitter, serie int, next int64, scan *bool, now time.Time) error {
	if code, ok := dfe.UFCode(d.Address.UF); !ok || code != a.UF {
		return fmt.Errorf("put emitter: %w: a UF %q não é a da conta (%d)", ErrInvalid, d.Address.UF, a.UF)
	}
	if err := dfe.CheckSerie(serie); err != nil {
		return fmt.Errorf("put emitter: %w: %w", ErrInvalid, err)
	}
	if p := dfe.ValidateEmitter(d); p != nil {
		return fmt.Errorf("put emitter: %w: %w", ErrInvalid, p)
	}
	d.CNPJ = a.CNPJ

	data, err := json.Marshal(d)
	if err != nil {
		return fmt.Errorf("put emitter: encoding data: %w", err)
	}

	const ql = `SELECT serie, next_number FROM emitters WHERE account_id = $1 FOR UPDATE`

	const qu = `
	INSERT INTO emitters (account_id, data, serie, next_number, blocked_reason, updated_at)
	VALUES ($1, CAST($2 AS JSONB), $3, $4, '', $5)
	ON CONFLICT (account_id) DO UPDATE SET
		data = EXCLUDED.data,
		serie = EXCLUDED.serie,
		next_number = EXCLUDED.next_number,
		blocked_reason = '',
		updated_at = EXCLUDED.updated_at`

	err = db.WithTx(ctx, s.db, func(tx *sqlx.Tx) error {
		var cur struct {
			Serie      int   `db:"serie"`
			NextNumber int64 `db:"next_number"`
		}
		err := tx.GetContext(ctx, &cur, ql, a.ID.String())
		switch {
		case errors.Is(err, sql.ErrNoRows):
			// The first emitter of the account: it has no notes yet.
		case err != nil:
			return fmt.Errorf("locking emitter: %w", db.Map(err))
		case cur.Serie != serie || cur.NextNumber != next:
			if err := numberingAtRest(ctx, tx, a.ID, serie, next); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx, qu, a.ID.String(), string(data), serie, next, now); err != nil {
			return mapErr(err)
		}
		if scan != nil {
			return account.SetScanEnabledTx(ctx, tx, a.ID, *scan)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("put emitter: %w", err)
	}
	return nil
}

// numberingAtRest reports why the account's numbering cannot move to serie
// and next now. The caller holds the lock of the emitters row.
func numberingAtRest(ctx context.Context, tx *sqlx.Tx, accountID uuid.UUID, serie int, next int64) error {
	const qf = `
	SELECT serie, numero FROM emit_nfes
	WHERE account_id = $1 AND status IN ('enviando', 'verificando')
	ORDER BY created_at, id
	LIMIT 1`

	// The same notes as the index emit_nfes_number_used.
	const qm = `
	SELECT MAX(numero) FROM emit_nfes
	WHERE account_id = $1 AND serie = $2 AND status IN ('autorizada', 'denegada', 'cancelando', 'cancelada')`

	var flying struct {
		Serie  int   `db:"serie"`
		Numero int64 `db:"numero"`
	}
	err := tx.GetContext(ctx, &flying, qf, accountID.String())
	switch {
	case err == nil:
		return &NoteInFlightError{Serie: flying.Serie, Numero: flying.Numero}
	case !errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("querying the note in flight: %w", db.Map(err))
	}

	var used sql.NullInt64
	if err := tx.GetContext(ctx, &used, qm, accountID.String(), serie); err != nil {
		return fmt.Errorf("querying the numbers used in série %d: %w", serie, db.Map(err))
	}
	if used.Valid && next <= used.Int64 {
		return &NumberUsedError{Serie: serie, Numero: used.Int64}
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
