package emit_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/emit"
	"github.com/guiyones/folio/internal/platform/crypt"
	"github.com/guiyones/folio/internal/platform/db/dbtest"
)

const recibo = "141000000000001"

// step is one scripted answer of the fake SEFAZ. check, when set, runs
// with the signed note before the answer is returned. event is the answer
// of a Cancelar.
type step struct {
	method string
	res    dfe.AuthResult
	event  dfe.EventResult
	err    error
	check  func(signed []byte)
}

// sefazCall is what the worker sent in one call. cancel is the request of
// a Cancelar.
type sefazCall struct {
	method string
	key    string
	recibo string
	signed []byte
	cancel dfe.CancelRequest
}

// fakeSEFAZ answers the worker from a script, in order, and fails the test
// on a call the script does not expect.
type fakeSEFAZ struct {
	t      *testing.T
	mu     sync.Mutex
	script []step
	calls  []sefazCall
}

// next records the call and takes the next step of the script. A call the
// script does not expect, or expects to be of another method, fails the
// test.
func (f *fakeSEFAZ) next(call sefazCall) step {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
	if len(f.script) == 0 {
		f.t.Errorf("unexpected %s", call.method)
		return step{err: errors.New("fora do roteiro")}
	}
	s := f.script[0]
	f.script = f.script[1:]
	if s.method != call.method {
		f.t.Errorf("call %s, want %s", call.method, s.method)
	}
	return s
}

func (f *fakeSEFAZ) answer(method string, signed []byte, rec, key string) (dfe.AuthResult, error) {
	if key == "" {
		k, err := dfe.NoteKey(signed)
		if err != nil {
			f.t.Errorf("%s with a note without key: %v", method, err)
		}
		key = k
	}
	s := f.next(sefazCall{method: method, key: key, recibo: rec, signed: signed})
	if s.check != nil {
		s.check(signed)
	}
	return s.res, s.err
}

func (f *fakeSEFAZ) Autorizar(ctx context.Context, signed []byte) (dfe.AuthResult, error) {
	return f.answer("Autorizar", signed, "", "")
}

func (f *fakeSEFAZ) RetAutorizacao(ctx context.Context, signed []byte, rec string) (dfe.AuthResult, error) {
	return f.answer("RetAutorizacao", signed, rec, "")
}

func (f *fakeSEFAZ) ConsultaProtocolo(ctx context.Context, signed []byte, key string) (dfe.AuthResult, error) {
	return f.answer("ConsultaProtocolo", signed, "", key)
}

func (f *fakeSEFAZ) Cancelar(ctx context.Context, r dfe.CancelRequest) (dfe.EventResult, error) {
	s := f.next(sefazCall{method: "Cancelar", key: r.Key, cancel: r})
	return s.event, s.err
}

func (f *fakeSEFAZ) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var m []string
	for _, c := range f.calls {
		m = append(m, c.method)
	}
	return m
}

func (f *fakeSEFAZ) left() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.script)
}

type wfix struct {
	fixture
	sefaz  *fakeSEFAZ
	worker *emit.Worker
	now    time.Time
}

