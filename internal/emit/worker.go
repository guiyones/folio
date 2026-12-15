package emit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/platform/crypt"
	"github.com/guiyones/folio/internal/platform/loop"
)

// Limits of the worker.
const (
	// Tick is how often Loop looks for notes due.
	Tick = 5 * time.Second

	// Lease is how long a claimed note stays with the worker that took it.
	Lease = 2 * time.Minute

	// MaxAttempts is how many claims a note, or an event, gets before it
	// is stuck and waits for an operator (Store.Retry).
	MaxAttempts = 10

	// recordTimeout bounds a Record, which runs even after a shutdown.
	recordTimeout = 10 * time.Second
)

// Backoff is the wait, in minutes, after the attempt of the same index
// (about 2 h in all).
var Backoff = []time.Duration{1, 2, 4, 8, 15, 15, 15, 15, 15, 15}

// Fixed messages stored on a note when folio itself failed. The full error
// goes only to the log, so the API never shows internal details.
const (
	msgCertUnavailable = "certificado indisponível"
	msgCertExpired     = "certificado vencido"
	msgDial            = "falha ao preparar a conexão com a SEFAZ"
	msgBuild           = "erro ao montar a nota"
	msgTransport       = "falha de comunicação com a SEFAZ"
)

// msgBadEmitter starts the reason of the block of an account whose emitter
// dfe.Build refuses, followed by what it refused.
const msgBadEmitter = "emitente inválido: "

// msgCancelNotSent starts the message of a cancellation that never left
// for SEFAZ, followed by why: what dfe refused in the request.
const msgCancelNotSent = "o folio não conseguiu montar o cancelamento: "

// SEFAZ is what the worker needs from dfe.Client.
type SEFAZ interface {
	Autorizar(ctx context.Context, signed []byte) (dfe.AuthResult, error)
	RetAutorizacao(ctx context.Context, signed []byte, recibo string) (dfe.AuthResult, error)
	ConsultaProtocolo(ctx context.Context, signed []byte, key string) (dfe.AuthResult, error)
	Cancelar(ctx context.Context, r dfe.CancelRequest) (dfe.EventResult, error)
}

// Dialer builds a SEFAZ client for a certificate, environment and UF.
type Dialer func(cert *dfe.Certificate, env dfe.Env, uf int) (SEFAZ, error)

// Worker sends the queued notes and events (cancellations) to SEFAZ, one
// claim at a time.
//
// No transaction is open while SEFAZ answers: Store.Claim commits the claim
// (and the reserved number) before returning, and each Store.Record or
// Store.RecordEvent is its own transaction. A worker that overran its lease
// gets ErrLost from them and leaves the note or the event to the worker
// that claimed it after.
type Worker struct {
	Store    *Store
	Accounts *account.Store
	Box      *crypt.Box
	Dial     Dialer
	RespTec  dfe.RespTec
	Now      func() time.Time
	Log      *slog.Logger
}

// Loop sends due notes every tick until ctx is done. Errors are logged and
// never stop the loop; after an error it waits for the next tick.
func (w *Worker) Loop(ctx context.Context, tick time.Duration) {
	loop.Run(ctx, tick, w.RunOnce, func(err error) { w.Log.Error("emit", "err", err) })
}

