package emit

import (
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
)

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

// DANFECancelled says whether the DANFE of the note is drawn with the
// CANCELADA mark, or returns ErrNoDANFE. Only an authorized note has a
// DANFE, and it keeps it, stamped, after being cancelled; while the
// cancellation is not registered (cancelando) the note is still valid at
// SEFAZ and the DANFE has no mark. A denied note has a nfeProc but no DANFE.
func (n NFe) DANFECancelled() (bool, error) {
	if len(n.ProcXML) == 0 {
		return false, ErrNoDANFE
	}
	switch n.Status {
	case StatusAuthorized, StatusCancelling:
		return false, nil
	case StatusCancelled:
		return true, nil
	}
	return false, ErrNoDANFE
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

// CertWait is an account whose due notes wait for a certificate in date:
// one out of date when Expired, none otherwise.
type CertWait struct {
	AccountID uuid.UUID
	Expired   bool
}
