package emit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/platform/db"
	"github.com/jmoiron/sqlx"
)

// EventStatus is where an event of an issued note is in its life.
type EventStatus string

// The situations of an event. Only na_fila is not final.
const (
	EventQueued     EventStatus = "na_fila"
	EventRegistered EventStatus = "homologado"
	EventRefused    EventStatus = "recusado"
)

// Event is something an account asked SEFAZ to register on an issued note.
// The only type so far is the cancellation (dfe.EventCancel). CStat and
// Message are the last answer of SEFAZ, or what folio is waiting for;
// Protocol and XML (the procEventoNFe) come with the registration. A Stuck
// event used all its attempts and waits for an operator (Store.Retry).
type Event struct {
	ID            uuid.UUID
	NFeID         uuid.UUID
	Type          string
	Justification string
	Status        EventStatus
	CStat         string
	Message       string
	Protocol      string
	XML           []byte
	Attempts      int
	ClaimSeq      int64
	NextTryAt     time.Time
	Stuck         bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// EventUpdate is what the worker learned about an event. Status, CStat,
// Message, NextTryAt and Stuck replace the stored ones; empty Protocol and XML
// keep them. EventRegistered makes the note cancelada, with CStat and
// Message as its last answer; EventRefused puts it back in autorizada, as
// it was; EventQueued leaves it in cancelando until the next try, or, with
// Stuck, until Store.Retry.
//
// ClaimSeq is the event's claim_seq as the claim returned it, and fences
// the write as Result.ClaimSeq does.
type EventUpdate struct {
	Status    EventStatus
	CStat     string
	Message   string
	Protocol  string
	XML       []byte
	NextTryAt time.Time
	Stuck     bool
	ClaimSeq  int64
}

// CleanJustification returns the reason of a cancellation without the
// spaces at its ends, or why SEFAZ would refuse it: ErrJustificationLength
// or ErrJustificationChars. The rule is dfe.CheckJustification, the one
// dfe.Client.Cancelar applies.
func CleanJustification(s string) (string, error) {
	s = strings.TrimSpace(s)
	err := dfe.CheckJustification(s)
	switch {
	case errors.Is(err, dfe.ErrJustificationLength):
		return "", ErrJustificationLength
	case errors.Is(err, dfe.ErrJustificationChars):
		return "", ErrJustificationChars
	case err != nil:
		return "", err
	}
	return s, nil
}

// RequestCancel asks for the cancellation of the note id: the note goes
// from autorizada to cancelando, with a new seq, and the event enters the
// queue with the justification cleaned by CleanJustification. For a note
// already in cancelando, with its cancellation in the queue, it changes
// nothing and returns the note: the request came again, and the first
// justification stays. It returns ErrNotCancellable for a note in any other
// situation, ErrNotFound when there is no such note, and the errors of
// CleanJustification.
func (s *Store) RequestCancel(ctx context.Context, id uuid.UUID, justification string, now time.Time) (NFe, error) {
	justification, err := CleanJustification(justification)
	if err != nil {
		return NFe{}, fmt.Errorf("request cancel: note[%s]: %w", id, err)
	}

	const qn = `
	UPDATE emit_nfes SET
		status = 'cancelando', seq = nextval('emit_seq'), updated_at = $2
	WHERE id = $1 AND status = 'autorizada'
	RETURNING ` + nfeColumns

	const qp = `
	SELECT ` + nfeColumns + ` FROM emit_nfes
	WHERE id = $1 AND status = 'cancelando' AND EXISTS (
		SELECT 1 FROM emit_events v
		WHERE v.nfe_id = emit_nfes.id AND v.type = $2 AND v.status = 'na_fila')`

	const qe = `
	INSERT INTO emit_events
		(id, nfe_id, type, justification, status, next_try_at, created_at, updated_at)
	VALUES
		($1, $2, $3, $4, 'na_fila', $5, $5, $5)`

	var row dbNFe
	err = db.WithTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if _, err := lockNote(ctx, tx, id); err != nil {
			return err
		}
		err := tx.GetContext(ctx, &row, qn, id.String(), now)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			// Not autorizada. If the cancellation is already in the
			// queue, this is the same request coming again.
			if err := tx.GetContext(ctx, &row, qp, id.String(), dfe.EventCancel); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return ErrNotCancellable
				}
				return fmt.Errorf("querying the note being cancelled: %w", db.Map(err))
			}
			return nil
		case err != nil:
			return fmt.Errorf("updating note: %w", db.Map(err))
		}
		if _, err := tx.ExecContext(ctx, qe, uuid.NewV7().String(), id.String(), dfe.EventCancel, justification, now); err != nil {
			return fmt.Errorf("inserting event: %w", db.Map(err))
		}
		return nil
	})
	if err != nil {
		return NFe{}, fmt.Errorf("request cancel: note[%s]: %w", id, err)
	}

	n, err := row.toNFe()
	if err != nil {
		return NFe{}, fmt.Errorf("request cancel: %w", err)
	}
	return n, nil
}

