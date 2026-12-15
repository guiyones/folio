package emit_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/emit"
)

const justification = "Pedido emitido em duplicidade por engano"

// authorize claims the next note of the queue and records it authorized.
func (f fixture) authorize(t *testing.T, at time.Time) emit.NFe {
	t.Helper()
	c := f.claim(t, at)
	r := emit.Result{
		Status: emit.StatusAuthorized, CStat: "100", Message: "Autorizado o uso da NF-e", Protocol: "141260000000001",
		ProcXML: []byte("<nfeProc/>"), Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq,
	}
	if err := f.st.Record(context.Background(), c.NFe.ID, r, at); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	return f.get(t, c.NFe.ID)
}

func (f fixture) events(t *testing.T, n emit.NFe) []emit.Event {
	t.Helper()
	evs, err := f.st.Events(context.Background(), n.ID)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	return evs
}

func TestRequestCancelOnlyAuthorized(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	queued := f.create(t, "pedido-1", now)

	if _, err := f.st.RequestCancel(ctx, queued.ID, justification, now); !errors.Is(err, emit.ErrNotCancellable) {
		t.Fatalf("cancel of a queued note: %v, want ErrNotCancellable", err)
	}
	if evs := f.events(t, queued); len(evs) != 0 {
		t.Errorf("a refused request left %d events", len(evs))
	}

	n := f.authorize(t, now)
	at := now.Add(time.Hour)
	got, err := f.st.RequestCancel(ctx, n.ID, "  "+justification+" \n", at)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if got.Status != emit.StatusCancelling || got.Seq <= n.Seq || !got.UpdatedAt.Equal(at) {
		t.Errorf("note = %s seq %d (was %d) updated %v; want cancelando with a new seq", got.Status, got.Seq, n.Seq, got.UpdatedAt)
	}
	if got.LastCStat != "100" || string(got.ProcXML) != "<nfeProc/>" {
		t.Errorf("note lost its authorization: cstat %q proc %q", got.LastCStat, got.ProcXML)
	}

	evs := f.events(t, n)
	if len(evs) != 1 {
		t.Fatalf("events = %d, want 1", len(evs))
	}
	e := evs[0]
	if e.NFeID != n.ID || e.Type != "110111" || e.Status != emit.EventQueued || e.Justification != justification ||
		e.Attempts != 0 || !e.NextTryAt.Equal(at) || !e.CreatedAt.Equal(at) || len(e.XML) != 0 {
		t.Errorf("event = %+v", e)
	}

	// A request that comes again while the first is in the queue gets the
	// note as it is: no second event, and the first justification stays.
	again, err := f.st.RequestCancel(ctx, n.ID, "Outro motivo, digitado na segunda vez", at.Add(time.Minute))
	if err != nil {
		t.Fatalf("second cancel: %v", err)
	}
	if again.ID != n.ID || again.Status != emit.StatusCancelling || again.Seq != got.Seq || !again.UpdatedAt.Equal(at) {
		t.Errorf("second cancel = %s seq %d updated %v; want the note untouched, cancelando seq %d", again.Status, again.Seq, again.UpdatedAt, got.Seq)
	}
	if evs := f.events(t, n); len(evs) != 1 || evs[0].ID != e.ID || evs[0].Justification != justification || !evs[0].UpdatedAt.Equal(at) {
		t.Errorf("events after the second cancel = %+v, want the first one untouched", evs)
	}
	// An invalid justification is refused even then.
	if _, err := f.st.RequestCancel(ctx, n.ID, "curta", at); !errors.Is(err, emit.ErrJustificationLength) {
		t.Errorf("second cancel with a short justification: %v, want ErrJustificationLength", err)
	}

	// Once cancelled it is over: there is nothing to cancel.
	c := f.claim(t, at)
	done := emit.EventUpdate{Status: emit.EventRegistered, CStat: "135", Message: "Evento registrado e vinculado a NF-e", ClaimSeq: c.Event.ClaimSeq}
	if err := f.st.RecordEvent(ctx, c.Event.ID, done, at); err != nil {
		t.Fatalf("record event: %v", err)
	}
	if _, err := f.st.RequestCancel(ctx, n.ID, justification, at); !errors.Is(err, emit.ErrNotCancellable) {
		t.Errorf("cancel of a cancelled note: %v, want ErrNotCancellable", err)
	}
	if _, err := f.st.RequestCancel(ctx, uuid.NewV7(), justification, at); !errors.Is(err, emit.ErrNotFound) {
		t.Errorf("cancel of a note that does not exist: %v, want ErrNotFound", err)
	}
}

func TestRequestCancelJustification(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	f.create(t, "pedido-1", now)
	n := f.authorize(t, now)

	tests := []struct {
		name string
		text string
		want error
	}{
		{"Short", "erro", emit.ErrJustificationLength},
		{"14", strings.Repeat("a", 14), emit.ErrJustificationLength},
		{"256", strings.Repeat("a", 256), emit.ErrJustificationLength},
		{"OnlySpaces", strings.Repeat(" ", 20), emit.ErrJustificationLength},
		{"ShortOnceTrimmed", "   " + strings.Repeat("a", 14) + "   ", emit.ErrJustificationLength},
		{"LineBreak", "Pedido emitido\nem duplicidade", emit.ErrJustificationChars},
		{"Tab", "Pedido emitido\tem duplicidade", emit.ErrJustificationChars},
		{"OutsideLatin1", "Pedido emitido em duplicidade 😀", emit.ErrJustificationChars},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := f.st.RequestCancel(ctx, n.ID, tt.text, now); !errors.Is(err, tt.want) {
				t.Errorf("cancel = %v, want %v", err, tt.want)
			}
		})
	}
	if got := f.get(t, n.ID); got.Status != emit.StatusAuthorized {
		t.Errorf("note = %s after refused requests, want autorizada", got.Status)
	}

	// The limits count characters, not bytes, and accents are fine.
	if _, err := f.st.RequestCancel(ctx, n.ID, strings.Repeat("ç", 255), now); err != nil {
		t.Errorf("255 accented characters: %v", err)
	}
}

