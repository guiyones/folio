package emit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/danfe"
	"github.com/guiyones/folio/internal/platform/db"
	"github.com/jmoiron/sqlx"
)

// MaxPage bounds a page of After.
const MaxPage = 500

// MaxNumber is the last number of a série.
const MaxNumber = 999999999

// msgExhausted blocks the account whose série has no number left.
const msgExhausted = "numeração esgotada; troque a série com folio admin emitente"

// Status is where an issued note is in its life.
type Status string

// The situations of an issued note.
const (
	StatusQueued     Status = "na_fila"
	StatusSending    Status = "enviando"
	StatusChecking   Status = "verificando"
	StatusAuthorized Status = "autorizada"
	StatusRejected   Status = "rejeitada"
	StatusDenied     Status = "denegada"
	StatusCancelling Status = "cancelando"
	StatusCancelled  Status = "cancelada"
)

// NFe is a note an account asked folio to issue. Serie, Numero, CNF, Key
// and IssuedAt are set when the worker reserves the number; a rejected note
// keeps them as history. Stuck is about the emission; a cancellation that
// stopped shows in CancelStuck.
type NFe struct {
	ID          uuid.UUID
	AccountID   uuid.UUID
	IdemKey     string
	BodyHash    []byte
	Reference   string
	Request     dfe.NoteInput
	Status      Status
	Serie       *int
	Numero      *int64
	CNF         *int
	Key         string
	IssuedAt    *time.Time
	SignedXML   []byte
	ProcXML     []byte
	Recibo      string
	Protocol    string
	LastCStat   string
	LastMessage string
	TotalCents  int64
	Attempts    int
	ClaimSeq    int64
	NextTryAt   time.Time
	Stuck       bool
	Seq         int64
	CreatedAt   time.Time
	UpdatedAt   time.Time

	// CancelStuck says the cancellation asked for the note used all its
	// attempts and waits for an operator (Store.Retry). It is read from
	// the events, not stored on the note.
	CancelStuck bool
}

// DANFEMark returns the mark the DANFE of the note is drawn with, or
// ErrNoDANFE. Only an authorized note has a DANFE, and it keeps it, stamped,
// after being cancelled; while the cancellation is not registered
// (cancelando) the note is still valid at SEFAZ and the DANFE has no mark.
// A denied note has a nfeProc but no DANFE.
func (n NFe) DANFEMark() (danfe.Mark, error) {
	if len(n.ProcXML) == 0 {
		return danfe.NoMark, ErrNoDANFE
	}
	switch n.Status {
	case StatusAuthorized, StatusCancelling:
		return danfe.NoMark, nil
	case StatusCancelled:
		return danfe.Cancelled, nil
	}
	return danfe.NoMark, ErrNoDANFE
}

// Claimed is what the worker took: a note to send or, when Event is not
// nil, the event to send and NFe, its note. Emitter is as the claim read it
// under the lock.
type Claimed struct {
	NFe     NFe
	Emitter Emitter
	Event   *Event
}

// Numbering is what a Result does to the numbering of the account.
// AdvanceNumber moves next_number past the note's number (authorized or
// denied) when the note is of the emitter's série, and blocks the account
// when that was MaxNumber. Block drops the reservation (série, number, cNF, key, issued_at,
// signed XML, receipt and attempts), puts the note back in the queue and
// blocks the account's emission with BlockReason.
type Numbering int

// The effects of a Result on the numbering.
const (
	KeepNumber Numbering = iota
	AdvanceNumber
	Block
)

// Result is what the worker learned about a note. Status, CStat, Message,
// NextTryAt and Stuck always replace the stored ones (Status is ignored
// when the account is blocked). Empty Protocol, Recibo and XMLs keep the
// stored ones, except that a note going to verificando drops its receipt:
// it is asked by key from then on, and a 217 sends it again with a new lot.
//
// ClaimSeq is the note's claim_seq as the claim returned it. It fences the
// write: a worker that overran its lease does not overwrite the worker that
// claimed the note after it. Unlike the attempts, claim_seq only goes up, so
// a Retry or a Block in between does not let the late worker through.
type Result struct {
	Status      Status
	CStat       string
	Message     string
	Protocol    string
	Recibo      string
	SignedXML   []byte
	ProcXML     []byte
	NextTryAt   time.Time
	Stuck       bool
	Numbering   Numbering
	BlockReason string
	ClaimSeq    int64
}