// Events returns the events of the note id, oldest first.
//
// An event in the queue that is not stuck, while a note of the account is
// in enviando or verificando and not stuck either, cannot be claimed (see
// Claim). Its Message then says which note it waits for, in place of the
// stored one, which is of an earlier reason or empty. Nothing is written:
// the message goes away with the note in flight.
func (s *Store) Events(ctx context.Context, id uuid.UUID) ([]Event, error) {
	const q = `SELECT ` + eventColumns + ` FROM emit_events WHERE nfe_id = $1 ORDER BY created_at, id`

	const qf = `
	SELECT COALESCE(m.serie, 0) AS serie, COALESCE(m.numero, 0) AS numero FROM emit_nfes m
	JOIN emit_nfes n ON n.account_id = m.account_id
	WHERE n.id = $1 AND m.status IN ('enviando', 'verificando') AND NOT m.stuck
	ORDER BY m.created_at, m.id
	LIMIT 1`

	var rows []dbEvent
	if err := s.db.SelectContext(ctx, &rows, q, id.String()); err != nil {
		return nil, fmt.Errorf("events: note[%s]: %w", id, db.Map(err))
	}

	events := make([]Event, 0, len(rows))
	held := false
	for _, row := range rows {
		e, err := row.toEvent()
		if err != nil {
			return nil, fmt.Errorf("events: %w", err)
		}
		held = held || (e.Status == EventQueued && !e.Stuck)
		events = append(events, e)
	}
	if !held {
		return events, nil
	}

	var flying struct {
		Serie  int   `db:"serie"`
		Numero int64 `db:"numero"`
	}
	switch err := s.db.GetContext(ctx, &flying, qf, id.String()); {
	case errors.Is(err, sql.ErrNoRows):
		return events, nil
	case err != nil:
		return nil, fmt.Errorf("events: note in flight of the account of note[%s]: %w", id, db.Map(err))
	}
	for i, e := range events {
		if e.Status == EventQueued && !e.Stuck {
			events[i].Message = fmt.Sprintf("aguardando a nota %d da série %d terminar", flying.Numero, flying.Serie)
		}
	}
	return events, nil
}

