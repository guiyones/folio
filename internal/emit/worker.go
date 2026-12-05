package emit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/platform/crypt"
)

// Limits of the worker.
const (
	// Tick is how often Loop looks for notes due.
	Tick = 5 * time.Second

	// Lease is how long a claimed note stays with the worker that took it.
	Lease = 2 * time.Minute

	// MaxAttempts is how many claims a note gets before it is stuck and
	// waits for an operator (Store.Retry).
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

// SEFAZ is what the worker needs from dfe.Client.
type SEFAZ interface {
	Autorizar(ctx context.Context, signed []byte) (dfe.AuthResult, error)
	RetAutorizacao(ctx context.Context, signed []byte, recibo string) (dfe.AuthResult, error)
	ConsultaProtocolo(ctx context.Context, signed []byte, key string) (dfe.AuthResult, error)
}

// Dialer builds a SEFAZ client for a certificate, environment and UF.
type Dialer func(cert *dfe.Certificate, env dfe.Env, uf int) (SEFAZ, error)

// Worker sends the queued notes to SEFAZ, one claim at a time.
//
// No transaction is open while SEFAZ answers: Store.Claim commits the claim
// (and the reserved number) before returning, and each Store.Record is its
// own transaction. A worker that overran its lease gets ErrLost from Record
// and leaves the note to the worker that claimed it after.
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
	t := time.NewTicker(tick)
	defer t.Stop()

	for {
		for ctx.Err() == nil {
			ran, err := w.RunOnce(ctx)
			if err != nil {
				w.Log.Error("emit", "err", err)
				break
			}
			if !ran {
				break
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunOnce claims one note and takes it one step further: it builds and
// signs it, sends it, or asks SEFAZ about it. A note that may already be at
// SEFAZ is asked by key, never sent again blindly. ran is false when no note was
// due. SEFAZ answers and failures to reach it are recorded on the note and
// are not errors; err reports what went wrong with folio itself, like the
// database.
func (w *Worker) RunOnce(ctx context.Context) (ran bool, err error) {
	now := w.Now()

	c, found, err := w.Store.Claim(ctx, now, Lease)
	if err != nil || !found {
		return false, err
	}
	n := c.NFe
	log := w.Log.With("nfe", n.ID, "account", n.AccountID, "attempts", n.Attempts)

	res, err := w.step(ctx, c, now, log)
	switch {
	case errors.Is(err, ErrLost):
		return true, nil
	case err != nil:
		return true, fmt.Errorf("note %s: %w", n.ID, err)
	}

	// The wait counts from the answer, not from the claim.
	res.ClaimSeq = n.ClaimSeq
	res.NextTryAt = w.Now().Add(wait(n.Attempts))
	res.Stuck = stuck(n, res.Status)
	switch err := w.record(ctx, n, res, log); {
	case errors.Is(err, ErrLost):
		return true, nil
	case err != nil:
		return true, fmt.Errorf("note %s: %w", n.ID, err)
	}
	if res.Stuck && res.Numbering != Block {
		log.Error("nota parada", "message", res.Message)
	}
	return true, nil
}

// step does the work of one claim and says what to record; RunOnce sets
// the wait, the fence and stuck. The error is ErrLost when the lease was
// lost on the way (already logged), or what went wrong with folio itself.
func (w *Worker) step(ctx context.Context, c Claimed, now time.Time, log *slog.Logger) (Result, error) {
	n := c.NFe

	// The account is read after the claim committed; what the claim used
	// of it (CNPJ and UF, read under the lock) never changes.
	a, err := w.Accounts.ByID(ctx, n.AccountID)
	if err != nil {
		return Result{}, err
	}

	cert, problem, err := w.certificate(ctx, a, now, log)
	if err != nil {
		return Result{}, err
	}
	if problem != "" {
		return Result{Status: n.Status, Message: problem}, nil
	}

	sefaz, err := w.Dial(cert, a.Env, a.UF)
	if err != nil {
		log.Error("building sefaz client", "err", err)
		return Result{Status: n.Status, Message: msgDial}, nil
	}
	if cl, ok := sefaz.(interface{ CloseIdleConnections() }); ok {
		defer cl.CloseIdleConnections()
	}

	signed := n.SignedXML
	fresh := len(signed) == 0
	if fresh {
		if signed, err = w.sign(c, a, cert); err != nil {
			log.Error("building the note", "err", err)
			return Result{Status: n.Status, Message: msgBuild}, nil
		}
	}

	switch {
	case n.Status == StatusChecking:
		return w.check(ctx, sefaz, signed, n, log), nil
	case n.Recibo != "":
		return w.retrieve(ctx, sefaz, signed, n, log), nil
	case !fresh && !notReceived(n.LastCStat):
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
	if notReceived(n.LastCStat) {
		mark.CStat, mark.Message = "", ""
	}
	if err := w.record(ctx, n, mark, log); err != nil {
		return Result{}, err
	}
	return w.send(ctx, sefaz, signed, n, log), nil
}

// notReceived reports whether cStat, the last answer stored on a note in
// enviando, says SEFAZ does not have the note: the consulta did not find it
// (217) or the service refused the lot because it is down (108, 109).
func notReceived(cStat string) bool {
	switch cStat {
	case "217", "108", "109":
		return true
	}
	return false
}

// certificate opens the account's certificate. problem is the fixed
// message to store when it cannot be used; the details go to the log.
func (w *Worker) certificate(ctx context.Context, a account.Account, now time.Time, log *slog.Logger) (*dfe.Certificate, string, error) {
	stored, err := w.Accounts.Certificate(ctx, a.ID)
	switch {
	case errors.Is(err, account.ErrNoCertificate):
		log.Error("account without certificate")
		return nil, msgCertUnavailable, nil
	case err != nil:
		return nil, "", err
	}
	if stored.Expired(now) {
		log.Error("certificate expired", "not_after", stored.NotAfter)
		return nil, msgCertExpired, nil
	}

	cert, err := account.OpenCertificate(a, stored, w.Box)
	if err != nil {
		log.Error("opening certificate", "err", err)
		return nil, msgCertUnavailable, nil
	}
	return cert, "", nil
}

// sign builds the note with what the claim reserved and signs it. A key
// other than the reserved one is a bug, and the note is not sent.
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
		reason := fmt.Sprintf("número %d já usado com outra chave; ajuste com folio admin emitente", *n.Numero)
		log.Error("number used with another key", "numero", *n.Numero, "key", n.Key)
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
	case dfe.OutcomeNotFound:
		// SEFAZ does not have it: the next round sends it again, with the
		// same key (see notReceived).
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
	case StatusAuthorized, StatusDenied, StatusRejected:
		return false
	}
	return n.Attempts >= MaxAttempts
}