// =============================================================================
// Every write to emit_nfes locks the account's emitters row first (lockNote
// or lockAccount), so the writes of one account, and the seq they take,
// commit in order and a client reading After never skips a change.

// Queue checks the note against the account's emitter and queues it under
// idemKey. Nothing invalid reaches the queue: the worker would only fail on
// it until the note got stuck. It returns ErrNoEmitter for an account with
// no emitter, a BlockedError for one whose emission stopped,
// ErrNoCertificate for one without a certificate in date, the dfe.Problems
// of a note SEFAZ would refuse, and ErrIdemConflict as Create does. The
// notes already in the queue of a blocked account stay there.
func (s *Store) Queue(ctx context.Context, accountID uuid.UUID, idemKey, reference string, n dfe.NoteInput, now time.Time) (NFe, error) {
	body, hash, err := encodeNote(n, reference)
	if err != nil {
		return NFe{}, fmt.Errorf("queue: %w", err)
	}

	// A request that comes again gets the answer of the first time, even
	// if the emitter changed since and the note would no longer pass.
	const q = `SELECT ` + nfeColumns + ` FROM emit_nfes WHERE account_id = $1 AND idem_key = $2`

	var row dbNFe
	err = s.db.GetContext(ctx, &row, q, accountID.String(), idemKey)
	switch {
	case err == nil:
		if !bytes.Equal(row.BodyHash, hash) {
			return NFe{}, fmt.Errorf("queue: %w", ErrIdemConflict)
		}
		nfe, err := row.toNFe()
		if err != nil {
			return NFe{}, fmt.Errorf("queue: %w", err)
		}
		return nfe, nil
	case !errors.Is(err, sql.ErrNoRows):
		return NFe{}, fmt.Errorf("queue: querying note of idem_key[%s]: %w", idemKey, db.Map(err))
	}

	e, err := s.Emitter(ctx, accountID)
	if err != nil {
		return NFe{}, fmt.Errorf("queue: %w", err)
	}
	if e.BlockedReason != "" {
		return NFe{}, fmt.Errorf("queue: %w", &BlockedError{Reason: e.BlockedReason})
	}

	const qc = `SELECT EXISTS (SELECT 1 FROM certificates WHERE account_id = $1 AND not_after > $2)`

	var certOK bool
	if err := s.db.GetContext(ctx, &certOK, qc, accountID.String(), now); err != nil {
		return NFe{}, fmt.Errorf("queue: querying the certificate: %w", db.Map(err))
	}
	if !certOK {
		return NFe{}, fmt.Errorf("queue: %w", ErrNoCertificate)
	}

	if problems := dfe.Validate(n, e.Data); problems != nil {
		return NFe{}, fmt.Errorf("queue: %w", problems)
	}
	_, totals, err := dfe.Compute(n)
	if err != nil {
		return NFe{}, fmt.Errorf("queue: %w", dfe.Problems{err.Error()})
	}

	nfe, _, err := s.create(ctx, accountID, idemKey, reference, body, hash, totals.NFCents, now)
	if err != nil {
		return NFe{}, fmt.Errorf("queue: %w", err)
	}
	return nfe, nil
}

// encodeNote returns the note as it is stored and the hash that tells one
// request under an idempotency key from another.
func encodeNote(n dfe.NoteInput, reference string) (body, hash []byte, err error) {
	body, err = json.Marshal(n)
	if err != nil {
		return nil, nil, fmt.Errorf("encoding note: %w", err)
	}
	sum := sha256.Sum256(append(bytes.Clone(body), reference...))
	return body, sum[:], nil
}

// Create queues a note for the account under idemKey. The same key with the
// same note and reference returns the stored note with created false; with
// anything different it returns ErrIdemConflict.
func (s *Store) Create(ctx context.Context, accountID uuid.UUID, idemKey, reference string, n dfe.NoteInput, totalCents int64, now time.Time) (NFe, bool, error) {
	body, hash, err := encodeNote(n, reference)
	if err != nil {
		return NFe{}, false, fmt.Errorf("create: %w", err)
	}
	nfe, created, err := s.create(ctx, accountID, idemKey, reference, body, hash, totalCents, now)
	if err != nil {
		return NFe{}, false, fmt.Errorf("create: %w", err)
	}
	return nfe, created, nil
}