// TestClaimEventOneAtATime: a cancellation and a note of the same account
// never run together. A note in flight holds the event; a pending event
// holds the queue.
func TestClaimEventOneAtATime(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	f.create(t, "pedido-1", now)
	a := f.authorize(t, now)

	f.create(t, "pedido-2", now)
	flying := f.claim(t, now)
	if _, err := f.st.RequestCancel(ctx, a.ID, justification, now); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if c, ok, err := f.st.Claim(ctx, now.Add(time.Second), lease); err != nil || ok {
		t.Fatalf("claim with a note in flight: got note %s event %v ok %v, %v; want nothing", c.NFe.ID, c.Event != nil, ok, err)
	}

	r := emit.Result{Status: emit.StatusRejected, CStat: "225", Message: "Falha no schema", ClaimSeq: flying.NFe.ClaimSeq}
	if err := f.st.Record(ctx, flying.NFe.ID, r, now); err != nil {
		t.Fatalf("record: %v", err)
	}

	// The event goes before the queue, though the queued note is older.
	queued := f.create(t, "pedido-3", now.Add(-time.Hour))
	at := now.Add(time.Minute)
	c := f.claim(t, at)
	if c.Event == nil || c.NFe.ID != a.ID || c.Event.NFeID != a.ID {
		t.Fatalf("claimed note %s event %+v, want the cancellation of %s", c.NFe.ID, c.Event, a.ID)
	}
	if c.Event.Attempts != 1 || c.Event.ClaimSeq != 1 || !c.Event.NextTryAt.Equal(at.Add(lease)) || c.Event.Justification != justification {
		t.Errorf("event = %+v", c.Event)
	}
	if c.NFe.Status != emit.StatusCancelling || c.NFe.Protocol != "141260000000001" || c.Emitter.Serie != 1 {
		t.Errorf("claimed note = %s protocol %q, emitter série %d", c.NFe.Status, c.NFe.Protocol, c.Emitter.Serie)
	}

	// While the event is with a worker, and while it waits for a new try,
	// the queue does not move.
	if got, ok, err := f.st.Claim(ctx, at.Add(time.Second), lease); err != nil || ok {
		t.Fatalf("claim with the event taken: got %s ok %v, %v; want nothing", got.NFe.ID, ok, err)
	}
	wait := emit.EventUpdate{Status: emit.EventQueued, Message: "falha de comunicação com a SEFAZ", NextTryAt: at.Add(time.Hour), ClaimSeq: 1}
	if err := f.st.RecordEvent(ctx, c.Event.ID, wait, at); err != nil {
		t.Fatalf("record event: %v", err)
	}
	if got, ok, err := f.st.Claim(ctx, at.Add(30*time.Minute), lease); err != nil || ok {
		t.Fatalf("claim with the event waiting: got %s ok %v, %v; want nothing", got.NFe.ID, ok, err)
	}
	if got := f.get(t, a.ID); got.Status != emit.StatusCancelling {
		t.Errorf("note = %s while the event waits, want cancelando", got.Status)
	}

	again := f.claim(t, at.Add(time.Hour))
	if again.Event == nil || again.Event.ID != c.Event.ID || again.Event.Attempts != 2 || again.Event.ClaimSeq != 2 {
		t.Fatalf("second claim = %+v, want the event again", again.Event)
	}
	done := emit.EventUpdate{
		Status: emit.EventRegistered, CStat: "135", Message: "Evento registrado e vinculado a NF-e",
		Protocol: "141260000054321", XML: []byte("<procEventoNFe/>"), ClaimSeq: 2,
	}
	if err := f.st.RecordEvent(ctx, c.Event.ID, done, at.Add(time.Hour)); err != nil {
		t.Fatalf("record event: %v", err)
	}

	if c := f.claim(t, at.Add(time.Hour)); c.Event != nil || c.NFe.ID != queued.ID {
		t.Errorf("after the event: claimed %s event %v, want the queued note %s", c.NFe.ID, c.Event != nil, queued.ID)
	}
}

// TestClaimEventPastStuckNote: a note in flight that is stuck waits for an
// operator, maybe for days, and the deadline of a cancellation does not: the
// stuck note no longer holds the events of the account. It still holds the
// notes in the queue.
func TestClaimEventPastStuckNote(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	f.create(t, "pedido-1", now)
	a := f.authorize(t, now)

	f.create(t, "pedido-2", now)
	flying := f.claim(t, now)
	stuck := emit.Result{Status: emit.StatusChecking, Message: "falha de comunicação com a SEFAZ", NextTryAt: now, Stuck: true, ClaimSeq: flying.NFe.ClaimSeq}
	if err := f.st.Record(ctx, flying.NFe.ID, stuck, now); err != nil {
		t.Fatalf("record: %v", err)
	}
	f.create(t, "pedido-3", now)

	if _, err := f.st.RequestCancel(ctx, a.ID, justification, now); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if evs := f.events(t, a); evs[0].Message != "" {
		t.Errorf("event message = %q with only a stuck note in flight, want none", evs[0].Message)
	}

	at := now.Add(time.Minute)
	c := f.claim(t, at)
	if c.Event == nil || c.NFe.ID != a.ID {
		t.Fatalf("claimed note %s event %v, want the cancellation of %s", c.NFe.ID, c.Event != nil, a.ID)
	}
	done := emit.EventUpdate{Status: emit.EventRegistered, CStat: "135", Message: "Evento registrado e vinculado a NF-e", ClaimSeq: c.Event.ClaimSeq}
	if err := f.st.RecordEvent(ctx, c.Event.ID, done, at); err != nil {
		t.Fatalf("record event: %v", err)
	}

	// The queue still waits for the stuck note.
	if got, ok, err := f.st.Claim(ctx, at.Add(time.Hour), lease); err != nil || ok {
		t.Errorf("claim with the stuck note: got %s ok %v, %v; want nothing", got.NFe.ID, ok, err)
	}
}