// RunOnce first stores why the due notes of the accounts without a
// certificate in date wait (Store.MarkWaitingForCert), logging each account
// once. Then it claims one note and takes it one step further: it builds and
// signs it, sends it, or asks SEFAZ about it. A note that may already be at
// SEFAZ is asked by key, never sent again blindly. When the claim is an
// event, it sends the cancellation (see runEvent). ran is false when nothing
// was due. SEFAZ answers and failures to reach it are recorded on the note
// or the event and are not errors; err reports what went wrong with folio
// itself, like the database.
func (w *Worker) RunOnce(ctx context.Context) (ran bool, err error) {
	now := w.Now()

	waits, err := w.Store.MarkWaitingForCert(ctx, now)
	if err != nil {
		return false, fmt.Errorf("run once: %w", err)
	}
	for _, cw := range waits {
		if cw.Expired {
			w.Log.Error("certificate expired", "account", cw.AccountID)
		} else {
			w.Log.Error("account without certificate", "account", cw.AccountID)
		}
	}

	c, found, err := w.Store.Claim(ctx, now, Lease)
	if err != nil || !found {
		return false, err
	}
	n := c.NFe
	if c.Event != nil {
		if err := w.runEvent(ctx, n, *c.Event, now); err != nil {
			return true, fmt.Errorf("run once: event[%s]: note[%s]: %w", c.Event.ID, n.ID, err)
		}
		return true, nil
	}
	log := w.Log.With("nfe", n.ID, "account", n.AccountID, "attempts", n.Attempts)

	res, err := w.step(ctx, c, now, log)
	switch {
	case errors.Is(err, ErrLost):
		return true, nil
	case err != nil:
		return true, fmt.Errorf("run once: note[%s]: %w", n.ID, err)
	}

	// The wait counts from the answer, not from the claim.
	res.ClaimSeq = n.ClaimSeq
	res.NextTryAt = w.Now().Add(wait(n.Attempts))
	res.Stuck = stuck(n, res.Status)
	switch err := w.record(ctx, n, res, log); {
	case errors.Is(err, ErrLost):
		return true, nil
	case err != nil:
		return true, fmt.Errorf("run once: note[%s]: %w", n.ID, err)
	}
	if res.Stuck && res.Numbering != Block {
		log.Error("note stuck", "message", res.Message)
	}
	if reason := blocks(c, res); reason != "" {
		log.Error("account emission blocked", "reason", reason, "serie", c.Emitter.Serie, "key", n.Key)
	}
	return true, nil
}

// blocks returns why recording res, from the claim c, stopped the
// account's emission, as Store.Record decides it: a Block, or the note
// that used the last number of the emitter's série. It is empty when the
// emission goes on.
func blocks(c Claimed, res Result) string {
	n := c.NFe
	switch {
	case res.Numbering == Block:
		return res.BlockReason
	case res.Numbering == AdvanceNumber && n.Serie != nil && n.Numero != nil &&
		*n.Serie == c.Emitter.Serie && *n.Numero >= MaxNumber:
		return msgExhausted
	}
	return ""
}

// step does the work of one claim and says what to record; RunOnce sets
// the wait, the fence and stuck. The error is ErrLost when the lease was
// lost on the way (already logged), or what went wrong with folio itself.
func (w *Worker) step(ctx context.Context, c Claimed, now time.Time, log *slog.Logger) (Result, error) {
	n := c.NFe

	cn, problem, err := w.connect(ctx, n.AccountID, now, log)
	if err != nil {
		return Result{}, err
	}
	if problem != "" {
		return Result{Status: n.Status, Message: problem}, nil
	}
	defer cn.close()
	a, cert, sefaz := cn.account, cn.cert, cn.sefaz

	signed := n.SignedXML
	fresh := len(signed) == 0
	if fresh {
		signed, err = w.sign(c, a, cert)
		var (
			emitter  *dfe.EmitterError
			problems dfe.Problems
		)
		switch {
		case errors.As(err, &emitter):
			// Every note of the account fails the same way: the account
			// stops, as for a 539, until the emitter is fixed. Never
			// signed, so the number is not used. RunOnce logs the block
			// once it is recorded.
			reason := msgBadEmitter + emitter.Error()
			return Result{Message: reason, Numbering: Block, BlockReason: reason}, nil
		case errors.As(err, &problems):
			// Never signed, so never at SEFAZ: the number is not used,
			// and the next note takes it. Building again fails the same way.
			log.Error("note refused when building", "err", err)
			return Result{Status: StatusRejected, Message: msgBuild + ": " + problems.Error()}, nil
		case err != nil:
			log.Error("building the note", "err", err)
			return Result{Status: n.Status, Message: msgBuild}, nil
		}
	}

	switch {
	case n.Status == StatusChecking:
		return w.check(ctx, sefaz, signed, n, log), nil
	case n.Recibo != "":
		return w.retrieve(ctx, sefaz, signed, n, log), nil
	case !fresh && !dfe.NotReceived(n.LastCStat):
		// Signed in an earlier round, and nothing stored says SEFAZ does
		// not have it: that round may have sent it and lost the answer.
		// It is asked by key before any resend.
		return w.check(ctx, sefaz, signed, n, log), nil
	}

	// What is stored before the send is what a round that never stores
	// the answer leaves behind. The signed XML, because from then on the
	// note may exist at SEFAZ, and only this XML matches it. And not the
	// answer that allowed this send, or the next round would send again
	// without asking.
	mark := Result{
		Status: n.Status, CStat: n.LastCStat, Message: n.LastMessage,
		NextTryAt: n.NextTryAt, Stuck: stuck(n, n.Status), ClaimSeq: n.ClaimSeq,
	}
	if fresh {
		mark.SignedXML = signed
	}
	if dfe.NotReceived(n.LastCStat) {
		mark.CStat, mark.Message = "", ""
	}
	if err := w.record(ctx, n, mark, log); err != nil {
		return Result{}, err
	}
	return w.send(ctx, sefaz, signed, n, log), nil
}

