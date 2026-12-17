package emit_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/account/accounttest"
	"github.com/guiyones/folio/internal/emit"
	"github.com/guiyones/folio/internal/platform/db/dbtest"
)

// setupQueue gives a test an account with docs/exemplos/emitente.json on
// série 1 and next number 7, and the note of docs/exemplos/nota.json.
func setupQueue(t *testing.T) (fixture, dfe.NoteInput) {
	t.Helper()
	conn := dbtest.New(t)
	st := emit.NewStore(conn)
	a, client := newClientAccount(t, conn, "11222333000181")

	var e dfe.Emitter
	readJSON(t, "../../docs/exemplos/emitente.json", &e)
	if err := st.PutEmitter(context.Background(), a, e, 1, 7, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	var n dfe.NoteInput
	readJSON(t, "../../docs/exemplos/nota.json", &n)
	return fixture{db: conn, st: st, acc: a, client: client}, n
}

func (f fixture) count(t *testing.T) int {
	t.Helper()
	var count int
	if err := f.db.Get(&count, `SELECT COUNT(*) FROM emit_nfes WHERE account_id = $1`, f.acc.ID.String()); err != nil {
		t.Fatalf("count: %v", err)
	}
	return count
}

func TestQueue(t *testing.T) {
	t.Parallel()
	f, n := setupQueue(t)

	got, err := f.st.Queue(context.Background(), f.acc.ID, "pedido-1", "PED-0001", n, now)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if got.Status != emit.StatusQueued || got.Reference != "PED-0001" || got.TotalCents != 4825 || got.IdemKey != "pedido-1" {
		t.Errorf("queued = %+v", got)
	}
	if stored := f.get(t, got.ID); stored.Request.NatOp != n.NatOp {
		t.Errorf("stored natOp = %q, want %q", stored.Request.NatOp, n.NatOp)
	}
}

func TestQueueProblems(t *testing.T) {
	t.Parallel()
	f, n := setupQueue(t)
	n.Items[0].CSOSN = "101"

	_, err := f.st.Queue(context.Background(), f.acc.ID, "pedido-1", "", n, now)
	var problems dfe.Problems
	if !errors.As(err, &problems) || !slices.Contains(problems, "item 1: CSOSN 101 ainda não suportado") {
		t.Fatalf("err = %v, want the problems of the note", err)
	}
	if got := f.count(t); got != 0 {
		t.Errorf("an invalid note was queued: rows = %d", got)
	}
}

func TestQueueNoEmitter(t *testing.T) {
	t.Parallel()
	conn := dbtest.New(t)
	a := newAccount(t, conn)
	var n dfe.NoteInput
	readJSON(t, "../../docs/exemplos/nota.json", &n)

	_, err := emit.NewStore(conn).Queue(context.Background(), a.ID, "pedido-1", "", n, now)
	if !errors.Is(err, emit.ErrNoEmitter) {
		t.Errorf("err = %v, want ErrNoEmitter", err)
	}
}

// A repeated request gets the stored note even when the note would no
// longer pass: the emitter may have changed since, and the answer to the
// same request must not.
func TestQueueSameKeySkipsValidation(t *testing.T) {
	t.Parallel()
	f, n := setupQueue(t)
	ctx := context.Background()

	first, err := f.st.Queue(ctx, f.acc.ID, "pedido-1", "PED-0001", n, now)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}

	// An emitter no note passes with, as one stored before a rule that
	// PutEmitter now applies.
	if _, err := f.db.Exec(`UPDATE emitters SET data = jsonb_set(data, '{ie}', '""') WHERE account_id = $1`, f.acc.ID.String()); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	if _, err := f.st.Queue(ctx, f.acc.ID, "pedido-2", "", n, now); err == nil {
		t.Fatalf("Seeding error: a new note passed with the broken emitter")
	}

	again, err := f.st.Queue(ctx, f.acc.ID, "pedido-1", "PED-0001", n, now)
	if err != nil {
		t.Fatalf("same request again: %v", err)
	}
	if again.ID != first.ID {
		t.Errorf("again = %s, want %s", again.ID, first.ID)
	}

	n.NatOp = "DEVOLUCAO"
	if _, err := f.st.Queue(ctx, f.acc.ID, "pedido-1", "PED-0001", n, now); !errors.Is(err, emit.ErrIdemConflict) {
		t.Errorf("same key, other note: err = %v, want ErrIdemConflict", err)
	}
	if got := f.count(t); got != 1 {
		t.Errorf("rows = %d, want 1", got)
	}
}

// An account without a certificate in date gets no new note: the worker
// could not sign it. A request that comes again still gets its note.
func TestQueueNoValidCertificate(t *testing.T) {
	t.Parallel()
	f, n := setupQueue(t)
	ctx := context.Background()

	first, err := f.st.Queue(ctx, f.acc.ID, "pedido-1", "", n, now)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}

	accounttest.PutCert(t, f.db, f.acc.ID, now)
	if _, err := f.st.Queue(ctx, f.acc.ID, "pedido-2", "", n, now); !errors.Is(err, emit.ErrNoCertificate) {
		t.Errorf("expired: err = %v, want ErrNoCertificate", err)
	}
	if err := account.NewStore(f.db).DeleteCertificate(ctx, f.acc.ID); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	if _, err := f.st.Queue(ctx, f.acc.ID, "pedido-2", "", n, now); !errors.Is(err, emit.ErrNoCertificate) {
		t.Errorf("no certificate: err = %v, want ErrNoCertificate", err)
	}
	if again, err := f.st.Queue(ctx, f.acc.ID, "pedido-1", "", n, now); err != nil || again.ID != first.ID {
		t.Errorf("same request again = %v, %v; want note %s", again.ID, err, first.ID)
	}
	if got := f.count(t); got != 1 {
		t.Errorf("rows = %d, want 1", got)
	}
}

// A blocked account gets no new note, and the client reads why. A request
// that comes again still gets its note, and the notes in the queue stay.
func TestQueueBlocked(t *testing.T) {
	t.Parallel()
	f, n := setupQueue(t)
	ctx := context.Background()

	first, err := f.st.Queue(ctx, f.acc.ID, "pedido-1", "", n, now)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	const reason = "numeração esgotada; troque a série com folio admin emitente"
	if _, err := f.db.Exec(`UPDATE emitters SET blocked_reason = $2 WHERE account_id = $1`, f.acc.ID.String(), reason); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	_, err = f.st.Queue(ctx, f.acc.ID, "pedido-2", "", n, now)
	var blocked *emit.BlockedError
	if !errors.Is(err, emit.ErrBlocked) || !errors.As(err, &blocked) || blocked.Error() != "emissão parada: "+reason {
		t.Errorf("err = %v, want ErrBlocked with the reason", err)
	}
	if again, err := f.st.Queue(ctx, f.acc.ID, "pedido-1", "", n, now); err != nil || again.ID != first.ID {
		t.Errorf("same request again = %v, %v; want note %s", again.ID, err, first.ID)
	}
	if got := f.get(t, first.ID); got.Status != emit.StatusQueued {
		t.Errorf("queued note = %s, want na_fila", got.Status)
	}
	if got := f.count(t); got != 1 {
		t.Errorf("rows = %d, want 1", got)
	}
}