// TestClaimRetriedNoteWaitsForEventInLease: a stuck note lets the
// cancellation go; retried while the event is in its lease (maybe at
// SEFAZ), the note waits for the event's answer, and the account does not
// hold the other accounts meanwhile.
func TestClaimRetriedNoteWaitsForEventInLease(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	f.create(t, "pedido-1", now)
	a := f.authorize(t, now)

	f.create(t, "pedido-2", now)
	flying := f.claim(t, now)
	stuck := emit.Result{Status: emit.StatusChecking, Message: "falha de comunicação com a SEFAZ", NextTryAt: now, Stuck: true, ClaimSeq: flying.NFe.ClaimSeq}
	if err := f.st.Record(ctx, flying.NFe.ID, stuck, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	if _, err := f.st.RequestCancel(ctx, a.ID, justification, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	at := now.Add(time.Minute)
	ev := f.claim(t, at)
	if ev.Event == nil {
		t.Fatalf("Seeding error: claimed note %s, want the cancellation", ev.NFe.ID)
	}

	if err := f.st.Retry(ctx, flying.NFe.ID, at); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	other, _ := newClientAccount(t, f.db, "11444777000161")
	if err := f.st.PutEmitter(ctx, other, emitter(), 1, 1, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	theirs, _, err := f.st.Create(ctx, other.ID, "pedido-1", "", noteInput("VENDA"), 1000, at)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	c := f.claim(t, at.Add(time.Second))
	if c.NFe.ID != theirs.ID {
		t.Errorf("claimed note %s event %v, want the other account's %s", c.NFe.ID, c.Event != nil, theirs.ID)
	}
	if got, ok, err := f.st.Claim(ctx, at.Add(time.Second), lease); err != nil || ok {
		t.Errorf("claim with the event in lease: got %s event %v ok %v, %v; want nothing", got.NFe.ID, got.Event != nil, ok, err)
	}

	done := emit.EventUpdate{Status: emit.EventRegistered, CStat: "135", Message: "Evento registrado e vinculado a NF-e", ClaimSeq: ev.Event.ClaimSeq}
	if err := f.st.RecordEvent(ctx, ev.Event.ID, done, at.Add(time.Second)); err != nil {
		t.Fatalf("record event: %v", err)
	}
	if got := f.claim(t, at.Add(2*time.Second)); got.NFe.ID != flying.NFe.ID || got.Event != nil {
		t.Errorf("after the event: claimed note %s event %v, want %s", got.NFe.ID, got.Event != nil, flying.NFe.ID)
	}
}

// TestEventWaitingForNote: while a note of the account is in flight, and
// not stuck, the cancellation waits for it, and says so when it is read.
// The message is not stored.
func TestEventWaitingForNote(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	f.create(t, "pedido-1", now)
	a := f.authorize(t, now)

	f.create(t, "pedido-2", now)
	flying := f.claim(t, now)
	if _, err := f.st.RequestCancel(ctx, a.ID, justification, now); err != nil {
		t.Fatalf("cancel: %v", err)
	}

	if c, ok, err := f.st.Claim(ctx, now.Add(time.Second), lease); err != nil || ok {
		t.Fatalf("claim with a note in flight: got note %s event %v ok %v, %v; want nothing", c.NFe.ID, c.Event != nil, ok, err)
	}
	evs := f.events(t, a)
	if len(evs) != 1 || evs[0].Status != emit.EventQueued || evs[0].Message != "aguardando a nota 8 da série 1 terminar" {
		t.Fatalf("events = %+v, want one na_fila waiting for the note 8 of série 1", evs)
	}

	r := emit.Result{Status: emit.StatusRejected, CStat: "225", Message: "Falha no schema", ClaimSeq: flying.NFe.ClaimSeq}
	if err := f.st.Record(ctx, flying.NFe.ID, r, now); err != nil {
		t.Fatalf("record: %v", err)
	}
	if evs := f.events(t, a); evs[0].Message != "" {
		t.Errorf("event message = %q once the note finished, want none: it is not stored", evs[0].Message)
	}
	if c := f.claim(t, now.Add(time.Minute)); c.Event == nil {
		t.Errorf("claimed note %s, want the event", c.NFe.ID)
	}
}

func TestRecordEvent(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	f.create(t, "pedido-1", now)
	n := f.authorize(t, now)

	cancel := func(at time.Time) emit.Claimed {
		t.Helper()
		if _, err := f.st.RequestCancel(ctx, n.ID, justification, at); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		c := f.claim(t, at)
		if c.Event == nil {
			t.Fatalf("claimed note %s, want the event", c.NFe.ID)
		}
		return c
	}

	// Refused: the note is authorized again, and keeps what it had.
	c := cancel(now)
	before := f.get(t, n.ID)
	at := now.Add(time.Minute)
	refused := emit.EventUpdate{Status: emit.EventRefused, CStat: "501", Message: "Prazo de cancelamento superior ao previsto", ClaimSeq: c.Event.ClaimSeq}
	if err := f.st.RecordEvent(ctx, c.Event.ID, refused, at); err != nil {
		t.Fatalf("record event: %v", err)
	}
	got := f.get(t, n.ID)
	if got.Status != emit.StatusAuthorized || got.Seq <= before.Seq || got.LastCStat != "100" || got.Protocol != before.Protocol {
		t.Errorf("note = %s seq %d (was %d) cstat %s; want autorizada, new seq, cstat 100", got.Status, got.Seq, before.Seq, got.LastCStat)
	}
	evs := f.events(t, n)
	if len(evs) != 1 || evs[0].Status != emit.EventRefused || evs[0].CStat != "501" ||
		evs[0].Message != "Prazo de cancelamento superior ao previsto" || !evs[0].UpdatedAt.Equal(at) {
		t.Fatalf("events = %+v", evs)
	}

	// A finished event takes no other result.
	if err := f.st.RecordEvent(ctx, c.Event.ID, refused, at); !errors.Is(err, emit.ErrLost) {
		t.Errorf("record on a finished event: %v, want ErrLost", err)
	}

	// Registered: the note is cancelled and shows the answer of the event.
	c = cancel(at)
	before = f.get(t, n.ID)
	done := emit.EventUpdate{
		Status: emit.EventRegistered, CStat: "135", Message: "Evento registrado e vinculado a NF-e",
		Protocol: "141260000054321", XML: []byte("<procEventoNFe/>"), ClaimSeq: c.Event.ClaimSeq,
	}
	if err := f.st.RecordEvent(ctx, c.Event.ID, done, at); err != nil {
		t.Fatalf("record event: %v", err)
	}
	got = f.get(t, n.ID)
	if got.Status != emit.StatusCancelled || got.Seq <= before.Seq || got.LastCStat != "135" ||
		got.Protocol != before.Protocol || string(got.ProcXML) != "<nfeProc/>" {
		t.Errorf("note = %s seq %d (was %d) cstat %s protocol %s; want cancelada, with the nfeProc and the protocol of the authorization",
			got.Status, got.Seq, before.Seq, got.LastCStat, got.Protocol)
	}
	evs = f.events(t, n)
	if len(evs) != 2 || evs[1].Status != emit.EventRegistered || evs[1].Protocol != "141260000054321" || string(evs[1].XML) != "<procEventoNFe/>" {
		t.Fatalf("events = %+v", evs)
	}
}

// TestEventStuckShowsOnNote: when the cancellation stops, and when Retry
// puts it back in the queue, the note changes for who follows the cursor:
// it gets a new seq and says whether its cancellation is stuck.
func TestEventStuckShowsOnNote(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	f.create(t, "pedido-1", now)
	n := f.authorize(t, now)
	n, err := f.st.RequestCancel(ctx, n.ID, justification, now)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if n.CancelStuck {
		t.Fatalf("note = %+v after the request, want cancel not stuck", n)
	}
	c := f.claim(t, now)

	// Waiting for the next try is not news for the cursor.
	at := now.Add(time.Minute)
	wait := emit.EventUpdate{Status: emit.EventQueued, Message: "falha de comunicação com a SEFAZ", NextTryAt: at, ClaimSeq: c.Event.ClaimSeq}
	if err := f.st.RecordEvent(ctx, c.Event.ID, wait, at); err != nil {
		t.Fatalf("record event: %v", err)
	}
	if got := f.get(t, n.ID); got.Seq != n.Seq || got.CancelStuck {
		t.Fatalf("note seq %d (was %d) cancel stuck %v after a wait, want the same seq", got.Seq, n.Seq, got.CancelStuck)
	}

	c = f.claim(t, at)
	stuck := emit.EventUpdate{Status: emit.EventQueued, Message: "falha de comunicação com a SEFAZ", NextTryAt: at, Stuck: true, ClaimSeq: c.Event.ClaimSeq}
	if err := f.st.RecordEvent(ctx, c.Event.ID, stuck, at); err != nil {
		t.Fatalf("record event: %v", err)
	}
	stopped := f.get(t, n.ID)
	if stopped.Status != emit.StatusCancelling || !stopped.CancelStuck || stopped.Stuck || stopped.Seq <= n.Seq || !stopped.UpdatedAt.Equal(at) {
		t.Fatalf("note = %s cancel stuck %v stuck %v seq %d (was %d) updated %v; want cancelando, cancel stuck, new seq",
			stopped.Status, stopped.CancelStuck, stopped.Stuck, stopped.Seq, n.Seq, stopped.UpdatedAt)
	}
	page, err := f.st.After(ctx, f.acc.ID, n.Seq, 10)
	if err != nil || len(page) != 1 || page[0].ID != n.ID || !page[0].CancelStuck {
		t.Fatalf("after %d = %+v, %v; want the note with its cancellation stuck", n.Seq, page, err)
	}

	later := at.Add(time.Hour)
	if err := f.st.Retry(ctx, n.ID, later); err != nil {
		t.Fatalf("retry: %v", err)
	}
	back := f.get(t, n.ID)
	if back.CancelStuck || back.Seq <= stopped.Seq || !back.UpdatedAt.Equal(later) {
		t.Errorf("note cancel stuck %v seq %d (was %d) updated %v after retry; want not stuck, new seq", back.CancelStuck, back.Seq, stopped.Seq, back.UpdatedAt)
	}
}

// TestRecordEventFence: a worker that overran its lease does not overwrite
// the worker that claimed the event after it.
func TestRecordEventFence(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	f.create(t, "pedido-1", now)
	n := f.authorize(t, now)
	if _, err := f.st.RequestCancel(ctx, n.ID, justification, now); err != nil {
		t.Fatalf("cancel: %v", err)
	}

	late := f.claim(t, now)
	second := f.claim(t, now.Add(lease))
	if late.Event == nil || second.Event == nil || second.Event.ClaimSeq != late.Event.ClaimSeq+1 {
		t.Fatalf("claims = %+v then %+v", late.Event, second.Event)
	}

	refused := emit.EventUpdate{Status: emit.EventRefused, CStat: "501", Message: "prazo", ClaimSeq: late.Event.ClaimSeq}
	if err := f.st.RecordEvent(ctx, late.Event.ID, refused, now.Add(lease)); !errors.Is(err, emit.ErrLost) {
		t.Fatalf("late record: %v, want ErrLost", err)
	}
	if got := f.get(t, n.ID); got.Status != emit.StatusCancelling {
		t.Errorf("note = %s after the late record, want cancelando", got.Status)
	}
	if evs := f.events(t, n); evs[0].Status != emit.EventQueued || evs[0].CStat != "" {
		t.Errorf("event = %+v after the late record", evs[0])
	}
}

// =============================================================================

// cancelling gives a worker test an authorized note with a cancellation
// asked for; the script must start with the Autorizar that authorizes it.
func (w *wfix) cancelling(t *testing.T) emit.NFe {
	t.Helper()
	n := w.queue(t, "pedido-1")
	if !w.run(t) {
		t.Fatal("Seeding error: nothing to authorize")
	}
	wantAuthorized(t, w, n.ID)
	got, err := w.st.RequestCancel(context.Background(), n.ID, justification, w.now)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	return got
}

// runEvent moves the clock to when the pending event of n is due and runs
// once.
func (w *wfix) runEvent(t *testing.T, n emit.NFe) {
	t.Helper()
	evs := w.events(t, n)
	if e := evs[len(evs)-1]; e.NextTryAt.After(w.now) {
		w.now = e.NextTryAt
	}
	if !w.run(t) {
		t.Fatalf("run at %v: nothing to do", w.now)
	}
}

func registered() dfe.EventResult {
	return dfe.EventResult{
		Outcome: dfe.EventOutcomeRegistered,
		CStat:   "135", Motivo: "Evento registrado e vinculado a NF-e", Protocol: "141260000054321",
		XML: []byte("<procEventoNFe/>"),
	}
}

func TestWorkerCancelHomologado(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", res: authorized()},
		step{method: "Cancelar", event: registered()},
	)
	n := w.cancelling(t)
	w.now = w.now.Add(time.Hour)

	if !w.run(t) {
		t.Fatal("run: nothing to do")
	}
	got := w.get(t, n.ID)
	if got.Status != emit.StatusCancelled || got.LastCStat != "135" || got.Stuck || string(got.ProcXML) != "<nfeProc/>" {
		t.Errorf("note = %s cstat %s stuck %v proc %q, want cancelada 135 with its nfeProc", got.Status, got.LastCStat, got.Stuck, got.ProcXML)
	}
	evs := w.events(t, n)
	if len(evs) != 1 {
		t.Fatalf("events = %d, want 1", len(evs))
	}
	if e := evs[0]; e.Status != emit.EventRegistered || e.CStat != "135" || e.Message != "Evento registrado e vinculado a NF-e" ||
		e.Protocol != "141260000054321" || string(e.XML) != "<procEventoNFe/>" || e.Attempts != 1 {
		t.Errorf("event = %+v", e)
	}

	wantCalls(t, w, "Autorizar", "Cancelar")
	want := dfe.CancelRequest{CNPJ: w.acc.CNPJ, Key: n.Key, Protocol: "141260000000001", Justification: justification, At: w.now}
	if got := w.sefaz.calls[1].cancel; got != want {
		t.Errorf("Cancelar got %+v, want %+v", got, want)
	}
	if e := w.emitter(t); e.NextNumber != 8 {
		t.Errorf("next_number = %d, want 8: a cancelled note keeps its number", e.NextNumber)
	}
	if w.run(t) {
		t.Error("second run found something to do")
	}
}

func TestWorkerCancelRefusedRestores(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", res: authorized()},
		step{method: "Cancelar", err: &dfe.RejectedError{Outcome: dfe.EventOutcomeRefused, CStat: "501", Motivo: "Rejeição: Prazo de cancelamento superior ao previsto na legislação"}},
		step{method: "Cancelar", event: registered()},
	)
	n := w.cancelling(t)

	w.run(t)
	wantAuthorized(t, w, n.ID)
	evs := w.events(t, n)
	if len(evs) != 1 || evs[0].Status != emit.EventRefused || evs[0].CStat != "501" ||
		evs[0].Message != "Rejeição: Prazo de cancelamento superior ao previsto na legislação" || len(evs[0].XML) != 0 {
		t.Fatalf("events = %+v, want one recusado 501 with the reason", evs)
	}
	if w.run(t) {
		t.Error("a refused event was tried again")
	}

	// The note can be cancelled again, with a new event.
	if _, err := w.st.RequestCancel(context.Background(), n.ID, justification, w.now); err != nil {
		t.Fatalf("second cancel: %v", err)
	}
	w.run(t)
	if got := w.get(t, n.ID); got.Status != emit.StatusCancelled {
		t.Errorf("note = %s after the second cancellation, want cancelada", got.Status)
	}
	if evs := w.events(t, n); len(evs) != 2 || evs[0].Status != emit.EventRefused || evs[1].Status != emit.EventRegistered {
		t.Errorf("events = %+v", evs)
	}
	wantCalls(t, w, "Autorizar", "Cancelar", "Cancelar")
}

// TestWorkerCancelWaits: what does not say whether SEFAZ registered the
// cancellation leaves the event in the queue, with the Backoff, and the
// note in cancelando. Nothing here is a refusal.
func TestWorkerCancelWaits(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", res: authorized()},
		step{method: "Cancelar", err: errors.New("NFeRecepcaoEvento: chamando a SEFAZ: dial tcp 10.0.0.1:443: i/o timeout")},
		step{method: "Cancelar", err: &dfe.RejectedError{Outcome: dfe.EventOutcomeUnanswered, CStat: "108", Motivo: "Serviço Paralisado Momentaneamente"}},
		step{method: "Cancelar", err: &dfe.RejectedError{Outcome: dfe.EventOutcomeUnanswered, CStat: "109", Motivo: "Serviço Paralisado sem Previsão"}},
		step{method: "Cancelar", event: registered()},
	)
	n := w.cancelling(t)

	tries := []struct{ cStat, message string }{
		{"", "falha de comunicação com a SEFAZ"},
		{"108", "Serviço Paralisado Momentaneamente"},
		{"109", "Serviço Paralisado sem Previsão"},
	}
	for i, try := range tries {
		w.runEvent(t, n)
		e := w.events(t, n)[0]
		if e.Status != emit.EventQueued || e.CStat != try.cStat || e.Message != try.message || e.Attempts != i+1 ||
			!e.NextTryAt.Equal(w.now.Add(emit.Backoff[i]*time.Minute)) {
			t.Fatalf("try %d: event = %s cstat %q message %q attempts %d next %v (now %v)", i+1, e.Status, e.CStat, e.Message,
				e.Attempts, e.NextTryAt, w.now)
		}
		if got := w.get(t, n.ID); got.Status != emit.StatusCancelling {
			t.Fatalf("try %d: note = %s, want cancelando", i+1, got.Status)
		}
		if w.run(t) {
			t.Fatalf("try %d: the event ran again before its wait", i+1)
		}
	}

	w.runEvent(t, n)
	if got := w.get(t, n.ID); got.Status != emit.StatusCancelled {
		t.Errorf("note = %s, want cancelada", got.Status)
	}
	wantCalls(t, w, "Autorizar", "Cancelar", "Cancelar", "Cancelar", "Cancelar")
}