// setupWorker gives a test an account with docs/exemplos/emitente.json on
// série 1 and next number 7, a certificate, and a worker over a fake SEFAZ
// that follows script.
func setupWorker(t *testing.T, script ...step) *wfix {
	t.Helper()
	conn := dbtest.New(t)
	ctx := context.Background()
	st := emit.NewStore(conn)
	accounts := account.NewStore(conn)
	a, client := newClientAccount(t, conn, "11222333000181")

	var e dfe.Emitter
	readJSON(t, "../../docs/exemplos/emitente.json", &e)
	if err := st.PutEmitter(ctx, a, e, 1, 7, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	box, err := crypt.NewBox("k1", bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatalf("box: %v", err)
	}
	pfx, pass := dfetest.NewCert(t, a.CNPJ, now.AddDate(1, 0, 0))
	if _, err := account.UploadCertificate(ctx, accounts, box, a, pfx, pass, now); err != nil {
		t.Fatalf("certificate: %v", err)
	}

	w := &wfix{
		fixture: fixture{db: conn, st: st, acc: a, client: client},
		sefaz:   &fakeSEFAZ{t: t, script: script},
		now:     now,
	}
	w.worker = &emit.Worker{
		Store:    st,
		Accounts: accounts,
		Box:      box,
		Dial: func(cert *dfe.Certificate, env dfe.Env, uf int) (emit.SEFAZ, error) {
			if cert.CNPJ != a.CNPJ || env != a.Env || uf != a.UF {
				t.Errorf("dial with cert %s env %d uf %d", cert.CNPJ, env, uf)
			}
			return w.sefaz, nil
		},
		RespTec: dfe.RespTec{CNPJ: "11222333000181", Contact: "Fulano de Tal", Email: "suporte@example.com", Phone: "41999990000"},
		Now:     func() time.Time { return w.now },
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return w
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("Seeding error: %s: %s", path, err)
	}
}

// queue creates a valid note (docs/exemplos/nota.json) under idem.
func (w *wfix) queue(t *testing.T, idem string) emit.NFe {
	t.Helper()
	var n dfe.NoteInput
	readJSON(t, "../../docs/exemplos/nota.json", &n)
	got, created, err := w.st.Create(context.Background(), w.acc.ID, idem, "", n, 4825, w.now)
	if err != nil || !created {
		t.Fatalf("Seeding error: create %s: created %v, %v", idem, created, err)
	}
	return got
}

// run calls RunOnce at w.now and fails the test on an error.
func (w *wfix) run(t *testing.T) bool {
	t.Helper()
	ran, err := w.worker.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return ran
}

// runDue moves the clock to when the note is due and runs once.
func (w *wfix) runDue(t *testing.T, id uuid.UUID) {
	t.Helper()
	if n := w.get(t, id); n.NextTryAt.After(w.now) {
		w.now = n.NextTryAt
	}
	if !w.run(t) {
		t.Fatalf("run at %v: nothing to do", w.now)
	}
}

func authorized() dfe.AuthResult {
	return dfe.AuthResult{
		Outcome: dfe.OutcomeAuthorized, CStat: "100", Motivo: "Autorizado o uso da NF-e",
		Protocol: "141260000000001", At: now, ProcXML: []byte("<nfeProc/>"),
	}
}

func outcome(o dfe.Outcome, cStat, motivo string) dfe.AuthResult {
	return dfe.AuthResult{Outcome: o, CStat: cStat, Motivo: motivo}
}

func wantAuthorized(t *testing.T, w *wfix, id uuid.UUID) emit.NFe {
	t.Helper()
	got := w.get(t, id)
	if got.Status != emit.StatusAuthorized || string(got.ProcXML) != "<nfeProc/>" || got.Protocol != "141260000000001" ||
		got.LastCStat != "100" || got.Stuck {
		t.Errorf("note = %s cstat %s protocol %q proc %q stuck %v, want autorizada", got.Status, got.LastCStat,
			got.Protocol, got.ProcXML, got.Stuck)
	}
	return got
}

// =============================================================================

func TestWorkerAuthorizes(t *testing.T) {
	t.Parallel()
	w := setupWorker(t, step{method: "Autorizar", res: authorized()})
	n := w.queue(t, "pedido-1")

	if !w.run(t) {
		t.Fatal("run: nothing to do")
	}
	got := wantAuthorized(t, w, n.ID)
	if len(got.SignedXML) == 0 || got.Numero == nil || *got.Numero != 7 {
		t.Errorf("signed %d bytes, numero %v", len(got.SignedXML), got.Numero)
	}
	if e := w.emitter(t); e.NextNumber != 8 {
		t.Errorf("next_number = %d, want 8", e.NextNumber)
	}
	if calls := w.sefaz.calls; len(calls) != 1 || calls[0].key != got.Key {
		t.Errorf("calls = %+v, want one Autorizar of %s", calls, got.Key)
	}
	if w.run(t) {
		t.Error("second run found something to do")
	}
}

func TestWorkerSignedBeforeSend(t *testing.T) {
	t.Parallel()
	var w *wfix
	var n emit.NFe
	checked := false
	w = setupWorker(t, step{method: "Autorizar", res: authorized(), check: func(signed []byte) {
		checked = true
		var stored []byte
		if err := w.db.Get(&stored, `SELECT signed_xml FROM emit_nfes WHERE id = $1`, n.ID.String()); err != nil {
			t.Errorf("reading signed_xml: %v", err)
		}
		if len(stored) == 0 || !bytes.Equal(stored, signed) {
			t.Errorf("signed_xml in the database (%d bytes) is not what was sent (%d bytes)", len(stored), len(signed))
		}
	}})
	n = w.queue(t, "pedido-1")

	w.run(t)
	if !checked {
		t.Fatal("Autorizar was not called")
	}
	if err := dfe.VerifyEnveloped(w.get(t, n.ID).SignedXML); err != nil {
		t.Errorf("stored signature: %v", err)
	}
}

func TestWorkerTimeoutThenConsultaAuthorized(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", err: errors.New("context deadline exceeded")},
		step{method: "ConsultaProtocolo", res: authorized()},
	)
	n := w.queue(t, "pedido-1")

	w.run(t)
	mid := w.get(t, n.ID)
	if mid.Status != emit.StatusChecking || !mid.NextTryAt.Equal(w.now.Add(time.Minute)) || mid.Numero == nil {
		t.Fatalf("after the timeout = %s next %v numero %v, want verificando at +1min with the number", mid.Status, mid.NextTryAt, mid.Numero)
	}

	w.runDue(t, n.ID)
	got := wantAuthorized(t, w, n.ID)
	if m := w.sefaz.methods(); len(m) != 2 || m[0] != "Autorizar" || m[1] != "ConsultaProtocolo" {
		t.Errorf("calls = %v, want Autorizar once and then ConsultaProtocolo", m)
	}
	if k := w.sefaz.calls[1].key; k != got.Key {
		t.Errorf("consulta of %s, want %s", k, got.Key)
	}
	if e := w.emitter(t); e.NextNumber != 8 {
		t.Errorf("next_number = %d, want 8", e.NextNumber)
	}
}

func TestWorkerTimeoutThenNotFoundResends(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", err: errors.New("connection reset by peer")},
		step{method: "ConsultaProtocolo", res: outcome(dfe.OutcomeNotFound, "217", "NF-e não consta na base de dados da SEFAZ")},
		step{method: "Autorizar", res: authorized()},
	)
	n := w.queue(t, "pedido-1")

	w.run(t)
	w.runDue(t, n.ID)
	if mid := w.get(t, n.ID); mid.Status != emit.StatusSending {
		t.Fatalf("after 217 = %s, want enviando", mid.Status)
	}
	w.runDue(t, n.ID)

	wantAuthorized(t, w, n.ID)
	calls := w.sefaz.calls
	if len(calls) != 3 || calls[0].key != calls[2].key || !bytes.Equal(calls[0].signed, calls[2].signed) {
		t.Errorf("calls = %v; want the same key and XML in both Autorizar", w.sefaz.methods())
	}
}

func TestWorkerRejectedFreesNumber(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", res: outcome(dfe.OutcomeRejected, "225", "Rejeição: Falha no Schema XML")},
		step{method: "Autorizar", res: authorized()},
	)
	first := w.queue(t, "pedido-1")
	second := w.queue(t, "pedido-2")

	w.run(t)
	rej := w.get(t, first.ID)
	if rej.Status != emit.StatusRejected || rej.LastCStat != "225" || rej.LastMessage != "Rejeição: Falha no Schema XML" || rej.Stuck {
		t.Fatalf("first = %+v, want rejeitada", rej)
	}
	if e := w.emitter(t); e.NextNumber != 7 {
		t.Errorf("next_number after the rejection = %d, want 7", e.NextNumber)
	}

	w.run(t)
	got := wantAuthorized(t, w, second.ID)
	if got.Numero == nil || *got.Numero != 7 || got.Key == rej.Key {
		t.Errorf("second numero %v key %s; want 7 and a key other than %s", got.Numero, got.Key, rej.Key)
	}
}