// conn is what a claim needs to talk to SEFAZ for its account.
type conn struct {
	account account.Account
	cert    *dfe.Certificate
	sefaz   SEFAZ
}

// close drops the idle connections of the client, when it keeps any.
func (c conn) close() {
	if cl, ok := c.sefaz.(interface{ CloseIdleConnections() }); ok {
		cl.CloseIdleConnections()
	}
}

// connect opens the certificate of the account and builds its SEFAZ
// client. problem is the fixed message to store when that cannot be done;
// the details go to the log. The caller closes the conn.
func (w *Worker) connect(ctx context.Context, accountID uuid.UUID, now time.Time, log *slog.Logger) (cn conn, problem string, err error) {
	// The account is read after the claim committed; what the claim used
	// of it (CNPJ and UF, read under the lock) never changes.
	a, err := w.Accounts.ByID(ctx, accountID)
	if err != nil {
		return conn{}, "", err
	}

	cert, problem, err := w.certificate(ctx, a, now, log)
	if err != nil || problem != "" {
		return conn{}, problem, err
	}

	sefaz, err := w.Dial(cert, a.Env, a.UF)
	if err != nil {
		log.Error("building sefaz client", "err", err)
		return conn{}, msgDial, nil
	}
	return conn{account: a, cert: cert, sefaz: sefaz}, "", nil
}

// certificate opens the account's certificate. problem is the fixed
// message to store when it cannot be used; the details go to the log.
func (w *Worker) certificate(ctx context.Context, a account.Account, now time.Time, log *slog.Logger) (*dfe.Certificate, string, error) {
	cert, stored, err := account.OpenUsable(ctx, w.Accounts, w.Box, a, now)
	switch {
	case errors.Is(err, account.ErrNoCertificate):
		log.Error("account without certificate")
		return nil, msgCertUnavailable, nil
	case errors.Is(err, account.ErrExpired):
		log.Error("certificate expired", "not_after", stored.NotAfter)
		return nil, msgCertExpired, nil
	case errors.Is(err, account.ErrCannotOpen):
		log.Error("opening certificate", "err", err)
		return nil, msgCertUnavailable, nil
	case err != nil:
		return nil, "", err
	}
	return cert, "", nil
}

// sign builds the note with what the claim reserved and signs it. What
// dfe.Build refuses comes as it returns it: a *dfe.EmitterError for the
// emitter, dfe.Problems for the note. A key other than the reserved one is
// a bug, and the note is not sent.
func (w *Worker) sign(c Claimed, a account.Account, cert *dfe.Certificate) ([]byte, error) {
	n := c.NFe
	if n.Serie == nil || n.Numero == nil || n.CNF == nil || n.IssuedAt == nil || n.Key == "" {
		return nil, fmt.Errorf("a nota não tem a reserva completa: série %v, número %v, cNF %v, emissão %v, chave %q",
			n.Serie, n.Numero, n.CNF, n.IssuedAt, n.Key)
	}

	built, err := dfe.Build(dfe.Issue{
		Env:     a.Env,
		Emitter: c.Emitter.Data,
		Serie:   *n.Serie,
		Numero:  int(*n.Numero),
		CNF:     *n.CNF,
		At:      *n.IssuedAt,
		Note:    n.Request,
		RespTec: w.RespTec,
	})
	if err != nil {
		return nil, fmt.Errorf("build: %w", err)
	}
	if built.Key != n.Key {
		return nil, fmt.Errorf("a nota montada tem a chave %s, e a reservada é %s", built.Key, n.Key)
	}

	signed, err := dfe.SignNFe(built, cert)
	if err != nil {
		return nil, fmt.Errorf("sign: %w", err)
	}
	return signed, nil
}