// create inserts the encoded note, or finds the one already under idemKey.
func (s *Store) create(ctx context.Context, accountID uuid.UUID, idemKey, reference string, body, hash []byte, totalCents int64, now time.Time) (NFe, bool, error) {
	const qi = `
	INSERT INTO emit_nfes
		(id, account_id, idem_key, body_hash, reference, request, status, total_cents, next_try_at, seq, created_at, updated_at)
	VALUES
		($1, $2, $3, $4, $5, CAST($6 AS JSONB), 'na_fila', $7, $8, nextval('emit_seq'), $8, $8)
	ON CONFLICT (account_id, idem_key) DO NOTHING
	RETURNING ` + nfeColumns

	const qs = `SELECT ` + nfeColumns + ` FROM emit_nfes WHERE account_id = $1 AND idem_key = $2`

	var (
		row     dbNFe
		created bool
	)
	err := db.WithTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if err := lockAccount(ctx, tx, accountID); err != nil {
			return err
		}

		err := tx.GetContext(ctx, &row, qi, uuid.NewV7().String(), accountID.String(), idemKey, hash, reference,
			string(body), totalCents, now)
		switch {
		case err == nil:
			created = true
			return nil
		case !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("inserting note: %w", db.Map(err))
		}

		if err := tx.GetContext(ctx, &row, qs, accountID.String(), idemKey); err != nil {
			return fmt.Errorf("querying note of idem_key[%s]: %w", idemKey, db.Map(err))
		}
		if !bytes.Equal(row.BodyHash, hash) {
			return ErrIdemConflict
		}
		return nil
	})
	if err != nil {
		return NFe{}, false, err
	}

	nfe, err := row.toNFe()
	if err != nil {
		return NFe{}, false, err
	}
	return nfe, created, nil
}

