package emit_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/emit"
	"github.com/guiyones/folio/internal/platform/db/dbtest"
	"github.com/jmoiron/sqlx"
)

const lease = 2 * time.Minute

type fixture struct {
	db     *sqlx.DB
	st     *emit.Store
	acc    account.Account
	client uuid.UUID
}

// setup gives a test its own database with an account whose emitter is on
// série 1 and next number 7.
func setup(t *testing.T) fixture {
	t.Helper()
	db := dbtest.New(t)
	st := emit.NewStore(db)
	a, client := newClientAccount(t, db, "11222333000181")
	if err := st.PutEmitter(context.Background(), a, emitter(), 1, 7, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	return fixture{db: db, st: st, acc: a, client: client}
}

func noteInput(nat string) dfe.NoteInput {
	qty, _ := dfe.ParseDecimal("1", 4)    // fixed valid literal
	price, _ := dfe.ParseDecimal("10", 4) // fixed valid literal
	return dfe.NoteInput{
		NatOp: nat,
		Items: []dfe.Item{{Code: "1", Description: "Pão", NCM: "19059090", CFOP: "5102", Unit: "UN", Qty: qty, UnitPrice: price}},
	}
}

func (f fixture) create(t *testing.T, idem string, at time.Time) emit.NFe {
	t.Helper()
	n, created, err := f.st.Create(context.Background(), f.acc.ID, idem, "", noteInput("VENDA"), 1000, at)
	if err != nil || !created {
		t.Fatalf("Seeding error: create %s: created %v, %v", idem, created, err)
	}
	return n
}

func (f fixture) claim(t *testing.T, at time.Time) emit.Claimed {
	t.Helper()
	c, ok, err := f.st.Claim(context.Background(), at, lease)
	if err != nil || !ok {
		t.Fatalf("claim: ok %v, %v", ok, err)
	}
	return c
}

func (f fixture) get(t *testing.T, id uuid.UUID) emit.NFe {
	t.Helper()
	n, err := f.st.ForClient(context.Background(), f.client, id)
	if err != nil {
		t.Fatalf("for client: %v", err)
	}
	return n
}

func (f fixture) emitter(t *testing.T) emit.Emitter {
	t.Helper()
	e, err := f.st.Emitter(context.Background(), f.acc.ID)
	if err != nil {
		t.Fatalf("emitter: %v", err)
	}
	return e
}

// =============================================================================

func TestCreateIdempotent(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first := f.create(t, "pedido-1", now)

	again, created, err := f.st.Create(context.Background(), f.acc.ID, "pedido-1", "", noteInput("VENDA"), 1000, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("create again: %v", err)
	}
	if created || again.ID != first.ID {
		t.Errorf("again = %s created %v, want %s and false", again.ID, created, first.ID)
	}
	if first.Status != emit.StatusQueued || first.Request.NatOp != "VENDA" || first.TotalCents != 1000 {
		t.Errorf("created note = %+v", first)
	}
}

func TestCreateIdemConflict(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.create(t, "pedido-1", now)

	_, _, err := f.st.Create(context.Background(), f.acc.ID, "pedido-1", "", noteInput("DEVOLUCAO"), 1000, now)
	if !errors.Is(err, emit.ErrIdemConflict) {
		t.Errorf("other body: err = %v, want ErrIdemConflict", err)
	}
	_, _, err = f.st.Create(context.Background(), f.acc.ID, "pedido-1", "ref-2", noteInput("VENDA"), 1000, now)
	if !errors.Is(err, emit.ErrIdemConflict) {
		t.Errorf("other reference: err = %v, want ErrIdemConflict", err)
	}
}

func TestClaimReservesNumber(t *testing.T) {
	t.Parallel()
	f := setup(t)
	n := f.create(t, "pedido-1", now)

	c := f.claim(t, now)
	got := c.NFe
	if got.ID != n.ID || got.Status != emit.StatusSending {
		t.Fatalf("claimed = %s %s, want %s enviando", got.ID, got.Status, n.ID)
	}
	if got.Numero == nil || *got.Numero != 7 || got.Serie == nil || *got.Serie != 1 {
		t.Errorf("serie/numero = %v/%v, want 1/7", got.Serie, got.Numero)
	}
	if len(got.Key) != 44 || got.CNF == nil || got.IssuedAt == nil || !got.IssuedAt.Equal(now) {
		t.Errorf("key %q cnf %v issued_at %v", got.Key, got.CNF, got.IssuedAt)
	}
	if got.Attempts != 1 || !got.NextTryAt.Equal(now.Add(lease)) {
		t.Errorf("attempts %d next_try_at %v", got.Attempts, got.NextTryAt)
	}
	if c.NFe.AccountID != f.acc.ID || c.Emitter.AccountID != f.acc.ID || c.Emitter.NextNumber != 7 {
		t.Errorf("claimed account %s emitter %+v", c.NFe.AccountID, c.Emitter)
	}
	if e := f.emitter(t); e.NextNumber != 7 {
		t.Errorf("next_number = %d, want 7 until authorized", e.NextNumber)
	}
	if stored := f.get(t, n.ID); stored.Key != got.Key || stored.Seq != got.Seq {
		t.Errorf("stored = %q seq %d, claimed %q seq %d", stored.Key, stored.Seq, got.Key, got.Seq)
	}
}

func TestClaimOneAtATime(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first := f.create(t, "pedido-1", now)
	f.create(t, "pedido-2", now)

	f.claim(t, now)
	if _, ok, err := f.st.Claim(context.Background(), now.Add(time.Second), lease); err != nil || ok {
		t.Errorf("claim within the lease: ok %v, %v; want nothing", ok, err)
	}

	again := f.claim(t, now.Add(lease+time.Second))
	if again.NFe.ID != first.ID {
		t.Errorf("second claim = %s, want the first note %s", again.NFe.ID, first.ID)
	}
	if again.NFe.Attempts != 2 || *again.NFe.Numero != 7 {
		t.Errorf("attempts %d numero %d, want 2 and 7", again.NFe.Attempts, *again.NFe.Numero)
	}
}

func TestClaimConcurrent(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.create(t, "pedido-1", now)

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		found int
		errs  []error
	)
	for range 2 {
		wg.Go(func() {
			_, ok, err := f.st.Claim(context.Background(), now, lease)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
			}
			if ok {
				found++
			}
		})
	}
	wg.Wait()

	if len(errs) > 0 || found != 1 {
		t.Errorf("found %d, errors %v; want exactly one claim", found, errs)
	}
}