// send calls NFeAutorizacao4. A failure to talk to SEFAZ, or an answer that
// does not say what happened to the note, sends it to verificando: it may
// have been authorized.
func (w *Worker) send(ctx context.Context, sefaz SEFAZ, signed []byte, n NFe, log *slog.Logger) Result {
	r, err := sefaz.Autorizar(ctx, signed)
	if err != nil {
		log.Warn("autorizar", "err", err)
		return Result{Status: StatusChecking, Message: msgTransport}
	}
	return w.answer(r, n, log)
}

// retrieve asks for the receipt of a lot SEFAZ received. A receipt SEFAZ
// cannot answer about says nothing about the note: it is asked by key.
func (w *Worker) retrieve(ctx context.Context, sefaz SEFAZ, signed []byte, n NFe, log *slog.Logger) Result {
	r, err := sefaz.RetAutorizacao(ctx, signed, n.Recibo)
	if err != nil {
		log.Warn("retautorizacao", "recibo", n.Recibo, "err", err)
		return Result{Status: StatusChecking, Message: msgTransport}
	}
	return w.answer(r, n, log)
}

// answer turns the answer of NFeAutorizacao4 or NFeRetAutorizacao4 into a
// Result.
func (w *Worker) answer(r dfe.AuthResult, n NFe, log *slog.Logger) Result {
	log.Info("sefaz answered", "key", n.Key, "cstat", r.CStat, "motivo", r.Motivo)

	switch r.Outcome {
	case dfe.OutcomeAuthorized, dfe.OutcomeDenied:
		return final(r)
	case dfe.OutcomeRejected:
		return Result{Status: StatusRejected, CStat: r.CStat, Message: r.Motivo}
	case dfe.OutcomePending:
		return Result{Status: StatusSending, CStat: r.CStat, Message: r.Motivo, Recibo: r.Recibo}
	case dfe.OutcomeUnavailable:
		return Result{Status: StatusSending, CStat: r.CStat, Message: r.Motivo}
	case dfe.OutcomeNumberUsed:
		// RunOnce logs the block once it is recorded.
		reason := fmt.Sprintf("número %d já usado com outra chave; ajuste com folio admin emitente", *n.Numero)
		return Result{CStat: r.CStat, Message: reason, Numbering: Block, BlockReason: reason}
	default:
		// Duplicate, or anything that does not say what happened.
		return Result{Status: StatusChecking, CStat: r.CStat, Message: r.Motivo}
	}
}

// check asks SEFAZ about the note by its key.
func (w *Worker) check(ctx context.Context, sefaz SEFAZ, signed []byte, n NFe, log *slog.Logger) Result {
	r, err := sefaz.ConsultaProtocolo(ctx, signed, n.Key)
	if err != nil {
		log.Warn("consultaprotocolo", "key", n.Key, "err", err)
		return Result{Status: StatusChecking, Message: msgTransport}
	}
	log.Info("sefaz answered", "key", n.Key, "cstat", r.CStat, "motivo", r.Motivo)

	switch r.Outcome {
	case dfe.OutcomeAuthorized, dfe.OutcomeDenied:
		return final(r)
	case dfe.OutcomeCancelled:
		// Authorized, and cancelled outside folio while it was in doubt:
		// the number is used. CStat and Motivo are the ones of the
		// consulta; the nfeProc comes when the answer brings the protNFe
		// of the authorization, which dfe then wraps. Without it the note
		// is cancelada with no nfeProc, and the API says so in the 409 of
		// the XML and of the PDF.
		return Result{
			Status: StatusCancelled, CStat: r.CStat, Message: r.Motivo, Protocol: r.Protocol,
			ProcXML: r.ProcXML, Numbering: AdvanceNumber,
		}
	case dfe.OutcomeNotFound:
		// SEFAZ does not have it: the next round sends it again, with the
		// same key (see dfe.NotReceived).
		return Result{Status: StatusSending, CStat: r.CStat, Message: r.Motivo}
	default:
		return Result{Status: StatusChecking, CStat: r.CStat, Message: r.Motivo}
	}
}