// TestWorkerCancelDecidesByOutcome: the worker follows the Outcome the dfe
// gives and never reads the cStat. The codes here are made up on purpose.
func TestWorkerCancelDecidesByOutcome(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", res: authorized()},
		step{method: "Cancelar", err: &dfe.RejectedError{Outcome: dfe.EventOutcomeUnanswered, CStat: "901", Motivo: "sem notícia"}},
		step{method: "Cancelar", err: &dfe.RejectedError{Outcome: dfe.EventOutcomeAlready, CStat: "902", Motivo: "já feito"}},
		step{method: "ConsultaProtocolo", res: dfe.AuthResult{Outcome: dfe.OutcomeCancelled, CStat: "101", Motivo: "Cancelamento de NF-e homologado"}},
	)
	n := w.cancelling(t)

	w.runEvent(t, n)
	if e := w.events(t, n)[0]; e.Status != emit.EventQueued || e.CStat != "901" || e.Message != "sem notícia" {
		t.Fatalf("event = %s cstat %q message %q, want na_fila 901", e.Status, e.CStat, e.Message)
	}
	if got := w.get(t, n.ID); got.Status != emit.StatusCancelling {
		t.Fatalf("note = %s, want cancelando", got.Status)
	}

	w.runEvent(t, n)
	if e := w.events(t, n)[0]; e.Status != emit.EventRegistered || e.CStat != "101" {
		t.Errorf("event = %s cstat %q, want homologado 101", e.Status, e.CStat)
	}
	wantCalls(t, w, "Autorizar", "Cancelar", "Cancelar", "ConsultaProtocolo")
}