// A note that dfe.Build refuses for its own problems, before it was ever
// signed, is rejeitada with them and does not spend its number: no SEFAZ
// call, and the next note takes the same number.
func TestWorkerBuildRefusedRejects(t *testing.T) {
	t.Parallel()
	w := setupWorker(t, step{method: "Autorizar", res: authorized()})
	var n dfe.NoteInput
	readJSON(t, "../../docs/exemplos/nota.json", &n)
	n.Items[0].CSOSN = "101" // Create skips the checks of Queue
	first, _, err := w.st.Create(context.Background(), w.acc.ID, "pedido-1", "", n, 4825, w.now)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	w.run(t)
	rej := w.get(t, first.ID)
	const prefix = "erro ao montar a nota: item 1: CSOSN 101"
	if rej.Status != emit.StatusRejected || !strings.HasPrefix(rej.LastMessage, prefix) || rej.LastCStat != "" ||
		rej.Stuck || rej.SignedXML != nil {
		t.Fatalf("note = %s %q cstat %q stuck %v, want rejeitada with %q...", rej.Status, rej.LastMessage, rej.LastCStat, rej.Stuck, prefix)
	}
	if m := w.sefaz.methods(); len(m) != 0 {
		t.Errorf("sefaz calls = %v, want none", m)
	}
	if e := w.emitter(t); e.NextNumber != 7 || e.BlockedReason != "" {
		t.Errorf("emitter next %d blocked %q, want 7 and not blocked", e.NextNumber, e.BlockedReason)
	}

	second := w.queue(t, "pedido-2")
	w.run(t)
	got := wantAuthorized(t, w, second.ID)
	if got.Numero == nil || *got.Numero != 7 {
		t.Errorf("second numero = %v, want 7", got.Numero)
	}
}

// What dfe.Build refuses about the emitter (here a série stored before the
// admin refused it) blocks the account, like a 539: the note goes back to
// the queue without its number, and nothing reaches SEFAZ.
func TestWorkerBuildEmitterBlocks(t *testing.T) {
	t.Parallel()
	w := setupWorker(t, step{method: "Autorizar", res: authorized()})
	var logs bytes.Buffer
	w.worker.Log = slog.New(slog.NewTextHandler(&logs, nil))
	if _, err := w.db.Exec(`UPDATE emitters SET serie = 890 WHERE account_id = $1`, w.acc.ID.String()); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	n := w.queue(t, "pedido-1")

	w.run(t)
	const reason = "emitente inválido: série 890 inválida: use de 0 a 889 (890 a 999 é reservada)"
	if e := w.emitter(t); e.BlockedReason != reason || e.NextNumber != 7 {
		t.Errorf("emitter = %q next %d, want %q and 7", e.BlockedReason, e.NextNumber, reason)
	}
	back := w.get(t, n.ID)
	if back.Status != emit.StatusQueued || back.Numero != nil || back.Attempts != 0 || back.LastMessage != reason {
		t.Errorf("note = %s numero %v attempts %d %q, want na_fila without number and the reason", back.Status, back.Numero, back.Attempts, back.LastMessage)
	}
	if m := w.sefaz.methods(); len(m) != 0 {
		t.Errorf("sefaz calls = %v, want none", m)
	}
	want := `level=ERROR msg="account emission blocked"`
	if !bytes.Contains(logs.Bytes(), []byte(want)) || !bytes.Contains(logs.Bytes(), []byte(reason)) {
		t.Errorf("log without %s and %s:\n%s", want, reason, &logs)
	}

	if _, err := w.db.Exec(`UPDATE emitters SET serie = 1, blocked_reason = '' WHERE account_id = $1`, w.acc.ID.String()); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	w.runDue(t, n.ID)
	if got := wantAuthorized(t, w, n.ID); got.Numero == nil || *got.Numero != 7 {
		t.Errorf("numero = %v, want 7", got.Numero)
	}
}

// Anything else dfe.Build refuses is folio's own failure: the note stays
// as it was, with the fixed message, and tries again after the wait.
func TestWorkerBuildInternalKeepsNote(t *testing.T) {
	t.Parallel()
	w := setupWorker(t)
	// A UF dfe does not know, in the emitter and in the note alike, so
	// only Build finds it.
	if _, err := w.db.Exec(`UPDATE emitters SET data = jsonb_set(data, '{address,uf}', '"XX"') WHERE account_id = $1`,
		w.acc.ID.String()); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	var n dfe.NoteInput
	readJSON(t, "../../docs/exemplos/nota.json", &n)
	n.Recipient.Address.UF = "XX"
	note, _, err := w.st.Create(context.Background(), w.acc.ID, "pedido-1", "", n, 4825, w.now)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	w.run(t)
	got := w.get(t, note.ID)
	if got.Status != emit.StatusSending || got.LastMessage != "erro ao montar a nota" || got.Numero == nil ||
		!got.NextTryAt.Equal(w.now.Add(time.Minute)) {
		t.Errorf("note = %s %q numero %v next %v, want enviando, the fixed message, the number and +1min",
			got.Status, got.LastMessage, got.Numero, got.NextTryAt)
	}
	if e := w.emitter(t); e.BlockedReason != "" {
		t.Errorf("emitter blocked %q, want not blocked", e.BlockedReason)
	}
}

func TestWorkerNumberUsedBlocks(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", res: outcome(dfe.OutcomeNumberUsed, "539", "Rejeição: Duplicidade de NF-e com diferença na Chave de Acesso")},
		step{method: "Autorizar", res: authorized()},
	)
	n := w.queue(t, "pedido-1")

	w.run(t)
	const reason = "número 7 já usado com outra chave; ajuste com folio admin emitente"
	if e := w.emitter(t); e.BlockedReason != reason || e.NextNumber != 7 {
		t.Errorf("emitter = %q next %d, want %q and 7", e.BlockedReason, e.NextNumber, reason)
	}
	back := w.get(t, n.ID)
	if back.Status != emit.StatusQueued || back.Numero != nil || back.Key != "" || back.SignedXML != nil || back.LastCStat != "539" {
		t.Errorf("note = %+v, want back in the queue without a number", back)
	}
	w.now = w.now.Add(time.Hour)
	if w.run(t) {
		t.Fatal("ran with the account blocked")
	}

	var e dfe.Emitter
	readJSON(t, "../../docs/exemplos/emitente.json", &e)
	if err := w.st.PutEmitter(context.Background(), w.acc, e, 1, 20, w.now); err != nil {
		t.Fatalf("put emitter: %v", err)
	}
	w.run(t)
	got := wantAuthorized(t, w, n.ID)
	if got.Numero == nil || *got.Numero != 20 {
		t.Errorf("numero = %v, want 20", got.Numero)
	}
	if e := w.emitter(t); e.NextNumber != 21 {
		t.Errorf("next_number = %d, want 21", e.NextNumber)
	}
}