func TestRecordAuthorizedAdvances(t *testing.T) {
	t.Parallel()
	f := setup(t)
	c := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)

	r := emit.Result{
		Status: emit.StatusAuthorized, CStat: "100", Message: "Autorizado o uso da NF-e",
		Protocol: "141260000000001", ProcXML: []byte("<nfeProc/>"),
		NextTryAt: now, Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq,
	}
	if _, err := f.st.Record(context.Background(), c.NFe.ID, r, now.Add(time.Second)); err != nil {
		t.Fatalf("record: %v", err)
	}

	if e := f.emitter(t); e.NextNumber != 8 {
		t.Errorf("next_number = %d, want 8", e.NextNumber)
	}
	got := f.get(t, c.NFe.ID)
	if got.Status != emit.StatusAuthorized || got.Protocol != r.Protocol || string(got.ProcXML) != "<nfeProc/>" ||
		got.LastCStat != "100" || got.Key != c.NFe.Key || got.Seq <= c.NFe.Seq {
		t.Errorf("recorded = %+v", got)
	}
}

func TestRecordRejectedKeepsNumber(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.create(t, "pedido-1", now)
	f.create(t, "pedido-2", now)
	first := f.claim(t, now)

	r := emit.Result{Status: emit.StatusRejected, CStat: "225", Message: "Falha no Schema XML", NextTryAt: now, ClaimSeq: first.NFe.ClaimSeq}
	if _, err := f.st.Record(context.Background(), first.NFe.ID, r, now); err != nil {
		t.Fatalf("record: %v", err)
	}

	next := f.claim(t, now)
	if next.NFe.ID == first.NFe.ID || *next.NFe.Numero != 7 || next.NFe.Key == first.NFe.Key {
		t.Errorf("next = %s numero %d key %s; want the other note, 7 and a new key (first %s)",
			next.NFe.ID, *next.NFe.Numero, next.NFe.Key, first.NFe.Key)
	}
	old := f.get(t, first.NFe.ID)
	if old.Status != emit.StatusRejected || old.Numero == nil || *old.Numero != 7 || old.Key != first.NFe.Key {
		t.Errorf("rejected note lost its history: %+v", old)
	}
	if e := f.emitter(t); e.NextNumber != 7 {
		t.Errorf("next_number = %d, want 7", e.NextNumber)
	}
}