// TestWorkerCancelLotRefusedWaits: a lot refused as a whole (656, 999) and
// a processed lot without the answer of the event say nothing about the
// event. It stays in the queue, with what SEFAZ said, and the note in
// cancelando.
func TestWorkerCancelLotRefusedWaits(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", res: authorized()},
		step{method: "Cancelar", err: &dfe.RejectedError{Outcome: dfe.EventOutcomeUnanswered, CStat: "656", Motivo: "Rejeição: Consumo Indevido"}},
		step{method: "Cancelar", err: &dfe.RejectedError{Outcome: dfe.EventOutcomeUnanswered, CStat: "128", Motivo: "Lote de evento processado"}},
		step{method: "Cancelar", event: registered()},
	)
	n := w.cancelling(t)

	for i, try := range []struct{ cStat, message string }{
		{"656", "Rejeição: Consumo Indevido"},
		{"128", "Lote de evento processado"},
	} {
		w.runEvent(t, n)
		e := w.events(t, n)[0]
		if e.Status != emit.EventQueued || e.CStat != try.cStat || e.Message != try.message || e.Stuck ||
			!e.NextTryAt.Equal(w.now.Add(emit.Backoff[i]*time.Minute)) {
			t.Fatalf("try %d: event = %s cstat %q message %q next %v, want na_fila waiting", i+1, e.Status, e.CStat, e.Message, e.NextTryAt)
		}
		if got := w.get(t, n.ID); got.Status != emit.StatusCancelling {
			t.Fatalf("try %d: note = %s, want cancelando", i+1, got.Status)
		}
	}

	w.runEvent(t, n)
	if got := w.get(t, n.ID); got.Status != emit.StatusCancelled {
		t.Errorf("note = %s, want cancelada", got.Status)
	}
	wantCalls(t, w, "Autorizar", "Cancelar", "Cancelar", "Cancelar")
}