// TestWorkerBlockLogged: the worker logs an error when the account's
// emission stops, by a 539 or by the last number of the série.
func TestWorkerBlockLogged(t *testing.T) {
	t.Parallel()

	t.Run("539", func(t *testing.T) {
		t.Parallel()
		w := setupWorker(t, step{method: "Autorizar", res: outcome(dfe.OutcomeNumberUsed, "539", "Rejeição: Duplicidade de NF-e com diferença na Chave de Acesso")})
		var logs bytes.Buffer
		w.worker.Log = slog.New(slog.NewTextHandler(&logs, nil))
		w.queue(t, "pedido-1")

		w.run(t)
		want := `level=ERROR msg="account emission blocked" nfe=`
		reason := `reason="número 7 já usado com outra chave; ajuste com folio admin emitente"`
		if !bytes.Contains(logs.Bytes(), []byte(want)) || !bytes.Contains(logs.Bytes(), []byte(reason)) {
			t.Errorf("log without %s and %s:\n%s", want, reason, &logs)
		}
	})

	t.Run("Exhausted", func(t *testing.T) {
		t.Parallel()
		w := setupWorker(t, step{method: "Autorizar", res: authorized()})
		var e dfe.Emitter
		readJSON(t, "../../docs/exemplos/emitente.json", &e)
		if err := w.st.PutEmitter(context.Background(), w.acc, e, 1, emit.MaxNumber, w.now); err != nil {
			t.Fatalf("Seeding error: %s", err)
		}
		var logs bytes.Buffer
		w.worker.Log = slog.New(slog.NewTextHandler(&logs, nil))
		w.queue(t, "pedido-1")

		w.run(t)
		if e := w.emitter(t); e.BlockedReason == "" {
			t.Fatalf("Seeding error: the account was not blocked")
		}
		want := `level=ERROR msg="account emission blocked" nfe=`
		reason := `reason="numeração esgotada; troque a série com folio admin emitente"`
		if !bytes.Contains(logs.Bytes(), []byte(want)) || !bytes.Contains(logs.Bytes(), []byte(reason)) {
			t.Errorf("log without %s and %s:\n%s", want, reason, &logs)
		}
	})
}

func TestWorkerUnavailableBacksOff(t *testing.T) {
	t.Parallel()
	w := setupWorker(t, step{method: "Autorizar", res: outcome(dfe.OutcomeUnavailable, "108", "Serviço Paralisado Momentaneamente")})
	n := w.queue(t, "pedido-1")

	w.run(t)
	got := w.get(t, n.ID)
	if got.Status != emit.StatusSending || !got.NextTryAt.Equal(w.now.Add(time.Minute)) || got.LastCStat != "108" || got.Stuck {
		t.Errorf("note = %s next %v cstat %s stuck %v, want enviando at %v", got.Status, got.NextTryAt, got.LastCStat, got.Stuck, w.now.Add(time.Minute))
	}
	if w.run(t) {
		t.Error("ran before the wait")
	}
}

func TestWorkerStuckAfterMax(t *testing.T) {
	t.Parallel()
	var script []step
	for range emit.MaxAttempts {
		script = append(script, step{method: "Autorizar", res: outcome(dfe.OutcomeUnavailable, "109", "Serviço Paralisado sem Previsão")})
	}
	w := setupWorker(t, script...)
	n := w.queue(t, "pedido-1")

	for i := range emit.MaxAttempts {
		w.runDue(t, n.ID)
		got := w.get(t, n.ID)
		if want := i+1 == emit.MaxAttempts; got.Stuck != want || got.Attempts != i+1 {
			t.Fatalf("after attempt %d: stuck %v attempts %d", i+1, got.Stuck, got.Attempts)
		}
		if want := w.now.Add(emit.Backoff[i] * time.Minute); !got.NextTryAt.Equal(want) {
			t.Errorf("attempt %d: next_try_at %v, want %v", i+1, got.NextTryAt, want)
		}
	}
	w.now = w.now.Add(24 * time.Hour)
	if w.run(t) {
		t.Error("a stuck note was taken again")
	}
	if got := w.get(t, n.ID); got.Status != emit.StatusSending {
		t.Errorf("stuck note = %s, want enviando", got.Status)
	}
}

func TestWorkerPending(t *testing.T) {
	t.Parallel()
	pending := outcome(dfe.OutcomePending, "103", "Lote recebido com sucesso")
	pending.Recibo = recibo
	w := setupWorker(t,
		step{method: "Autorizar", res: pending},
		step{method: "RetAutorizacao", res: authorized()},
	)
	n := w.queue(t, "pedido-1")

	w.run(t)
	if mid := w.get(t, n.ID); mid.Status != emit.StatusSending || mid.Recibo != recibo {
		t.Fatalf("after 103 = %s recibo %q, want enviando with %s", mid.Status, mid.Recibo, recibo)
	}
	w.runDue(t, n.ID)
	wantAuthorized(t, w, n.ID)
	if calls := w.sefaz.calls; len(calls) != 2 || calls[1].recibo != recibo {
		t.Errorf("calls = %+v, want RetAutorizacao with %s", w.sefaz.methods(), recibo)
	}
}