// Claim takes the next thing to send: a note or an event (a cancellation).
// It locks the emitters row of an account that has something due, the one
// whose oldest due item has waited longest, so a busy account does not
// starve the others; accounts another transaction holds are skipped. Inside
// it:
//
//   - A note in enviando or verificando holds the account: it is taken
//     when due, and until then nothing is. A stuck one waits for Retry and
//     holds only the notes in the queue: the events go on, since the
//     deadline of a cancellation does not wait for an operator. A note
//     retried while an event of the account is in its lease (claimed,
//     attempts above 0 and next_try_at ahead, so maybe at SEFAZ) waits for
//     that event's answer, or for its lease to end.
//   - With none in the way, the events in the queue hold the notes of the
//     account, from the request until their final answer: a due event that is not
//     stuck is taken, and while any event waits, for its next try or stuck
//     for Retry, no note leaves the queue. So a cancellation and
//     a note of one account are never at SEFAZ together. Two cancellations
//     of different notes of the account can be: each is claimed on its
//     own, and they touch nothing in common.
//   - With neither, the oldest due note in the queue gets the next number
//     reserved (série, number, a random cNF, the key and issued_at now) and
//     becomes enviando.
//
// A blocked account sends no note, in the queue or in flight, since its
// numbering is in doubt; its cancellations go on, as they use no number.
// An account without a certificate in date sends no note either, in the
// queue or in flight, and their attempts wait for a new certificate; its
// cancellations go on, and record the certificate problem, as before.
//
// The attempts and claim_seq of what was taken go up, next_try_at moves to
// now + lease, and the claim commits before returning, so no transaction
// stays open while SEFAZ answers. The scan's pause does not stop the
// emission. found is false when there is nothing to send.
func (s *Store) Claim(ctx context.Context, now time.Time, lease time.Duration) (c Claimed, found bool, err error) {
	const ql = `
	SELECT e.account_id, e.data, e.serie, e.next_number, e.blocked_reason, e.updated_at, a.cnpj, a.uf, c.cert_ok
	FROM emitters e
	JOIN accounts a ON a.id = e.account_id
	CROSS JOIN LATERAL (
		SELECT EXISTS (
			SELECT 1 FROM certificates x WHERE x.account_id = e.account_id AND x.not_after > $1) AS cert_ok
	) c
	CROSS JOIN LATERAL (
		SELECT MIN(w.next_try_at) AS due FROM (
			SELECT n.next_try_at FROM emit_nfes n
			WHERE n.account_id = e.account_id AND n.next_try_at <= $1 AND e.blocked_reason = '' AND c.cert_ok AND (
				(n.status IN ('enviando', 'verificando') AND NOT n.stuck
					AND NOT EXISTS (
						SELECT 1 FROM emit_events v JOIN emit_nfes m ON m.id = v.nfe_id
						WHERE m.account_id = e.account_id AND v.status = 'na_fila' AND v.attempts > 0
							AND v.next_try_at > $1 AND NOT v.stuck))
				OR (n.status = 'na_fila'
					AND NOT EXISTS (
						SELECT 1 FROM emit_nfes m
						WHERE m.account_id = e.account_id AND m.status IN ('enviando', 'verificando'))
					AND NOT EXISTS (
						SELECT 1 FROM emit_events v JOIN emit_nfes m ON m.id = v.nfe_id
						WHERE m.account_id = e.account_id AND v.status = 'na_fila')))
			UNION ALL
			SELECT v.next_try_at FROM emit_events v
			JOIN emit_nfes n ON n.id = v.nfe_id
			WHERE n.account_id = e.account_id AND v.status = 'na_fila' AND v.next_try_at <= $1 AND NOT v.stuck
				AND NOT EXISTS (
					SELECT 1 FROM emit_nfes m
					WHERE m.account_id = e.account_id AND m.status IN ('enviando', 'verificando') AND NOT m.stuck)
		) w
	) d
	WHERE d.due IS NOT NULL
	ORDER BY d.due, e.account_id
	LIMIT 1
	FOR UPDATE OF e SKIP LOCKED`

	// The lock query read an older snapshot: under the lock, ask again.
	const qf = `
	SELECT id, next_try_at, stuck FROM emit_nfes
	WHERE account_id = $1 AND status IN ('enviando', 'verificando')
	ORDER BY created_at, id
	LIMIT 1`

	// An event of the account in its lease: a worker took it, and it may
	// be at SEFAZ.
	const qe = `
	SELECT EXISTS (
		SELECT 1 FROM emit_events v
		JOIN emit_nfes n ON n.id = v.nfe_id
		WHERE n.account_id = $1 AND v.status = 'na_fila' AND v.attempts > 0 AND v.next_try_at > $2 AND NOT v.stuck)`

	// The events in the queue of the account, the ones that can be taken
	// first: the first row says whether there is one to take or one to
	// wait for.
	const qv = `
	SELECT v.id, v.nfe_id, v.next_try_at, v.stuck FROM emit_events v
	JOIN emit_nfes n ON n.id = v.nfe_id
	WHERE n.account_id = $1 AND v.status = 'na_fila'
	ORDER BY v.stuck, v.next_try_at, v.created_at, v.id
	LIMIT 1`

	const qvt = `
	UPDATE emit_events SET
		attempts = attempts + 1, claim_seq = claim_seq + 1, next_try_at = $2, updated_at = $3
	WHERE id = $1
	RETURNING ` + eventColumns

	const qn = `SELECT ` + nfeColumns + ` FROM emit_nfes WHERE id = $1`

	const qq = `
	SELECT id FROM emit_nfes
	WHERE account_id = $1 AND status = 'na_fila' AND next_try_at <= $2
	ORDER BY created_at, id
	LIMIT 1`

	const qt = `
	UPDATE emit_nfes SET
		attempts = attempts + 1, claim_seq = claim_seq + 1, next_try_at = $2, seq = nextval('emit_seq'), updated_at = $3
	WHERE id = $1
	RETURNING ` + nfeColumns

	const qr = `
	UPDATE emit_nfes SET
		status = 'enviando', serie = $2, numero = $3, cnf = $4, key = $5, issued_at = $6,
		attempts = attempts + 1, claim_seq = claim_seq + 1, next_try_at = $7, seq = nextval('emit_seq'), updated_at = $6
	WHERE id = $1
	RETURNING ` + nfeColumns

	err = db.WithTx(ctx, s.db, func(tx *sqlx.Tx) error {
		var er struct {
			dbEmitter
			CNPJ   string `db:"cnpj"`
			UF     int    `db:"uf"`
			CertOK bool   `db:"cert_ok"`
		}
		if err := tx.GetContext(ctx, &er, ql, now); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return fmt.Errorf("locking an account with notes due: %w", db.Map(err))
		}
		emitter, err := er.toEmitter()
		if err != nil {
			return err
		}

		var row dbNFe
		var flying struct {
			ID        string    `db:"id"`
			NextTryAt time.Time `db:"next_try_at"`
			Stuck     bool      `db:"stuck"`
		}
		err = tx.GetContext(ctx, &flying, qf, er.AccountID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			flying.ID = ""
		case err != nil:
			return fmt.Errorf("querying the note in flight: %w", db.Map(err))
		}

		if flying.ID != "" && !flying.Stuck {
			// A note in doubt holds the account: it may have been
			// authorized, and then its number is used. In a blocked
			// account, or one without a certificate in date, it is not
			// taken either.
			if flying.NextTryAt.After(now) || emitter.BlockedReason != "" || !er.CertOK {
				return nil
			}
			var eventOut bool
			if err := tx.GetContext(ctx, &eventOut, qe, er.AccountID, now); err != nil {
				return fmt.Errorf("querying the events in lease: %w", db.Map(err))
			}
			if eventOut {
				return nil
			}
			if err := tx.GetContext(ctx, &row, qt, flying.ID, now.Add(lease), now); err != nil {
				return fmt.Errorf("taking note[%s]: %w", flying.ID, db.Map(err))
			}
			nfe, err := row.toNFe()
			if err != nil {
				return err
			}
			c, found = Claimed{NFe: nfe, Emitter: emitter}, true
			return nil
		}

		// No note in flight, or a stuck one, which waits for Retry and
		// holds the notes in the queue but not the events.
		var pending struct {
			ID        string    `db:"id"`
			NFeID     string    `db:"nfe_id"`
			NextTryAt time.Time `db:"next_try_at"`
			Stuck     bool      `db:"stuck"`
		}
		err = tx.GetContext(ctx, &pending, qv, er.AccountID)
		switch {
		case err == nil:
			if pending.Stuck || pending.NextTryAt.After(now) {
				return nil
			}
			var ev dbEvent
			if err := tx.GetContext(ctx, &ev, qvt, pending.ID, now.Add(lease), now); err != nil {
				return fmt.Errorf("taking event[%s]: %w", pending.ID, db.Map(err))
			}
			event, err := ev.toEvent()
			if err != nil {
				return err
			}
			if err := tx.GetContext(ctx, &row, qn, pending.NFeID); err != nil {
				return fmt.Errorf("querying note[%s] of event[%s]: %w", pending.NFeID, pending.ID, db.Map(err))
			}
			nfe, err := row.toNFe()
			if err != nil {
				return err
			}
			c, found = Claimed{NFe: nfe, Emitter: emitter, Event: &event}, true
			return nil
		case !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("querying the events in the queue: %w", db.Map(err))
		}

		if flying.ID != "" || emitter.BlockedReason != "" || !er.CertOK {
			return nil
		}

		var id string
		if err := tx.GetContext(ctx, &id, qq, er.AccountID, now); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return fmt.Errorf("querying the queue: %w", db.Map(err))
		}

		numero := int(emitter.NextNumber)
		cnf, err := dfe.RandomCNF(numero)
		if err != nil {
			return err
		}
		key, err := dfe.AccessKey(dfe.KeyParts{UF: er.UF, At: now, CNPJ: er.CNPJ, Serie: emitter.Serie, Numero: numero, CNF: cnf})
		if err != nil {
			return fmt.Errorf("key of note[%s]: %w", id, err)
		}
		if err := tx.GetContext(ctx, &row, qr, id, emitter.Serie, emitter.NextNumber, cnf, key, now, now.Add(lease)); err != nil {
			return fmt.Errorf("reserving number %d for note[%s]: %w", numero, id, db.Map(err))
		}

		nfe, err := row.toNFe()
		if err != nil {
			return err
		}
		c, found = Claimed{NFe: nfe, Emitter: emitter}, true
		return nil
	})
	if err != nil {
		return Claimed{}, false, fmt.Errorf("claim: %w", err)
	}
	return c, found, nil
}