// TestWorkerCancelRefusedAfterRetry: a refusal that comes after an earlier
// try may be about an event that try registered (a 501 for the new dhEvento,
// for example). Before the event is recusado and the note autorizada again,
// the note is asked by key.
func TestWorkerCancelRefusedAfterRetry(t *testing.T) {
	t.Parallel()
	const motivo = "Rejeição: Prazo de cancelamento superior ao previsto na legislação"
	cancelled := dfe.AuthResult{Outcome: dfe.OutcomeCancelled, CStat: "101", Motivo: "Cancelamento de NF-e homologado"}

	tests := []struct {
		name        string
		consulta    step
		wantEvent   emit.EventStatus
		wantCStat   string
		wantMessage string
		wantNote    emit.Status
	}{
		{"Cancelled", step{method: "ConsultaProtocolo", res: cancelled},
			emit.EventRegistered, "101", "Cancelamento de NF-e homologado", emit.StatusCancelled},
		{"StillAuthorized", step{method: "ConsultaProtocolo", res: authorized()},
			emit.EventRefused, "501", motivo, emit.StatusAuthorized},
		{"NoAnswer", step{method: "ConsultaProtocolo", err: errors.New("context deadline exceeded")},
			emit.EventQueued, "501", "falha de comunicação com a SEFAZ", emit.StatusCancelling},
		{"Unavailable", step{method: "ConsultaProtocolo", res: outcome(dfe.OutcomeUnavailable, "108", "Serviço Paralisado Momentaneamente")},
			emit.EventQueued, "501", motivo, emit.StatusCancelling},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := setupWorker(t,
				step{method: "Autorizar", res: authorized()},
				step{method: "Cancelar", err: errors.New("i/o timeout")},
				step{method: "Cancelar", err: &dfe.RejectedError{Outcome: dfe.EventOutcomeRefused, CStat: "501", Motivo: motivo}},
				tt.consulta,
			)
			n := w.cancelling(t)

			w.runEvent(t, n)
			w.runEvent(t, n)

			e := w.events(t, n)[0]
			if e.Status != tt.wantEvent || e.CStat != tt.wantCStat || e.Message != tt.wantMessage || e.Attempts != 2 {
				t.Errorf("event = %s cstat %q message %q attempts %d, want %s %s %q", e.Status, e.CStat, e.Message, e.Attempts,
					tt.wantEvent, tt.wantCStat, tt.wantMessage)
			}
			if got := w.get(t, n.ID); got.Status != tt.wantNote {
				t.Errorf("note = %s, want %s", got.Status, tt.wantNote)
			}
			wantCalls(t, w, "Autorizar", "Cancelar", "Cancelar", "ConsultaProtocolo")
			if t.Failed() {
				return
			}
			if c := w.sefaz.calls[3]; c.key != n.Key || len(c.signed) == 0 {
				t.Errorf("consulta of key %s with %d bytes signed, want %s and the signed note", c.key, len(c.signed), n.Key)
			}
		})
	}
}

// TestWorkerCancelNotSent: a cancellation folio itself could not build
// never left for SEFAZ, and trying again would fail the same way. The event
// is recusado at once, saying so, and the note is autorizada again. It is
// not a failure to reach SEFAZ.
func TestWorkerCancelNotSent(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", res: authorized()},
		step{method: "Cancelar", err: &dfe.NotSentError{Err: errors.New(`protocolo "" precisa ter 15 dígitos`)}},
	)
	n := w.cancelling(t)

	w.runEvent(t, n)
	wantAuthorized(t, w, n.ID)
	e := w.events(t, n)[0]
	if e.Status != emit.EventRefused || e.CStat != "" || e.Stuck || e.Attempts != 1 ||
		e.Message != `o folio não conseguiu montar o cancelamento: protocolo "" precisa ter 15 dígitos` {
		t.Errorf("event = %s cstat %q message %q attempts %d stuck %v, want recusado at the first try with folio's own reason",
			e.Status, e.CStat, e.Message, e.Attempts, e.Stuck)
	}
	w.now = w.now.Add(24 * time.Hour)
	if w.run(t) {
		t.Error("a cancellation that cannot be built was tried again")
	}
	wantCalls(t, w, "Autorizar", "Cancelar")
}

// TestWorkerCancelNotSentAfterRetry: a cancellation folio could not build
// after an earlier try may come after that try registered the event. As
// with a refusal, the note is asked by key before the event is recusado.
func TestWorkerCancelNotSentAfterRetry(t *testing.T) {
	t.Parallel()
	const local = `o folio não conseguiu montar o cancelamento: assinando o evento: chave indisponível`
	cancelled := dfe.AuthResult{Outcome: dfe.OutcomeCancelled, CStat: "101", Motivo: "Cancelamento de NF-e homologado"}

	tests := []struct {
		name        string
		consulta    step
		wantEvent   emit.EventStatus
		wantCStat   string
		wantMessage string
		wantNote    emit.Status
	}{
		{"Cancelled", step{method: "ConsultaProtocolo", res: cancelled},
			emit.EventRegistered, "101", "Cancelamento de NF-e homologado", emit.StatusCancelled},
		{"StillAuthorized", step{method: "ConsultaProtocolo", res: authorized()},
			emit.EventRefused, "", local, emit.StatusAuthorized},
		{"NoAnswer", step{method: "ConsultaProtocolo", err: errors.New("context deadline exceeded")},
			emit.EventQueued, "", "falha de comunicação com a SEFAZ", emit.StatusCancelling},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := setupWorker(t,
				step{method: "Autorizar", res: authorized()},
				step{method: "Cancelar", err: errors.New("i/o timeout")},
				step{method: "Cancelar", err: &dfe.NotSentError{Err: errors.New("assinando o evento: chave indisponível")}},
				tt.consulta,
			)
			n := w.cancelling(t)

			w.runEvent(t, n)
			w.runEvent(t, n)

			e := w.events(t, n)[0]
			if e.Status != tt.wantEvent || e.CStat != tt.wantCStat || e.Message != tt.wantMessage || e.Attempts != 2 {
				t.Errorf("event = %s cstat %q message %q attempts %d, want %s %q %q", e.Status, e.CStat, e.Message, e.Attempts,
					tt.wantEvent, tt.wantCStat, tt.wantMessage)
			}
			if got := w.get(t, n.ID); got.Status != tt.wantNote {
				t.Errorf("note = %s, want %s", got.Status, tt.wantNote)
			}
			wantCalls(t, w, "Autorizar", "Cancelar", "Cancelar", "ConsultaProtocolo")
		})
	}
}