// TestWorkerReciboErrorChecksByKey: a receipt SEFAZ cannot answer about says
// nothing about the note, so it is asked by key; a 217 then sends it again,
// with Autorizar, not with the old receipt.
func TestWorkerReciboErrorChecksByKey(t *testing.T) {
	t.Parallel()
	pending := outcome(dfe.OutcomePending, "103", "Lote recebido com sucesso")
	pending.Recibo = recibo
	w := setupWorker(t,
		step{method: "Autorizar", res: pending},
		step{method: "RetAutorizacao", err: fmt.Errorf("NFeRetAutorizacao4: %w: lote 106", dfe.ErrRecibo)},
		step{method: "ConsultaProtocolo", err: fmt.Errorf("NFeConsultaProtocolo4: %w: 999", dfe.ErrConsulta)},
		step{method: "ConsultaProtocolo", res: outcome(dfe.OutcomeNotFound, "217", "NF-e não consta na base de dados da SEFAZ")},
		step{method: "Autorizar", res: authorized()},
	)
	n := w.queue(t, "pedido-1")

	w.run(t)
	w.runDue(t, n.ID)
	if mid := w.get(t, n.ID); mid.Status != emit.StatusChecking || mid.Numero == nil {
		t.Fatalf("after the receipt error = %s numero %v, want verificando with the number", mid.Status, mid.Numero)
	}
	w.runDue(t, n.ID)
	if mid := w.get(t, n.ID); mid.Status != emit.StatusChecking {
		t.Fatalf("after the consulta error = %s, want verificando", mid.Status)
	}
	w.runDue(t, n.ID)
	w.runDue(t, n.ID)

	wantAuthorized(t, w, n.ID)
	want := []string{"Autorizar", "RetAutorizacao", "ConsultaProtocolo", "ConsultaProtocolo", "Autorizar"}
	if got := w.sefaz.methods(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	if w.sefaz.left() != 0 {
		t.Errorf("%d answers left", w.sefaz.left())
	}
}

func TestWorkerDeniedKeepsXML(t *testing.T) {
	t.Parallel()
	denied := outcome(dfe.OutcomeDenied, "302", "Uso Denegado: Irregularidade fiscal do destinatário")
	denied.Protocol, denied.ProcXML = "141260000000002", []byte("<nfeProc denegada/>")
	w := setupWorker(t, step{method: "Autorizar", res: denied})
	n := w.queue(t, "pedido-1")

	w.run(t)
	got := w.get(t, n.ID)
	if got.Status != emit.StatusDenied || got.Protocol != denied.Protocol || string(got.ProcXML) != "<nfeProc denegada/>" || got.Stuck {
		t.Errorf("note = %s protocol %q proc %q, want denegada with the XML", got.Status, got.Protocol, got.ProcXML)
	}
	if e := w.emitter(t); e.NextNumber != 8 {
		t.Errorf("next_number = %d, want 8 (the number is used)", e.NextNumber)
	}
}

func TestWorkerCertMessageHidesDetail(t *testing.T) {
	t.Parallel()
	w := setupWorker(t)
	other, err := crypt.NewBox("k2", bytes.Repeat([]byte{4}, 32))
	if err != nil {
		t.Fatalf("box: %v", err)
	}
	w.worker.Box = other
	n := w.queue(t, "pedido-1")

	w.run(t)
	got := w.get(t, n.ID)
	if got.LastMessage != "certificado indisponível" || got.Status != emit.StatusSending || got.SignedXML != nil ||
		!got.NextTryAt.Equal(w.now.Add(time.Minute)) {
		t.Errorf("note = %s message %q next %v, want enviando, the fixed message and +1min", got.Status, got.LastMessage, got.NextTryAt)
	}
	if len(w.sefaz.calls) != 0 {
		t.Errorf("SEFAZ called: %v", w.sefaz.methods())
	}
}

// TestWorkerKeyMismatch: a built note whose key is not the reserved one is a
// bug; the note waits with a fixed message and is not sent.
func TestWorkerKeyMismatch(t *testing.T) {
	t.Parallel()
	w := setupWorker(t)
	n := w.queue(t, "pedido-1")
	c := w.claim(t, w.now)
	bad := c.NFe.Key[:43] + string(rune('0'+(c.NFe.Key[43]-'0'+1)%10))
	if _, err := w.db.Exec(`UPDATE emit_nfes SET key = $2, next_try_at = $3 WHERE id = $1`, n.ID.String(), bad, w.now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	w.run(t)
	got := w.get(t, n.ID)
	if got.LastMessage != "erro ao montar a nota" || got.Status != emit.StatusSending || got.SignedXML != nil ||
		!got.NextTryAt.Equal(w.now.Add(emit.Backoff[1]*time.Minute)) {
		t.Errorf("note = %s message %q next %v signed %d bytes", got.Status, got.LastMessage, got.NextTryAt, len(got.SignedXML))
	}
	if len(w.sefaz.calls) != 0 {
		t.Errorf("SEFAZ called: %v", w.sefaz.methods())
	}
}

// TestWorkerLostLease: a worker whose note was claimed again while SEFAZ
// answered (it overran the lease) does not overwrite the new claim. No
// transaction is open during the call, or the second claim would skip the
// locked account.
func TestWorkerLostLease(t *testing.T) {
	t.Parallel()
	var w *wfix
	var second emit.Claimed
	w = setupWorker(t, step{method: "Autorizar", res: authorized(), check: func([]byte) {
		c, ok, err := w.st.Claim(context.Background(), w.now.Add(emit.Lease+time.Second), emit.Lease)
		if err != nil || !ok {
			t.Errorf("second claim: ok %v, %v", ok, err)
		}
		second = c
	}})
	n := w.queue(t, "pedido-1")

	if !w.run(t) {
		t.Fatal("run: nothing to do")
	}
	got := w.get(t, n.ID)
	if got.Status != emit.StatusSending || got.Attempts != 2 || got.Seq != second.NFe.Seq || got.ProcXML != nil {
		t.Errorf("note = %s attempts %d seq %d proc %q; want the second claim's (seq %d)", got.Status, got.Attempts, got.Seq,
			got.ProcXML, second.NFe.Seq)
	}
	if e := w.emitter(t); e.NextNumber != 7 {
		t.Errorf("next_number = %d, want 7", e.NextNumber)
	}
}

// TestWorkerStuckLoggedAfterRecord: "note stuck" is what Record stored. A
// worker that lost the lease on its last attempt stored nothing, so it does
// not say the note is stuck.
func TestWorkerStuckLoggedAfterRecord(t *testing.T) {
	t.Parallel()
	down := errors.New("connection refused")

	// last leaves the note in verificando, one claim away from the last
	// attempt, and returns what the worker logs from then on.
	last := func(t *testing.T, w *wfix) (emit.NFe, *bytes.Buffer) {
		n := w.queue(t, "pedido-1")
		w.run(t)
		if _, err := w.db.Exec(`UPDATE emit_nfes SET attempts = $2 WHERE id = $1`, n.ID.String(), emit.MaxAttempts-1); err != nil {
			t.Fatalf("Seeding error: %s", err)
		}
		var logs bytes.Buffer
		w.worker.Log = slog.New(slog.NewTextHandler(&logs, nil))
		return n, &logs
	}

	t.Run("recorded", func(t *testing.T) {
		t.Parallel()
		w := setupWorker(t,
			step{method: "Autorizar", err: down},
			step{method: "ConsultaProtocolo", err: down},
		)
		n, logs := last(t, w)

		w.runDue(t, n.ID)
		if got := w.get(t, n.ID); !got.Stuck {
			t.Fatalf("note stuck %v attempts %d, want stuck", got.Stuck, got.Attempts)
		}
		if !bytes.Contains(logs.Bytes(), []byte("note stuck")) {
			t.Errorf("log without \"note stuck\":\n%s", logs)
		}
	})

	t.Run("lost", func(t *testing.T) {
		t.Parallel()
		var w *wfix
		w = setupWorker(t,
			step{method: "Autorizar", err: down},
			step{method: "ConsultaProtocolo", err: down, check: func([]byte) {
				if _, ok, err := w.st.Claim(context.Background(), w.now.Add(emit.Lease+time.Second), emit.Lease); err != nil || !ok {
					t.Errorf("second claim: ok %v, %v", ok, err)
				}
			}},
		)
		n, logs := last(t, w)

		w.runDue(t, n.ID)
		if got := w.get(t, n.ID); got.Stuck {
			t.Fatalf("the late worker's result was stored: stuck with attempts %d", got.Attempts)
		}
		if bytes.Contains(logs.Bytes(), []byte("note stuck")) {
			t.Errorf("log says \"note stuck\" for a result that was dropped:\n%s", logs)
		}
	})
}

// loseAnswer is a check for a scripted Autorizar: another run claims the
// note while SEFAZ answers, so the answer is dropped. The note stays in
// enviando with the signed XML and nothing about what SEFAZ said, as after a
// crash between the send and the Record.
func loseAnswer(t *testing.T, w **wfix) func([]byte) {
	return func([]byte) {
		f := *w
		if _, ok, err := f.st.Claim(context.Background(), f.now.Add(emit.Lease+time.Second), emit.Lease); err != nil || !ok {
			t.Errorf("second claim: ok %v, %v", ok, err)
		}
		f.now = f.now.Add(2*emit.Lease + 2*time.Second) // past the lease of that claim
	}
}

func wantCalls(t *testing.T, w *wfix, want ...string) {
	t.Helper()
	if got := w.sefaz.methods(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	if w.sefaz.left() != 0 {
		t.Errorf("%d answers left", w.sefaz.left())
	}
}

// TestWorkerSentBeforeAsksFirst: a note in enviando signed in an earlier
// round, with no answer stored, may be at SEFAZ. It is asked by key before
// any resend: a second Autorizar could be refused as a lot (656, 999) and
// free the number of a note that was authorized.
func TestWorkerSentBeforeAsksFirst(t *testing.T) {
	t.Parallel()

	t.Run("authorized", func(t *testing.T) {
		t.Parallel()
		var w *wfix
		w = setupWorker(t,
			step{method: "Autorizar", res: authorized(), check: loseAnswer(t, &w)},
			step{method: "ConsultaProtocolo", res: authorized()},
		)
		n := w.queue(t, "pedido-1")

		w.run(t)
		if mid := w.get(t, n.ID); mid.Status != emit.StatusSending || len(mid.SignedXML) == 0 || mid.LastCStat != "" {
			t.Fatalf("after the lost answer = %s signed %d bytes cstat %q, want enviando, signed, no answer", mid.Status, len(mid.SignedXML), mid.LastCStat)
		}
		w.run(t)

		got := wantAuthorized(t, w, n.ID)
		wantCalls(t, w, "Autorizar", "ConsultaProtocolo")
		if k := w.sefaz.calls[1].key; k != got.Key {
			t.Errorf("consulta of %s, want %s", k, got.Key)
		}
		if e := w.emitter(t); e.NextNumber != 8 {
			t.Errorf("next_number = %d, want 8", e.NextNumber)
		}
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		var w *wfix
		w = setupWorker(t,
			step{method: "Autorizar", res: authorized(), check: loseAnswer(t, &w)},
			step{method: "ConsultaProtocolo", res: outcome(dfe.OutcomeNotFound, "217", "NF-e não consta na base de dados da SEFAZ")},
			step{method: "Autorizar", res: authorized()},
		)
		n := w.queue(t, "pedido-1")

		w.run(t)
		w.run(t)
		if mid := w.get(t, n.ID); mid.Status != emit.StatusSending || mid.LastCStat != "217" {
			t.Fatalf("after 217 = %s cstat %q, want enviando 217", mid.Status, mid.LastCStat)
		}
		w.runDue(t, n.ID)

		wantAuthorized(t, w, n.ID)
		wantCalls(t, w, "Autorizar", "ConsultaProtocolo", "Autorizar")
		if c := w.sefaz.calls; !bytes.Equal(c[0].signed, c[2].signed) {
			t.Error("the resend is not the XML of the first send")
		}
	})

	t.Run("consulta fails", func(t *testing.T) {
		t.Parallel()
		var w *wfix
		w = setupWorker(t,
			step{method: "Autorizar", res: authorized(), check: loseAnswer(t, &w)},
			step{method: "ConsultaProtocolo", err: errors.New("connection reset by peer")},
		)
		n := w.queue(t, "pedido-1")

		w.run(t)
		w.run(t)
		if got := w.get(t, n.ID); got.Status != emit.StatusChecking || got.Numero == nil {
			t.Errorf("note = %s numero %v, want verificando with the number", got.Status, got.Numero)
		}
		wantCalls(t, w, "Autorizar", "ConsultaProtocolo")
	})
}

// TestWorkerUnavailableResends: 108 and 109 say SEFAZ did not take the
// note, so the next round sends it again without asking. That holds for one
// send only: the answer is forgotten before the resend, and a resend whose
// answer is lost is asked by key like any other.
func TestWorkerUnavailableResends(t *testing.T) {
	t.Parallel()
	for _, cStat := range []string{"108", "109"} {
		t.Run(cStat, func(t *testing.T) {
			t.Parallel()
			var w *wfix
			var n emit.NFe
			w = setupWorker(t,
				step{method: "Autorizar", res: outcome(dfe.OutcomeUnavailable, cStat, "Serviço Paralisado")},
				step{method: "Autorizar", res: authorized(), check: func(signed []byte) {
					var stored string
					if err := w.db.Get(&stored, `SELECT last_cstat FROM emit_nfes WHERE id = $1`, n.ID.String()); err != nil {
						t.Errorf("reading last_cstat: %v", err)
					}
					if stored != "" {
						t.Errorf("last_cstat during the resend = %q, want it forgotten", stored)
					}
					loseAnswer(t, &w)(signed)
				}},
				step{method: "ConsultaProtocolo", res: authorized()},
			)
			n = w.queue(t, "pedido-1")

			w.run(t)
			w.runDue(t, n.ID)
			w.run(t)

			wantAuthorized(t, w, n.ID)
			wantCalls(t, w, "Autorizar", "Autorizar", "ConsultaProtocolo")
		})
	}
}

// TestWorkerRecordsAfterCancel: a shutdown while SEFAZ answers still stores
// what is known. Without it the note would stay in enviando as if nothing
// had been sent.
func TestWorkerRecordsAfterCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := setupWorker(t, step{method: "Autorizar", err: context.Canceled, check: func([]byte) { cancel() }})
	n := w.queue(t, "pedido-1")

	if ran, err := w.worker.RunOnce(ctx); err != nil || !ran {
		t.Fatalf("run: ran %v, %v", ran, err)
	}
	if got := w.get(t, n.ID); got.Status != emit.StatusChecking || got.LastMessage != "falha de comunicação com a SEFAZ" {
		t.Errorf("note = %s message %q, want verificando with the transport message", got.Status, got.LastMessage)
	}
}

func TestWorkerDialMessageHidesDetail(t *testing.T) {
	t.Parallel()
	w := setupWorker(t)
	w.worker.Dial = func(*dfe.Certificate, dfe.Env, int) (emit.SEFAZ, error) {
		return nil, errors.New("x509: certificate signed by unknown authority")
	}
	n := w.queue(t, "pedido-1")

	w.run(t)
	got := w.get(t, n.ID)
	if got.LastMessage != "falha ao preparar a conexão com a SEFAZ" || got.Status != emit.StatusSending || got.SignedXML != nil ||
		!got.NextTryAt.Equal(w.now.Add(time.Minute)) {
		t.Errorf("note = %s message %q next %v, want enviando, the fixed message and +1min", got.Status, got.LastMessage, got.NextTryAt)
	}
}

// TestWorkerSkipsAccountWithoutValidCert: the notes of an account whose
// certificate expired or was deleted stay where they are, attempts
// untouched, until a certificate in date comes.
func TestWorkerSkipsAccountWithoutValidCert(t *testing.T) {
	t.Parallel()
	w := setupWorker(t, step{method: "Autorizar", res: authorized()})
	ctx := context.Background()
	n := w.queue(t, "pedido-1")

	start := w.now
	w.now = w.now.AddDate(1, 0, 1) // the certificate of setupWorker lasts a year
	if w.run(t) {
		t.Error("ran with the certificate expired")
	}
	w.now = start
	if err := w.worker.Accounts.DeleteCertificate(ctx, w.acc.ID); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	if w.run(t) {
		t.Error("ran without a certificate")
	}
	if got := w.get(t, n.ID); got.Status != emit.StatusQueued || got.Attempts != 0 || got.Numero != nil {
		t.Errorf("note = %s attempts %d numero %v, want na_fila untouched", got.Status, got.Attempts, got.Numero)
	}
	if len(w.sefaz.calls) != 0 {
		t.Errorf("SEFAZ called: %v", w.sefaz.methods())
	}

	pfx, pass := dfetest.NewCert(t, w.acc.CNPJ, w.now.AddDate(1, 0, 0))
	if _, err := account.UploadCertificate(ctx, w.worker.Accounts, w.worker.Box, w.acc, pfx, pass, w.now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	w.run(t)
	wantAuthorized(t, w, n.ID)
}

// TestWorkerMarksNotesWaitingForCert: the due notes of an account without
// a certificate in date get the reason as their message, once, with a new
// seq and their attempts and next try untouched, and the worker logs it
// once per account.
func TestWorkerMarksNotesWaitingForCert(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", err: errors.New("timeout")},
		step{method: "ConsultaProtocolo", res: authorized()},
		step{method: "Autorizar", res: authorized()},
	)
	ctx := context.Background()
	var logs bytes.Buffer
	w.worker.Log = slog.New(slog.NewTextHandler(&logs, nil))

	flying := w.queue(t, "pedido-1")
	w.run(t)
	queued := w.queue(t, "pedido-2")
	before := map[uuid.UUID]emit.NFe{flying.ID: w.get(t, flying.ID), queued.ID: w.get(t, queued.ID)}
	if before[flying.ID].Status != emit.StatusChecking {
		t.Fatalf("Seeding error: note = %s, want verificando", before[flying.ID].Status)
	}

	start := w.now
	w.now = w.now.AddDate(1, 0, 1) // the certificate of setupWorker lasts a year
	wantMarked := func(t *testing.T, message, log string) {
		t.Helper()
		logs.Reset()
		if w.run(t) {
			t.Error("ran without a certificate in date")
		}
		for id, b := range before {
			got := w.get(t, id)
			if got.LastMessage != message || got.Status != b.Status || got.Attempts != b.Attempts ||
				!got.NextTryAt.Equal(b.NextTryAt) || got.Seq <= b.Seq {
				t.Errorf("note = %s %q attempts %d next %v seq %d; want %s %q attempts %d next %v and seq above %d",
					got.Status, got.LastMessage, got.Attempts, got.NextTryAt, got.Seq,
					b.Status, message, b.Attempts, b.NextTryAt, b.Seq)
			}
			before[id] = got
		}
		want := fmt.Sprintf(`level=ERROR msg=%q account=%s`, log, w.acc.ID)
		if c := bytes.Count(logs.Bytes(), []byte(want)); c != 1 {
			t.Errorf("log has %d of %s, want 1:\n%s", c, want, &logs)
		}

		// Once marked, the notes are left alone.
		logs.Reset()
		w.run(t)
		for id, b := range before {
			if got := w.get(t, id); got.Seq != b.Seq {
				t.Errorf("seq = %d after the second run, want %d", got.Seq, b.Seq)
			}
		}
		if logs.Len() != 0 {
			t.Errorf("second run logged:\n%s", &logs)
		}
	}

	wantMarked(t, "certificado vencido", "certificate expired")

	w.now = start.Add(time.Hour)
	if err := w.worker.Accounts.DeleteCertificate(ctx, w.acc.ID); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	wantMarked(t, "certificado indisponível", "account without certificate")

	pfx, pass := dfetest.NewCert(t, w.acc.CNPJ, w.now.AddDate(1, 0, 0))
	if _, err := account.UploadCertificate(ctx, w.worker.Accounts, w.worker.Box, w.acc, pfx, pass, w.now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	w.run(t)
	wantAuthorized(t, w, flying.ID)
	w.run(t)
	wantAuthorized(t, w, queued.ID)
}

// TestWorkerInFlightWaitsForCert: a note already sent waits, without using
// its attempts, while the account has no certificate in date.
func TestWorkerInFlightWaitsForCert(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", err: errors.New("timeout")},
		step{method: "ConsultaProtocolo", res: authorized()},
	)
	n := w.queue(t, "pedido-1")
	w.run(t)
	if got := w.get(t, n.ID); got.Status != emit.StatusChecking {
		t.Fatalf("Seeding error: note = %s, want verificando", got.Status)
	}

	if err := w.worker.Accounts.DeleteCertificate(context.Background(), w.acc.ID); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	w.now = w.now.Add(time.Hour)
	if w.run(t) {
		t.Error("ran without a certificate")
	}
	if got := w.get(t, n.ID); got.Attempts != 1 {
		t.Errorf("attempts = %d, want 1", got.Attempts)
	}
}

// TestWorkerDuplicateChecksByKey: 204 says SEFAZ already has a note with
// this key. The note is not rejected: its protocol comes from the consulta.
func TestWorkerDuplicateChecksByKey(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", res: outcome(dfe.OutcomeDuplicate, "204", "Rejeição: Duplicidade de NF-e")},
		step{method: "ConsultaProtocolo", res: authorized()},
	)
	n := w.queue(t, "pedido-1")

	w.run(t)
	mid := w.get(t, n.ID)
	if mid.Status != emit.StatusChecking || mid.LastCStat != "204" || mid.Numero == nil {
		t.Fatalf("after 204 = %s cstat %q numero %v, want verificando 204 with the number", mid.Status, mid.LastCStat, mid.Numero)
	}
	if e := w.emitter(t); e.NextNumber != 7 {
		t.Errorf("next_number after 204 = %d, want 7", e.NextNumber)
	}

	w.runDue(t, n.ID)
	wantAuthorized(t, w, n.ID)
	wantCalls(t, w, "Autorizar", "ConsultaProtocolo")
}

// TestWorkerConsultaOtherKeepsChecking: a consulta that neither finds the
// protocol nor says the note is unknown leaves it in verificando.
func TestWorkerConsultaOtherKeepsChecking(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", err: errors.New("context deadline exceeded")},
		step{method: "ConsultaProtocolo", res: outcome(dfe.OutcomeUnavailable, "108", "Serviço Paralisado Momentaneamente")},
		step{method: "ConsultaProtocolo", res: outcome(dfe.OutcomeRejected, "226", "Rejeição: Código da UF do Emitente diverge da UF autorizadora")},
		step{method: "ConsultaProtocolo", res: authorized()},
	)
	n := w.queue(t, "pedido-1")

	w.run(t)
	for _, cStat := range []string{"108", "226"} {
		w.runDue(t, n.ID)
		if got := w.get(t, n.ID); got.Status != emit.StatusChecking || got.LastCStat != cStat || got.Numero == nil {
			t.Fatalf("after the consulta %s = %s cstat %q numero %v, want verificando with the number", cStat, got.Status, got.LastCStat, got.Numero)
		}
	}
	w.runDue(t, n.ID)
	wantAuthorized(t, w, n.ID)
	wantCalls(t, w, "Autorizar", "ConsultaProtocolo", "ConsultaProtocolo", "ConsultaProtocolo")
}

// TestWorkerLoop: Loop sends every note that is due in one pass, without
// waiting a tick between them, and returns when its context is done.
func TestWorkerLoop(t *testing.T) {
	t.Parallel()
	w := setupWorker(t,
		step{method: "Autorizar", res: authorized()},
		step{method: "Autorizar", res: authorized()},
	)
	first := w.queue(t, "pedido-1")
	second := w.queue(t, "pedido-2")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.worker.Loop(ctx, time.Hour) // only the first pass runs
	}()

	deadline := time.Now().Add(10 * time.Second)
	for w.sefaz.left() > 0 || w.get(t, second.ID).Status != emit.StatusAuthorized {
		if time.Now().After(deadline) {
			t.Fatalf("the loop did not send both notes: calls %v", w.sefaz.methods())
		}
		time.Sleep(10 * time.Millisecond)
	}
	wantAuthorized(t, w, first.ID)
	wantAuthorized(t, w, second.ID)

	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the loop did not stop when its context was done")
	}
}