// final is the Result of an authorized or denied note: the number is used
// and the nfeProc is kept either way.
func final(r dfe.AuthResult) Result {
	status := StatusAuthorized
	if r.Outcome == dfe.OutcomeDenied {
		status = StatusDenied
	}
	return Result{
		Status: status, CStat: r.CStat, Message: r.Motivo, Protocol: r.Protocol,
		ProcXML: r.ProcXML, Numbering: AdvanceNumber,
	}
}

// record stores r. A lost lease is logged at warn and returned as ErrLost.
// A ctx that is done does not stop it: at shutdown what SEFAZ answered, or
// that the note may have been sent, is still stored.
func (w *Worker) record(ctx context.Context, n NFe, r Result, log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()

	err := w.Store.Record(ctx, n.ID, r, w.Now())
	if errors.Is(err, ErrLost) {
		log.Warn("note claimed again by another run; result dropped", "status", r.Status, "cstat", r.CStat)
	}
	return err
}

// wait is the Backoff after the given attempt.
func wait(attempts int) time.Duration {
	i := min(max(attempts, 1), len(Backoff)) - 1
	return Backoff[i] * time.Minute
}

// stuck reports whether a note in status after the claim n came from waits
// for an operator: it used all its attempts and is still not final.
func stuck(n NFe, status Status) bool {
	switch status {
	case StatusAuthorized, StatusDenied, StatusRejected, StatusCancelled:
		return false
	}
	return n.Attempts >= MaxAttempts
}

// =============================================================================

// runEvent sends the cancellation ev of the note n and records what SEFAZ
// said. Registered (135, 155): the event is homologado and the note
// cancelada. Refused, or never sent because folio could not build it: the
// event is recusado, with the reason, and the note is autorizada again; after the first try, only once the consulta shows
// the note still authorized (see confirm). Anything that does not
// say which of the two happened (no answer, SEFAZ down, a lot refused as a
// whole, a duplicate the consulta does not confirm) leaves the event in
// the queue for another try after the Backoff, and stuck once it used
// MaxAttempts. The error is what went wrong with folio itself; a lost
// lease is not one.
func (w *Worker) runEvent(ctx context.Context, n NFe, ev Event, now time.Time) error {
	log := w.Log.With("event", ev.ID, "nfe", n.ID, "account", n.AccountID, "attempts", ev.Attempts)

	u, err := w.cancel(ctx, n, ev, now, log)
	if err != nil {
		return err
	}

	// The wait counts from the answer, not from the claim.
	u.ClaimSeq = ev.ClaimSeq
	u.NextTryAt = w.Now().Add(wait(ev.Attempts))
	u.Stuck = u.Status == EventQueued && ev.Attempts >= MaxAttempts

	// As in record: a ctx that is done does not stop it.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	switch err := w.Store.RecordEvent(rctx, ev.ID, u, w.Now()); {
	case errors.Is(err, ErrLost):
		log.Warn("event claimed again by another run; result dropped", "status", u.Status, "cstat", u.CStat)
		return nil
	case err != nil:
		return err
	}
	if u.Stuck {
		log.Error("event stuck", "message", u.Message)
	}
	return nil
}