// TestWorkerCancelDuplicate: 573 says the event is already at SEFAZ (an
// earlier round sent it and lost the answer) but brings no receipt, and
// 218 says the note is already cancelled. The note is asked by key: if
// cancelled, the event counts as registered, with the answer of the consulta
// and without XML.
func TestWorkerCancelDuplicate(t *testing.T) {
	t.Parallel()
	cancelled := dfe.AuthResult{
		Outcome: dfe.OutcomeCancelled, CStat: "101", Motivo: "Cancelamento de NF-e homologado",
		Protocol: "141260000000001", ProcXML: []byte("<nfeProc/>"),
	}

	tests := []struct {
		name string
		step step
	}{
		{"573", step{method: "Cancelar", event: dfe.EventResult{Outcome: dfe.EventOutcomeAlready, CStat: "573", Motivo: "Rejeição: Duplicidade de evento", Duplicate: true}}},
		{"218", step{method: "Cancelar", err: &dfe.RejectedError{Outcome: dfe.EventOutcomeAlready, CStat: "218", Motivo: "Rejeição: NF-e já está cancelada na base de dados da SEFAZ"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := setupWorker(t,
				step{method: "Autorizar", res: authorized()},
				tt.step,
				step{method: "ConsultaProtocolo", res: cancelled},
			)
			n := w.cancelling(t)

			w.run(t)
			got := w.get(t, n.ID)
			if got.Status != emit.StatusCancelled || got.LastCStat != "101" || string(got.ProcXML) != "<nfeProc/>" {
				t.Errorf("note = %s cstat %s proc %q, want cancelada 101", got.Status, got.LastCStat, got.ProcXML)
			}
			evs := w.events(t, n)
			if e := evs[0]; e.Status != emit.EventRegistered || e.CStat != "101" || e.Message != "Cancelamento de NF-e homologado" || len(e.XML) != 0 {
				t.Errorf("event = %+v, want homologado 101 without XML", e)
			}
			wantCalls(t, w, "Autorizar", "Cancelar", "ConsultaProtocolo")
			if c := w.sefaz.calls[2]; c.key != n.Key || len(c.signed) == 0 {
				t.Errorf("consulta of key %s with %d bytes signed, want %s and the signed note", c.key, len(c.signed), n.Key)
			}
		})
	}
}

// TestWorkerCancelDuplicateStillAuthorized: after a 573 the consulta may
// still show the note authorized, or fail. That is not a refusal: the
// event waits and is tried again.
func TestWorkerCancelDuplicateStillAuthorized(t *testing.T) {
	t.Parallel()
	dup := step{method: "Cancelar", event: dfe.EventResult{Outcome: dfe.EventOutcomeAlready, CStat: "573", Motivo: "Rejeição: Duplicidade de evento", Duplicate: true}}
	w := setupWorker(t,
		step{method: "Autorizar", res: authorized()},
		dup,
		step{method: "ConsultaProtocolo", res: authorized()},
		dup,
		step{method: "ConsultaProtocolo", err: errors.New("context deadline exceeded")},
		step{method: "Cancelar", event: registered()},
	)
	n := w.cancelling(t)

	for i, message := range []string{"Rejeição: Duplicidade de evento", "falha de comunicação com a SEFAZ"} {
		w.runEvent(t, n)
		e := w.events(t, n)[0]
		if e.Status != emit.EventQueued || e.CStat != "573" || e.Message != message || !e.NextTryAt.Equal(w.now.Add(emit.Backoff[i]*time.Minute)) {
			t.Fatalf("try %d: event = %s cstat %q message %q next %v, want na_fila 573 waiting", i+1, e.Status, e.CStat, e.Message, e.NextTryAt)
		}
		got := w.get(t, n.ID)
		if got.Status != emit.StatusCancelling || got.LastCStat != "100" {
			t.Fatalf("try %d: note = %s cstat %s, want cancelando 100", i+1, got.Status, got.LastCStat)
		}
	}

	w.runEvent(t, n)
	if got := w.get(t, n.ID); got.Status != emit.StatusCancelled {
		t.Errorf("note = %s, want cancelada", got.Status)
	}
	wantCalls(t, w, "Autorizar", "Cancelar", "ConsultaProtocolo", "Cancelar", "ConsultaProtocolo", "Cancelar")
}

// TestWorkerCancelStuckAfterMax: an event that used all its attempts is
// stuck, as a note is: it waits for an operator and goes on holding the
// queue of the account. Retry of its note gives it a fresh start.
func TestWorkerCancelStuckAfterMax(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	script := []step{{method: "Autorizar", res: authorized()}}
	for range emit.MaxAttempts {
		script = append(script, step{method: "Cancelar", err: errors.New("i/o timeout")})
	}
	script = append(script, step{method: "Cancelar", event: registered()}, step{method: "Autorizar", res: authorized()})
	w := setupWorker(t, script...)
	n := w.cancelling(t)

	// A note that is not stuck, with an event that is not stuck either.
	if err := w.st.Retry(ctx, n.ID, w.now); !errors.Is(err, emit.ErrNotStuck) {
		t.Errorf("retry before the event is stuck: %v, want ErrNotStuck", err)
	}

	for i := range emit.MaxAttempts {
		if e := w.events(t, n)[0]; e.Stuck {
			t.Fatalf("event stuck after %d attempts", i)
		}
		w.runEvent(t, n)
	}
	e := w.events(t, n)[0]
	if e.Status != emit.EventQueued || !e.Stuck || e.Attempts != emit.MaxAttempts || e.Message != "falha de comunicação com a SEFAZ" {
		t.Fatalf("event = %s stuck %v attempts %d message %q, want na_fila, stuck", e.Status, e.Stuck, e.Attempts, e.Message)
	}

	queued := w.queue(t, "pedido-2")
	w.now = w.now.Add(24 * time.Hour)
	if w.run(t) {
		t.Fatal("ran with the event stuck")
	}
	if got := w.get(t, n.ID); got.Status != emit.StatusCancelling || got.Stuck {
		t.Errorf("note = %s stuck %v, want cancelando; only the event is stuck", got.Status, got.Stuck)
	}

	if err := w.st.Retry(ctx, n.ID, w.now); err != nil {
		t.Fatalf("retry: %v", err)
	}
	e = w.events(t, n)[0]
	if e.Stuck || e.Attempts != 0 || !e.NextTryAt.Equal(w.now) || e.Status != emit.EventQueued {
		t.Fatalf("after retry: event = %s stuck %v attempts %d next %v", e.Status, e.Stuck, e.Attempts, e.NextTryAt)
	}
	if err := w.st.Retry(ctx, n.ID, w.now); !errors.Is(err, emit.ErrNotStuck) {
		t.Errorf("second retry: %v, want ErrNotStuck", err)
	}

	w.run(t)
	if got := w.get(t, n.ID); got.Status != emit.StatusCancelled {
		t.Errorf("note = %s, want cancelada", got.Status)
	}
	if e := w.events(t, n)[0]; e.Status != emit.EventRegistered || e.Stuck || e.Attempts != 1 {
		t.Errorf("event = %s stuck %v attempts %d, want homologado", e.Status, e.Stuck, e.Attempts)
	}

	// The queue moves again.
	w.run(t)
	wantAuthorized(t, w, queued.ID)
}

// TestWorkerCancelCertProblem: without a usable certificate the event
// waits, with the fixed message.
func TestWorkerCancelCertProblem(t *testing.T) {
	t.Parallel()
	w := setupWorker(t, step{method: "Autorizar", res: authorized()})
	n := w.cancelling(t)
	w.now = w.now.AddDate(2, 0, 0) // the certificate is good for one year

	w.run(t)
	e := w.events(t, n)[0]
	if e.Status != emit.EventQueued || e.Message != "certificado vencido" || !e.NextTryAt.Equal(w.now.Add(time.Minute)) {
		t.Errorf("event = %s message %q next %v", e.Status, e.Message, e.NextTryAt)
	}
	if got := w.get(t, n.ID); got.Status != emit.StatusCancelling {
		t.Errorf("note = %s, want cancelando", got.Status)
	}
	wantCalls(t, w, "Autorizar")
}

// TestWorkerCheckCancelled: a note in verificando that SEFAZ shows as
// cancelled (authorized, and cancelled outside folio) is cancelled, keeps
// the nfeProc of the consulta and used its number.
func TestWorkerCheckCancelled(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", err: errors.New("context deadline exceeded")},
		step{method: "ConsultaProtocolo", res: dfe.AuthResult{
			Outcome: dfe.OutcomeCancelled, CStat: "101", Motivo: "Cancelamento de NF-e homologado",
			Protocol: "141260000000001", ProcXML: []byte("<nfeProc/>"),
		}},
		step{method: "Autorizar", res: authorized()},
	)
	n := w.queue(t, "pedido-1")

	w.run(t)
	w.runDue(t, n.ID)
	got := w.get(t, n.ID)
	if got.Status != emit.StatusCancelled || got.LastCStat != "101" || got.LastMessage != "Cancelamento de NF-e homologado" ||
		got.Protocol != "141260000000001" || string(got.ProcXML) != "<nfeProc/>" || got.Stuck {
		t.Errorf("note = %s cstat %s %q protocol %q proc %q stuck %v, want cancelada 101 with the nfeProc",
			got.Status, got.LastCStat, got.LastMessage, got.Protocol, got.ProcXML, got.Stuck)
	}
	if e := w.emitter(t); e.NextNumber != 8 {
		t.Errorf("next_number = %d, want 8: the cancelled note used the 7", e.NextNumber)
	}

	// The account goes on, with the next number.
	next := w.queue(t, "pedido-2")
	w.now = w.now.Add(time.Hour)
	w.run(t)
	if got := wantAuthorized(t, w, next.ID); got.Numero == nil || *got.Numero != 8 {
		t.Errorf("next note numero = %v, want 8", got.Numero)
	}
	wantCalls(t, w, "Autorizar", "ConsultaProtocolo", "Autorizar")
}