// Record stores what the worker learned about the note id, with the
// account's emitters row locked, and gives the note a new seq. It returns
// ErrLost, and changes nothing, when the note's claim_seq is no longer
// r.ClaimSeq: another claim took the note since.
func (s *Store) Record(ctx context.Context, id uuid.UUID, r Result, now time.Time) error {
	if r.Numbering == Block && r.BlockReason == "" {
		return fmt.Errorf("record: note[%s]: %w: bloqueio sem motivo", id, ErrInvalid)
	}
	next := r.NextTryAt
	if next.IsZero() {
		next = now
	}

	const qu = `
	UPDATE emit_nfes SET
		status = $2, last_cstat = $3, last_message = $4,
		protocol = CASE WHEN CAST($5 AS TEXT) = '' THEN protocol ELSE $5 END,
		recibo = CASE WHEN CAST($2 AS TEXT) = 'verificando' THEN '' WHEN CAST($6 AS TEXT) = '' THEN recibo ELSE $6 END,
		signed_xml = COALESCE($7, signed_xml),
		proc_xml = COALESCE($8, proc_xml),
		next_try_at = $9, stuck = $11, seq = nextval('emit_seq'), updated_at = $10
	WHERE id = $1 AND claim_seq = $12
	RETURNING serie, numero`

	const qr = `
	UPDATE emit_nfes SET
		status = 'na_fila', serie = NULL, numero = NULL, cnf = NULL, key = NULL, issued_at = NULL,
		signed_xml = NULL, recibo = '', attempts = 0, stuck = false, last_cstat = $2, last_message = $3,
		next_try_at = $4, seq = nextval('emit_seq'), updated_at = $5
	WHERE id = $1 AND claim_seq = $6`

	// Only a note of the emitter's série moves its next number. The note
	// that used the last number of the série blocks the account: there is
	// no next number to reserve.
	const qa = `
	UPDATE emitters SET
		next_number = LEAST(GREATEST(next_number, $2 + 1), $3),
		blocked_reason = CASE WHEN $2 >= $3 THEN $4 ELSE blocked_reason END
	WHERE account_id = $1 AND serie = $5`
	const qb = `UPDATE emitters SET blocked_reason = $2 WHERE account_id = $1`

	err := db.WithTx(ctx, s.db, func(tx *sqlx.Tx) error {
		accountID, err := lockNote(ctx, tx, id)
		if err != nil {
			return err
		}

		if r.Numbering == Block {
			res, err := tx.ExecContext(ctx, qr, id.String(), r.CStat, r.Message, next, now, r.ClaimSeq)
			if err != nil {
				return fmt.Errorf("releasing the number: %w", db.Map(err))
			}
			if err := db.MustAffect(res, ErrLost); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, qb, accountID, r.BlockReason); err != nil {
				return fmt.Errorf("blocking the account: %w", db.Map(err))
			}
			return nil
		}

		var row struct {
			Serie  sql.NullInt32 `db:"serie"`
			Numero sql.NullInt64 `db:"numero"`
		}
		err = tx.GetContext(ctx, &row, qu, id.String(), string(r.Status), r.CStat, r.Message, r.Protocol, r.Recibo,
			r.SignedXML, r.ProcXML, next, now, r.Stuck, r.ClaimSeq)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return ErrLost
		case err != nil:
			return fmt.Errorf("updating note: %w", db.Map(err))
		}

		if r.Numbering == AdvanceNumber {
			if !row.Serie.Valid || !row.Numero.Valid {
				return fmt.Errorf("%w: a nota não tem número para avançar", ErrInvalid)
			}
			if _, err := tx.ExecContext(ctx, qa, accountID, row.Numero.Int64, MaxNumber, msgExhausted, row.Serie.Int32); err != nil {
				return fmt.Errorf("advancing the number: %w", db.Map(err))
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("record: note[%s]: %w", id, err)
	}
	return nil
}

// After returns up to limit notes of the account that changed after the
// cursor after, oldest change first.
func (s *Store) After(ctx context.Context, accountID uuid.UUID, after int64, limit int) ([]NFe, error) {
	limit = min(max(limit, 1), MaxPage)

	const q = `SELECT ` + nfeColumns + ` FROM emit_nfes
	WHERE account_id = $1 AND seq > $2
	ORDER BY seq
	LIMIT $3`

	var rows []dbNFe
	if err := s.db.SelectContext(ctx, &rows, q, accountID.String(), after, limit); err != nil {
		return nil, fmt.Errorf("after: %w", db.Map(err))
	}

	nfes := make([]NFe, 0, len(rows))
	for _, row := range rows {
		n, err := row.toNFe()
		if err != nil {
			return nil, fmt.Errorf("after: %w", err)
		}
		nfes = append(nfes, n)
	}
	return nfes, nil
}

// ForClient returns the note when its account is linked to clientID, and
// ErrNotFound otherwise.
func (s *Store) ForClient(ctx context.Context, clientID, id uuid.UUID) (NFe, error) {
	const q = `SELECT ` + nfeColumns + ` FROM emit_nfes
	WHERE id = $1 AND account_id IN (SELECT account_id FROM client_accounts WHERE client_id = $2)`

	var row dbNFe
	if err := s.db.GetContext(ctx, &row, q, id.String(), clientID.String()); err != nil {
		return NFe{}, fmt.Errorf("for client: %w", mapNoteErr(err))
	}
	n, err := row.toNFe()
	if err != nil {
		return NFe{}, fmt.Errorf("for client: %w", err)
	}
	return n, nil
}

// Retry gives a stuck note a fresh start: stuck false, attempts 0 and due
// at now. The same goes for the stuck event of the note, the cancellation
// that used all its attempts, and the note gets a new seq. With neither stuck nothing changes and it
// returns ErrNotStuck: zeroing the attempts of something in flight would
// hand it to a second worker.
func (s *Store) Retry(ctx context.Context, id uuid.UUID, now time.Time) error {
	const qn = `
	UPDATE emit_nfes SET
		stuck = false, attempts = 0, next_try_at = $2, seq = nextval('emit_seq'), updated_at = $2
	WHERE id = $1 AND stuck`

	// The note of the event gets a new seq, so the cursor shows that its
	// cancellation is back in the queue; the rows affected are the notes.
	const qe = `
	WITH ev AS (
		UPDATE emit_events SET
			stuck = false, attempts = 0, next_try_at = $2, updated_at = $2
		WHERE nfe_id = $1 AND status = 'na_fila' AND stuck
		RETURNING nfe_id)
	UPDATE emit_nfes SET
		seq = nextval('emit_seq'), updated_at = $2
	WHERE id IN (SELECT nfe_id FROM ev)`

	err := db.WithTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if _, err := lockNote(ctx, tx, id); err != nil {
			return err
		}
		note, err := tx.ExecContext(ctx, qn, id.String(), now)
		if err != nil {
			return fmt.Errorf("updating note: %w", db.Map(err))
		}
		event, err := tx.ExecContext(ctx, qe, id.String(), now)
		if err != nil {
			return fmt.Errorf("updating event: %w", db.Map(err))
		}
		// Unstuck notes plus notes whose event was unstuck.
		n, err := db.Affected(note, event)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotStuck
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("retry: note[%s]: %w", id, err)
	}
	return nil
}