// cancel calls NFeRecepcaoEvento4 with the cancellation and says what to
// record; runEvent sets the wait and the fence.
func (w *Worker) cancel(ctx context.Context, n NFe, ev Event, now time.Time, log *slog.Logger) (EventUpdate, error) {
	waiting := func(cStat, message string) EventUpdate {
		return EventUpdate{Status: EventQueued, CStat: cStat, Message: message}
	}

	cn, problem, err := w.connect(ctx, n.AccountID, now, log)
	if err != nil {
		return EventUpdate{}, err
	}
	if problem != "" {
		return waiting("", problem), nil
	}
	defer cn.close()

	r, err := cn.sefaz.Cancelar(ctx, dfe.CancelRequest{
		CNPJ: cn.account.CNPJ, Key: n.Key, Protocol: n.Protocol, Justification: ev.Justification, At: now,
	})
	var (
		rejected *dfe.RejectedError
		notSent  *dfe.NotSentError
	)
	switch {
	case errors.As(err, &notSent):
		// It never left folio, and the same request fails the same way:
		// there is nothing to wait for, and at the first try no doubt
		// about the note.
		log.Error("cancelar: not sent", "key", n.Key, "err", err)
		if ev.Attempts > 1 {
			// An earlier try may have registered the event.
			return w.confirm(ctx, cn.sefaz, n, "", msgCancelNotSent+notSent.Error(), EventRefused, log), nil
		}
		return EventUpdate{Status: EventRefused, Message: msgCancelNotSent + notSent.Error()}, nil

	case errors.As(err, &rejected):
		log.Info("sefaz answered", "key", n.Key, "cstat", rejected.CStat, "motivo", rejected.Motivo)
		switch rejected.Outcome {
		case dfe.EventOutcomeUnanswered:
			// Nothing was said about the event.
			return waiting(rejected.CStat, rejected.Motivo), nil
		case dfe.EventOutcomeAlready:
			return w.confirm(ctx, cn.sefaz, n, rejected.CStat, rejected.Motivo, EventQueued, log), nil
		}
		if ev.Attempts > 1 {
			return w.confirm(ctx, cn.sefaz, n, rejected.CStat, rejected.Motivo, EventRefused, log), nil
		}
		return EventUpdate{Status: EventRefused, CStat: rejected.CStat, Message: rejected.Motivo}, nil

	case err != nil:
		// It may have reached SEFAZ: the next try gets a duplicate, and
		// then the note is asked by key.
		log.Warn("cancelar", "key", n.Key, "err", err)
		return waiting("", msgTransport), nil
	}

	log.Info("sefaz answered", "key", n.Key, "cstat", r.CStat, "motivo", r.Motivo)
	if r.Outcome == dfe.EventOutcomeAlready {
		return w.confirm(ctx, cn.sefaz, n, r.CStat, r.Motivo, EventQueued, log), nil
	}
	return EventUpdate{Status: EventRegistered, CStat: r.CStat, Message: r.Motivo, Protocol: r.Protocol, XML: r.XML}, nil
}

// confirm asks SEFAZ about the note by key after an answer to the
// cancellation (cStat, motivo) that does not say, alone, whether the note
// is cancelled.
//
// One kind says the event or the cancellation is already there, but brings
// no receipt (573, 218). The other is a refusal that is not the answer to
// the first try: an earlier try may have registered the event and lost the
// answer, and then the refusal is about a second event (501 for the new
// dhEvento, for example).
//
// If the note shows as cancelled the event is registered, with the cStat
// and the reason of the consulta and without XML: SEFAZ gave the
// procEventoNFe to the round that lost it. If it shows as authorized the
// event gets authorized, the status the caller chose for that: EventRefused
// when the answer was a refusal, which then stands, and EventQueued when it
// was a duplicate, sent again. Anything else says neither, and the event
// waits with that answer.
func (w *Worker) confirm(ctx context.Context, sefaz SEFAZ, n NFe, cStat, motivo string, authorized EventStatus, log *slog.Logger) EventUpdate {
	r, err := sefaz.ConsultaProtocolo(ctx, n.SignedXML, n.Key)
	if err != nil {
		log.Warn("consultaprotocolo", "key", n.Key, "err", err)
		return EventUpdate{Status: EventQueued, CStat: cStat, Message: msgTransport}
	}
	log.Info("sefaz answered", "key", n.Key, "cstat", r.CStat, "motivo", r.Motivo)

	switch r.Outcome {
	case dfe.OutcomeCancelled:
		return EventUpdate{Status: EventRegistered, CStat: r.CStat, Message: r.Motivo}
	case dfe.OutcomeAuthorized:
		return EventUpdate{Status: authorized, CStat: cStat, Message: motivo}
	}
	return EventUpdate{Status: EventQueued, CStat: cStat, Message: motivo}
}