// A cancelled note found at the last attempt is final, not stuck.
func TestWorkerCheckCancelledNotStuck(t *testing.T) {
	t.Parallel()
	script := []step{{method: "Autorizar", err: errors.New("context deadline exceeded")}}
	for range emit.MaxAttempts - 2 {
		script = append(script, step{method: "ConsultaProtocolo", err: errors.New("context deadline exceeded")})
	}
	script = append(script, step{method: "ConsultaProtocolo", res: dfe.AuthResult{
		Outcome: dfe.OutcomeCancelled, CStat: "151", Motivo: "Cancelamento de NF-e homologado fora de prazo",
	}})
	w := setupWorker(t, script...)
	n := w.queue(t, "pedido-1")

	w.run(t)
	for range emit.MaxAttempts - 1 {
		w.runDue(t, n.ID)
	}
	if got := w.get(t, n.ID); got.Status != emit.StatusCancelled || got.Stuck || got.Attempts != emit.MaxAttempts {
		t.Errorf("note = %s stuck %v attempts %d, want cancelada, not stuck, at the last attempt", got.Status, got.Stuck, got.Attempts)
	}
}

// TestWorkerCancelBlockedAccount: the block stops the numbering, not the
// cancellation of a note already authorized. The queue stays where it is.
func TestWorkerCancelBlockedAccount(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", res: authorized()},
		step{method: "Cancelar", event: registered()},
	)
	n := w.cancelling(t)
	queued := w.queue(t, "pedido-2")
	if _, err := w.db.Exec(`UPDATE emitters SET blocked_reason = 'numeração incerta' WHERE account_id = $1`, w.acc.ID.String()); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	if !w.run(t) {
		t.Fatal("run: the cancellation of a blocked account was not taken")
	}
	if got := w.get(t, n.ID); got.Status != emit.StatusCancelled {
		t.Errorf("note = %s, want cancelada", got.Status)
	}
	if e := w.events(t, n)[0]; e.Status != emit.EventRegistered {
		t.Errorf("event = %s, want homologado", e.Status)
	}

	w.now = w.now.Add(time.Hour)
	if w.run(t) {
		t.Error("a note left the queue of a blocked account")
	}
	if got := w.get(t, queued.ID); got.Status != emit.StatusQueued || got.Numero != nil {
		t.Errorf("queued note = %s numero %v, want na_fila without number", got.Status, got.Numero)
	}
	wantCalls(t, w, "Autorizar", "Cancelar")
}