// RecordEvent stores what the worker learned about the event id and moves
// its note as EventUpdate says, with the account's emitters row locked. An
// event that got stuck gives its note a new seq, so who follows the cursor
// sees NFe.CancelStuck. It
// returns ErrLost, and changes nothing, when the event's claim_seq is no
// longer u.ClaimSeq or the event is already final.
func (s *Store) RecordEvent(ctx context.Context, id uuid.UUID, u EventUpdate, now time.Time) error {
	next := u.NextTryAt
	if next.IsZero() {
		next = now
	}

	const ql = `
	SELECT e.account_id FROM emitters e
	JOIN emit_nfes n ON n.account_id = e.account_id
	JOIN emit_events v ON v.nfe_id = n.id
	WHERE v.id = $1
	FOR UPDATE OF e`

	const qe = `
	UPDATE emit_events SET
		status = $2, cstat = $3, message = $4,
		protocol = CASE WHEN CAST($5 AS TEXT) = '' THEN protocol ELSE $5 END,
		xml = COALESCE($6, xml),
		next_try_at = $7, stuck = $10, updated_at = $8
	WHERE id = $1 AND claim_seq = $9 AND status = 'na_fila'
	RETURNING nfe_id`

	const qc = `
	UPDATE emit_nfes SET
		status = 'cancelada', last_cstat = $2, last_message = $3, seq = nextval('emit_seq'), updated_at = $4
	WHERE id = $1 AND status = 'cancelando'`

	const qa = `
	UPDATE emit_nfes SET
		status = 'autorizada', seq = nextval('emit_seq'), updated_at = $2
	WHERE id = $1 AND status = 'cancelando'`

	// The event stopped: the note stays as it is, with a new seq.
	const qs = `
	UPDATE emit_nfes SET
		seq = nextval('emit_seq'), updated_at = $2
	WHERE id = $1 AND status = 'cancelando'`

	err := db.WithTx(ctx, s.db, func(tx *sqlx.Tx) error {
		var accountID string
		if err := tx.GetContext(ctx, &accountID, ql, id.String()); err != nil {
			return fmt.Errorf("locking the event's emitter: %w", mapNoteErr(err))
		}

		var nfeID string
		err := tx.GetContext(ctx, &nfeID, qe, id.String(), string(u.Status), u.CStat, u.Message, u.Protocol, u.XML, next, now, u.ClaimSeq, u.Stuck)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return ErrLost
		case err != nil:
			return fmt.Errorf("updating event: %w", db.Map(err))
		}

		var res sql.Result
		switch u.Status {
		case EventRegistered:
			res, err = tx.ExecContext(ctx, qc, nfeID, u.CStat, u.Message, now)
		case EventRefused:
			res, err = tx.ExecContext(ctx, qa, nfeID, now)
		default:
			if !u.Stuck {
				return nil
			}
			res, err = tx.ExecContext(ctx, qs, nfeID, now)
		}
		if err != nil {
			return fmt.Errorf("updating note[%s]: %w", nfeID, db.Map(err))
		}
		// The note of an event in the queue is always in cancelando.
		return db.MustAffect(res, fmt.Errorf("%w: a nota %s do evento não está em cancelando", ErrInvalid, nfeID))
	})
	if err != nil {
		return fmt.Errorf("record event: event[%s]: %w", id, err)
	}
	return nil
}

// =============================================================================

const eventColumns = `id, nfe_id, type, justification, status, cstat, message, protocol, xml,
	attempts, claim_seq, next_try_at, stuck, created_at, updated_at`

type dbEvent struct {
	ID            string    `db:"id"`
	NFeID         string    `db:"nfe_id"`
	Type          string    `db:"type"`
	Justification string    `db:"justification"`
	Status        string    `db:"status"`
	CStat         string    `db:"cstat"`
	Message       string    `db:"message"`
	Protocol      string    `db:"protocol"`
	XML           []byte    `db:"xml"`
	Attempts      int       `db:"attempts"`
	ClaimSeq      int64     `db:"claim_seq"`
	NextTryAt     time.Time `db:"next_try_at"`
	Stuck         bool      `db:"stuck"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
}

func (row dbEvent) toEvent() (Event, error) {
	id, err := uuid.Parse(row.ID)
	if err != nil {
		return Event{}, fmt.Errorf("parsing event id %q: %w", row.ID, err)
	}
	nfeID, err := uuid.Parse(row.NFeID)
	if err != nil {
		return Event{}, fmt.Errorf("parsing note id %q: %w", row.NFeID, err)
	}
	return Event{
		ID:            id,
		NFeID:         nfeID,
		Type:          row.Type,
		Justification: row.Justification,
		Status:        EventStatus(row.Status),
		CStat:         row.CStat,
		Message:       row.Message,
		Protocol:      row.Protocol,
		XML:           row.XML,
		Attempts:      row.Attempts,
		ClaimSeq:      row.ClaimSeq,
		NextTryAt:     row.NextTryAt,
		Stuck:         row.Stuck,
		CreatedAt:     row.CreatedAt,
		UpdatedAt:     row.UpdatedAt,
	}, nil
}