func TestRecordBlock(t *testing.T) {
	t.Parallel()
	f := setup(t)
	c := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)

	r := emit.Result{
		CStat: "539", Message: "Duplicidade de NF-e com diferença na Chave de Acesso",
		NextTryAt: now, Numbering: emit.Block, BlockReason: "número 7 já usado com outra chave", ClaimSeq: c.NFe.ClaimSeq,
	}
	if _, err := f.st.Record(context.Background(), c.NFe.ID, r, now); err != nil {
		t.Fatalf("record: %v", err)
	}

	if e := f.emitter(t); e.BlockedReason != r.BlockReason || e.NextNumber != 7 {
		t.Errorf("emitter = %+v, want blocked and next 7", e)
	}
	got := f.get(t, c.NFe.ID)
	if got.Status != emit.StatusQueued || got.Numero != nil || got.Serie != nil || got.CNF != nil ||
		got.Key != "" || got.IssuedAt != nil || got.SignedXML != nil || got.LastCStat != "539" {
		t.Errorf("note after block = %+v, want back in the queue without a number", got)
	}
	if _, ok, err := f.st.Claim(context.Background(), now.Add(time.Hour), lease); err != nil || ok {
		t.Errorf("claim of a blocked account: ok %v, %v", ok, err)
	}
}