// =============================================================================

// lockAccount locks the emitters row of the account, or returns
// ErrNoEmitter.
func lockAccount(ctx context.Context, tx *sqlx.Tx, accountID uuid.UUID) error {
	const q = `SELECT account_id FROM emitters WHERE account_id = $1 FOR UPDATE`

	var id string
	if err := tx.GetContext(ctx, &id, q, accountID.String()); err != nil {
		return fmt.Errorf("locking emitter: %w", mapErr(err))
	}
	return nil
}

// lockNote locks the emitters row of the note's account and returns the
// account id, or ErrNotFound when there is no such note.
func lockNote(ctx context.Context, tx *sqlx.Tx, id uuid.UUID) (string, error) {
	const q = `
	SELECT e.account_id FROM emitters e
	JOIN emit_nfes n ON n.account_id = e.account_id
	WHERE n.id = $1
	FOR UPDATE OF e`

	var accountID string
	if err := tx.GetContext(ctx, &accountID, q, id.String()); err != nil {
		return "", fmt.Errorf("locking the note's emitter: %w", mapNoteErr(err))
	}
	return accountID, nil
}

// mapNoteErr translates database errors about a note into the emit ones.
func mapNoteErr(err error) error {
	err = db.Map(err)
	if errors.Is(err, db.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

const nfeColumns = `id, account_id, idem_key, body_hash, reference, request, status, serie, numero, cnf,
	key, issued_at, signed_xml, proc_xml, recibo, protocol, last_cstat, last_message, total_cents,
	attempts, claim_seq, next_try_at, stuck, seq, created_at, updated_at,
	EXISTS (
		SELECT 1 FROM emit_events v
		WHERE v.nfe_id = emit_nfes.id AND v.status = 'na_fila' AND v.stuck) AS cancel_stuck`

type dbNFe struct {
	ID          string         `db:"id"`
	AccountID   string         `db:"account_id"`
	IdemKey     string         `db:"idem_key"`
	BodyHash    []byte         `db:"body_hash"`
	Reference   string         `db:"reference"`
	Request     []byte         `db:"request"`
	Status      string         `db:"status"`
	Serie       sql.NullInt32  `db:"serie"`
	Numero      sql.NullInt64  `db:"numero"`
	CNF         sql.NullInt32  `db:"cnf"`
	Key         sql.NullString `db:"key"`
	IssuedAt    sql.NullTime   `db:"issued_at"`
	SignedXML   []byte         `db:"signed_xml"`
	ProcXML     []byte         `db:"proc_xml"`
	Recibo      string         `db:"recibo"`
	Protocol    string         `db:"protocol"`
	LastCStat   string         `db:"last_cstat"`
	LastMessage string         `db:"last_message"`
	TotalCents  int64          `db:"total_cents"`
	Attempts    int            `db:"attempts"`
	ClaimSeq    int64          `db:"claim_seq"`
	NextTryAt   time.Time      `db:"next_try_at"`
	Stuck       bool           `db:"stuck"`
	Seq         int64          `db:"seq"`
	CreatedAt   time.Time      `db:"created_at"`
	UpdatedAt   time.Time      `db:"updated_at"`
	CancelStuck bool           `db:"cancel_stuck"`
}

func (row dbNFe) toNFe() (NFe, error) {
	id, err := uuid.Parse(row.ID)
	if err != nil {
		return NFe{}, fmt.Errorf("parsing note id %q: %w", row.ID, err)
	}
	accountID, err := uuid.Parse(row.AccountID)
	if err != nil {
		return NFe{}, fmt.Errorf("parsing account id %q: %w", row.AccountID, err)
	}

	n := NFe{
		ID:          id,
		AccountID:   accountID,
		IdemKey:     row.IdemKey,
		BodyHash:    row.BodyHash,
		Reference:   row.Reference,
		Status:      Status(row.Status),
		Key:         row.Key.String,
		SignedXML:   row.SignedXML,
		ProcXML:     row.ProcXML,
		Recibo:      row.Recibo,
		Protocol:    row.Protocol,
		LastCStat:   row.LastCStat,
		LastMessage: row.LastMessage,
		TotalCents:  row.TotalCents,
		Attempts:    row.Attempts,
		ClaimSeq:    row.ClaimSeq,
		NextTryAt:   row.NextTryAt,
		Stuck:       row.Stuck,
		Seq:         row.Seq,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
		CancelStuck: row.CancelStuck,
	}
	if err := json.Unmarshal(row.Request, &n.Request); err != nil {
		return NFe{}, fmt.Errorf("decoding the request of note[%s]: %w", row.ID, err)
	}
	if row.Serie.Valid {
		v := int(row.Serie.Int32)
		n.Serie = &v
	}
	if row.Numero.Valid {
		v := row.Numero.Int64
		n.Numero = &v
	}
	if row.CNF.Valid {
		v := int(row.CNF.Int32)
		n.CNF = &v
	}
	if row.IssuedAt.Valid {
		t := row.IssuedAt.Time
		n.IssuedAt = &t
	}
	return n, nil
}