func TestAfterCursor(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	n := f.create(t, "pedido-1", now)

	page, err := f.st.After(ctx, f.acc.ID, 0, 10)
	if err != nil || len(page) != 1 || page[0].ID != n.ID {
		t.Fatalf("after 0 = %v, %v", page, err)
	}
	cursor := page[0].Seq

	c := f.claim(t, now)
	page, err = f.st.After(ctx, f.acc.ID, cursor, 10)
	if err != nil || len(page) != 1 || page[0].Seq != c.NFe.Seq || page[0].Status != emit.StatusSending {
		t.Fatalf("after the claim = %v, %v", page, err)
	}
	cursor = page[0].Seq

	r := emit.Result{Status: emit.StatusAuthorized, CStat: "100", NextTryAt: now, Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
	if _, err := f.st.Record(ctx, n.ID, r, now); err != nil {
		t.Fatalf("record: %v", err)
	}
	page, err = f.st.After(ctx, f.acc.ID, cursor, 10)
	if err != nil || len(page) != 1 || page[0].Seq <= cursor || page[0].Status != emit.StatusAuthorized {
		t.Fatalf("after the record = %v, %v", page, err)
	}

	empty, err := f.st.After(ctx, f.acc.ID, page[0].Seq, 10)
	if err != nil || len(empty) != 0 {
		t.Errorf("after the last = %d, %v", len(empty), err)
	}
	other, err := f.st.After(ctx, uuid.NewV7(), 0, 10)
	if err != nil || len(other) != 0 {
		t.Errorf("other account = %d, %v", len(other), err)
	}
}

func TestForClientOther(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	n := f.create(t, "pedido-1", now)

	other, otherClient := newClientAccount(t, f.db, "11444777000161")
	if err := f.st.PutEmitter(ctx, other, emitter(), 1, 1, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	theirs, _, err := f.st.Create(ctx, other.ID, "pedido-1", "", noteInput("VENDA"), 1000, now)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	if _, err := f.st.ForClient(ctx, f.client, theirs.ID); !errors.Is(err, emit.ErrNotFound) {
		t.Errorf("other account's note: err = %v, want ErrNotFound", err)
	}
	if _, err := f.st.ForClient(ctx, otherClient, n.ID); !errors.Is(err, emit.ErrNotFound) {
		t.Errorf("other client: err = %v, want ErrNotFound", err)
	}
	if got, err := f.st.ForClient(ctx, f.client, n.ID); err != nil || got.ID != n.ID {
		t.Errorf("own note = %+v, %v", got, err)
	}
}

func TestClaimIgnoresPaused(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	accounts := account.NewStore(f.db)
	if err := accounts.SetPaused(ctx, f.acc.ID, true); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	if _, err := f.db.ExecContext(ctx, `UPDATE accounts SET scan_enabled = false WHERE id = $1`, f.acc.ID.String()); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	n := f.create(t, "pedido-1", now)

	if c := f.claim(t, now); c.NFe.ID != n.ID {
		t.Errorf("claimed %s, want %s", c.NFe.ID, n.ID)
	}
}

func TestRetryClearsStuck(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	c := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
	if _, err := f.db.Exec(`UPDATE emit_nfes SET stuck = true, attempts = 10 WHERE id = $1`, c.NFe.ID.String()); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	later := now.Add(time.Hour)
	if err := f.st.Retry(ctx, c.NFe.ID, later); err != nil {
		t.Fatalf("retry: %v", err)
	}
	got := f.get(t, c.NFe.ID)
	if got.Stuck || got.Attempts != 0 || !got.NextTryAt.Equal(later) || got.Seq <= c.NFe.Seq {
		t.Errorf("after retry = %+v", got)
	}
	if err := f.st.Retry(ctx, uuid.NewV7(), later); !errors.Is(err, emit.ErrNotFound) {
		t.Errorf("unknown note: err = %v, want ErrNotFound", err)
	}
}

// TestClaimStuckHoldsAccount: a stuck note in enviando is still in doubt
// (it may have been authorized), so the account sends nothing else until
// an operator retries it; other accounts go on.
func TestClaimStuckHoldsAccount(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	f.create(t, "pedido-1", now)
	f.create(t, "pedido-2", now)
	first := f.claim(t, now)

	r := emit.Result{Status: emit.StatusSending, Message: "SEFAZ fora do ar", NextTryAt: now, Stuck: true, ClaimSeq: first.NFe.ClaimSeq}
	if _, err := f.st.Record(ctx, first.NFe.ID, r, now); err != nil {
		t.Fatalf("record: %v", err)
	}
	if got := f.get(t, first.NFe.ID); !got.Stuck {
		t.Fatalf("note not stuck after Record: %+v", got)
	}

	other, _ := newClientAccount(t, f.db, "11444777000161")
	if err := f.st.PutEmitter(ctx, other, emitter(), 1, 1, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	theirs, _, err := f.st.Create(ctx, other.ID, "pedido-1", "", noteInput("VENDA"), 1000, now)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	later := now.Add(time.Hour)
	if c := f.claim(t, later); c.NFe.ID != theirs.ID {
		t.Errorf("claimed %s, want the other account's note %s", c.NFe.ID, theirs.ID)
	}
	if c, ok, err := f.st.Claim(ctx, later, lease); err != nil || ok {
		t.Errorf("claim with the stuck note: got %s ok %v, %v; want nothing", c.NFe.ID, ok, err)
	}

	if err := f.st.Retry(ctx, first.NFe.ID, later); err != nil {
		t.Fatalf("retry: %v", err)
	}
	again := f.claim(t, later)
	if again.NFe.ID != first.NFe.ID || *again.NFe.Numero != *first.NFe.Numero || again.NFe.Key != first.NFe.Key {
		t.Errorf("after retry = %s numero %d key %s; want %s %d %s", again.NFe.ID, *again.NFe.Numero, again.NFe.Key,
			first.NFe.ID, *first.NFe.Numero, first.NFe.Key)
	}
}

// TestClaimFairBetweenAccounts: Claim takes the account with the oldest due
// note, so a busy account does not starve the others. The notes are queued
// B1, A1, B2, A2, but account A's emitter row comes first in the table.
func TestClaimFairBetweenAccounts(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	other, _ := newClientAccount(t, f.db, "11444777000161")
	if err := f.st.PutEmitter(ctx, other, emitter(), 1, 1, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	var want []uuid.UUID
	for i, acc := range []uuid.UUID{other.ID, f.acc.ID, other.ID, f.acc.ID} {
		n, _, err := f.st.Create(ctx, acc, "pedido-"+string(rune('1'+i)), "", noteInput("VENDA"), 1000, now.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatalf("Seeding error: %s", err)
		}
		want = append(want, n.ID)
	}

	at := now.Add(time.Minute)
	for i, id := range want {
		c := f.claim(t, at)
		if c.NFe.ID != id {
			t.Fatalf("claim %d = %s (account %s), want %s", i, c.NFe.ID, c.NFe.AccountID, id)
		}
		r := emit.Result{Status: emit.StatusAuthorized, CStat: "100", NextTryAt: at, Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
		if _, err := f.st.Record(ctx, id, r, at); err != nil {
			t.Fatalf("record: %v", err)
		}
	}
}

// TestRecordFence: a worker that overran its lease must not overwrite what
// the worker that claimed the note after it recorded. The late Record gets
// ErrLost, for a plain update and for a release alike, and the row keeps the
// winner's state.
func TestRecordFence(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	late := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
	later := now.Add(lease + time.Second)
	winner := f.claim(t, later)
	if winner.NFe.ID != late.NFe.ID || winner.NFe.Attempts != late.NFe.Attempts+1 {
		t.Fatalf("second claim = %s attempts %d, want %s attempts %d", winner.NFe.ID, winner.NFe.Attempts, late.NFe.ID, late.NFe.Attempts+1)
	}

	won := emit.Result{
		Status: emit.StatusAuthorized, CStat: "100", Protocol: "141260000000001", ProcXML: []byte("<nfeProc/>"),
		NextTryAt: later, Numbering: emit.AdvanceNumber, ClaimSeq: winner.NFe.ClaimSeq,
	}
	if _, err := f.st.Record(ctx, winner.NFe.ID, won, later); err != nil {
		t.Fatalf("winner record: %v", err)
	}

	lost := []emit.Result{
		{Status: emit.StatusRejected, CStat: "225", Message: "Falha no Schema XML", NextTryAt: later, ClaimSeq: late.NFe.ClaimSeq},
		{CStat: "539", Message: "Duplicidade", NextTryAt: later, Numbering: emit.Block, BlockReason: "número 7 já usado com outra chave", ClaimSeq: late.NFe.ClaimSeq},
	}
	for _, r := range lost {
		if _, err := f.st.Record(ctx, late.NFe.ID, r, later.Add(time.Second)); !errors.Is(err, emit.ErrLost) {
			t.Errorf("late record numbering %d: err = %v, want ErrLost", r.Numbering, err)
		}
	}

	got := f.get(t, winner.NFe.ID)
	if got.Status != emit.StatusAuthorized || got.LastCStat != "100" || got.Protocol != won.Protocol || got.Key != winner.NFe.Key {
		t.Errorf("row after the late records = %+v, want the winner's", got)
	}
	if e := f.emitter(t); e.BlockedReason != "" || e.NextNumber != 8 {
		t.Errorf("emitter = %+v, want not blocked and next 8", e)
	}
}

// TestRetryOnlyStuck: Retry is for a stuck note. Any other note keeps its
// attempts and its lease, or a note in flight would get extra attempts and
// be claimed by two workers.
func TestRetryOnlyStuck(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	queued := f.create(t, "pedido-1", now)
	later := now.Add(time.Hour)

	if err := f.st.Retry(ctx, queued.ID, later); !errors.Is(err, emit.ErrNotStuck) {
		t.Errorf("retry of a queued note: err = %v, want ErrNotStuck", err)
	}

	c := f.claim(t, now)
	if err := f.st.Retry(ctx, c.NFe.ID, later); !errors.Is(err, emit.ErrNotStuck) {
		t.Errorf("retry of a note in flight: err = %v, want ErrNotStuck", err)
	}
	got := f.get(t, c.NFe.ID)
	if got.Attempts != 1 || !got.NextTryAt.Equal(c.NFe.NextTryAt) || got.Seq != c.NFe.Seq {
		t.Errorf("after the refused retry: attempts %d next %v seq %d; want %d %v %d", got.Attempts, got.NextTryAt, got.Seq,
			c.NFe.Attempts, c.NFe.NextTryAt, c.NFe.Seq)
	}
}

// TestRecordFenceSurvivesReset: Retry and Block zero the attempts, so the
// attempts cannot be the fence: a claim after the reset would have the same
// count as a late worker from before it. The fence is claim_seq, which only
// goes up.
func TestRecordFenceSurvivesReset(t *testing.T) {
	t.Parallel()
	rejected := func(c emit.Claimed) emit.Result {
		return emit.Result{Status: emit.StatusRejected, CStat: "225", Message: "Falha no Schema XML", NextTryAt: now, ClaimSeq: c.NFe.ClaimSeq}
	}

	t.Run("retry", func(t *testing.T) {
		t.Parallel()
		f := setup(t)
		ctx := context.Background()
		late := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
		if _, err := f.db.Exec(`UPDATE emit_nfes SET stuck = true WHERE id = $1`, late.NFe.ID.String()); err != nil {
			t.Fatalf("Seeding error: %s", err)
		}
		later := now.Add(time.Hour)
		if err := f.st.Retry(ctx, late.NFe.ID, later); err != nil {
			t.Fatalf("retry: %v", err)
		}
		winner := f.claim(t, later)
		if winner.NFe.Attempts != late.NFe.Attempts || winner.NFe.ClaimSeq <= late.NFe.ClaimSeq {
			t.Fatalf("claim after retry: attempts %d claim_seq %d; want attempts %d and claim_seq above %d",
				winner.NFe.Attempts, winner.NFe.ClaimSeq, late.NFe.Attempts, late.NFe.ClaimSeq)
		}

		if _, err := f.st.Record(ctx, late.NFe.ID, rejected(late), later); !errors.Is(err, emit.ErrLost) {
			t.Errorf("late record: err = %v, want ErrLost", err)
		}
		if got := f.get(t, late.NFe.ID); got.Status != emit.StatusSending {
			t.Errorf("note = %s, want enviando (the winner's)", got.Status)
		}
	})

	t.Run("block", func(t *testing.T) {
		t.Parallel()
		f := setup(t)
		ctx := context.Background()
		late := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
		later := now.Add(lease + time.Second)
		second := f.claim(t, later)
		block := emit.Result{CStat: "539", Message: "Duplicidade", NextTryAt: later, Numbering: emit.Block,
			BlockReason: "número 7 já usado com outra chave", ClaimSeq: second.NFe.ClaimSeq}
		if _, err := f.st.Record(ctx, second.NFe.ID, block, later); err != nil {
			t.Fatalf("block: %v", err)
		}
		if err := f.st.PutEmitter(ctx, f.acc, emitter(), 1, 20, later); err != nil {
			t.Fatalf("put emitter: %v", err)
		}
		winner := f.claim(t, later)
		if winner.NFe.Attempts != late.NFe.Attempts || winner.NFe.ClaimSeq <= second.NFe.ClaimSeq {
			t.Fatalf("claim after the block: attempts %d claim_seq %d; want attempts %d and claim_seq above %d",
				winner.NFe.Attempts, winner.NFe.ClaimSeq, late.NFe.Attempts, second.NFe.ClaimSeq)
		}

		if _, err := f.st.Record(ctx, late.NFe.ID, rejected(late), later); !errors.Is(err, emit.ErrLost) {
			t.Errorf("late record: err = %v, want ErrLost", err)
		}
		if got := f.get(t, late.NFe.ID); got.Status != emit.StatusSending || got.Numero == nil || *got.Numero != 20 {
			t.Errorf("note = %s numero %v, want enviando with 20 (the winner's)", got.Status, got.Numero)
		}
	})
}

// TestRecordLastNumberBlocks: the note that uses 999999999 is recorded, and
// the account is blocked instead of next_number going past what a série
// holds.
func TestRecordLastNumberBlocks(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	if err := f.st.PutEmitter(ctx, f.acc, emitter(), 1, emit.MaxNumber, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	f.create(t, "pedido-1", now)
	f.create(t, "pedido-2", now)
	c := f.claim(t, now)

	r := emit.Result{Status: emit.StatusAuthorized, CStat: "100", NextTryAt: now, Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
	if _, err := f.st.Record(ctx, c.NFe.ID, r, now); err != nil {
		t.Fatalf("record: %v", err)
	}
	if got := f.get(t, c.NFe.ID); got.Status != emit.StatusAuthorized || *got.Numero != emit.MaxNumber {
		t.Errorf("note = %s numero %d, want autorizada with %d", got.Status, *got.Numero, emit.MaxNumber)
	}
	const reason = "numeração esgotada; troque a série com folio admin emitente"
	if e := f.emitter(t); e.NextNumber != emit.MaxNumber || e.BlockedReason != reason {
		t.Errorf("emitter = next %d blocked %q, want %d and %q", e.NextNumber, e.BlockedReason, emit.MaxNumber, reason)
	}
	if got, ok, err := f.st.Claim(ctx, now.Add(time.Hour), lease); err != nil || ok {
		t.Errorf("claim with the numbers used up: got %s ok %v, %v; want nothing", got.NFe.ID, ok, err)
	}
}

// TestDANFECancelled checks which notes have a DANFE and with which mark: only
// an authorized note has one, and it keeps it, stamped, after cancelled.
// While the cancellation is not registered the note is still valid at
// SEFAZ, and its DANFE has no mark.
func TestDANFECancelled(t *testing.T) {
	t.Parallel()
	proc := []byte("<nfeProc/>")

	tests := []struct {
		name   string
		status emit.Status
		proc   []byte
		want   bool
		err    error
	}{
		{"Authorized", emit.StatusAuthorized, proc, false, nil},
		{"Cancelled", emit.StatusCancelled, proc, true, nil},
		{"AuthorizedNoProc", emit.StatusAuthorized, nil, false, emit.ErrNoDANFE},
		{"CancelledNoProc", emit.StatusCancelled, nil, false, emit.ErrNoDANFE},
		{"Denied", emit.StatusDenied, proc, false, emit.ErrNoDANFE},
		{"Cancelling", emit.StatusCancelling, proc, false, nil},
		{"CancellingNoProc", emit.StatusCancelling, nil, false, emit.ErrNoDANFE},
		{"Queued", emit.StatusQueued, nil, false, emit.ErrNoDANFE},
		{"Rejected", emit.StatusRejected, nil, false, emit.ErrNoDANFE},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := emit.NFe{Status: tt.status, ProcXML: tt.proc}.DANFECancelled()
			if !errors.Is(err, tt.err) || got != tt.want {
				t.Errorf("DANFECancelled = %v, %v; want %v, %v", got, err, tt.want, tt.err)
			}
		})
	}
}

// TestRecordReturnsBlock: Record says which block it recorded, only when
// the account was not blocked before: by a Block, or by the note that used
// the last number of the série.
func TestRecordReturnsBlock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("Advance", func(t *testing.T) {
		t.Parallel()
		f := setup(t)
		c := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
		r := emit.Result{Status: emit.StatusAuthorized, CStat: "100", NextTryAt: now, Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
		blocked, err := f.st.Record(ctx, c.NFe.ID, r, now)
		if err != nil || blocked != "" {
			t.Errorf("record = %q, %v; want no block", blocked, err)
		}
	})

	t.Run("Exhausted", func(t *testing.T) {
		t.Parallel()
		f := setup(t)
		if err := f.st.PutEmitter(ctx, f.acc, emitter(), 1, emit.MaxNumber, now); err != nil {
			t.Fatalf("Seeding error: %s", err)
		}
		c := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
		r := emit.Result{Status: emit.StatusAuthorized, CStat: "100", NextTryAt: now, Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
		const want = "numeração esgotada; troque a série com folio admin emitente"
		if blocked, err := f.st.Record(ctx, c.NFe.ID, r, now); err != nil || blocked != want {
			t.Errorf("record = %q, %v; want %q", blocked, err, want)
		}
	})

	t.Run("Block", func(t *testing.T) {
		t.Parallel()
		f := setup(t)
		c := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
		block := emit.Result{CStat: "539", NextTryAt: now, Numbering: emit.Block, BlockReason: "número 7 já usado", ClaimSeq: c.NFe.ClaimSeq}
		if blocked, err := f.st.Record(ctx, c.NFe.ID, block, now); err != nil || blocked != block.BlockReason {
			t.Errorf("record = %q, %v; want %q", blocked, err, block.BlockReason)
		}

		// Already blocked: the block of a note claimed before is not news.
		if _, err := f.db.Exec(`UPDATE emit_nfes SET claim_seq = claim_seq + 1 WHERE id = $1`, c.NFe.ID.String()); err != nil {
			t.Fatalf("Seeding error: %s", err)
		}
		block.ClaimSeq = c.NFe.ClaimSeq + 1
		if blocked, err := f.st.Record(ctx, c.NFe.ID, block, now); err != nil || blocked != "" {
			t.Errorf("second record = %q, %v; want no block", blocked, err)
		}
	})
}
