// Package emit issues NF-e for an account: the emitter data, the numbering
// and the queue of notes waiting for SEFAZ.
package emit

import (
	"errors"
	"fmt"
)

// Errors returned by the emit store.
var (
	ErrNoEmitter = errors.New("a conta não tem dados de emitente")
	ErrInvalid   = errors.New("emitente inválido")

	// ErrNoCertificate is returned by Queue for an account without a
	// certificate in date: no note of it could be signed.
	ErrNoCertificate = errors.New("a conta não tem certificado válido (ausente ou vencido); a emissão volta quando um novo certificado for enviado")

	// ErrBlocked is what a BlockedError is: the account's emission stopped
	// until an operator fixes the numbering.
	ErrBlocked = errors.New("emissão parada")

	ErrIdemConflict = errors.New("esta Idempotency-Key já foi usada com outro conteúdo")
	ErrNotFound     = errors.New("nota não encontrada")

	// ErrLost is returned by Record and RecordEvent when the note or the
	// event was claimed again after the claim the result comes from: the
	// late worker lost it.
	ErrLost = errors.New("a nota foi pega de novo por outra rodada")

	// ErrNotStuck is returned by Retry for a note that is not stuck and
	// has no stuck event.
	ErrNotStuck = errors.New("a nota não está parada")

	// ErrNoDANFE is returned by DANFECancelled for a note that was never
	// authorized.
	ErrNoDANFE = errors.New("a nota não tem DANFE")

	// ErrNotCancellable is returned by RequestCancel for a note that is
	// not in autorizada.
	ErrNotCancellable = errors.New("só nota autorizada pode ser cancelada")

	// Errors of CleanJustification.
	ErrJustificationLength = errors.New("a justificativa precisa ter de 15 a 255 caracteres")
	ErrJustificationChars  = errors.New("a justificativa tem caractere que a SEFAZ não aceita; use só letras, números e pontuação comuns, sem quebra de linha")
)

// NoteInFlightError is returned by PutEmitter when the série or the next
// number would change while the note Numero of Serie is in enviando or
// verificando: that note holds its number.
type NoteInFlightError struct {
	Serie  int
	Numero int64
}

func (e *NoteInFlightError) Error() string {
	return fmt.Sprintf("a nota %d da série %d ainda está em andamento; espere ela terminar para trocar série ou número", e.Numero, e.Serie)
}

// NumberUsedError is returned by PutEmitter when the next number is not
// above Numero, the highest number folio already used in Serie. When that
// is MaxNumber the série has no number left.
type NumberUsedError struct {
	Serie  int
	Numero int64
}

func (e *NumberUsedError) Error() string {
	if e.Numero >= MaxNumber {
		return fmt.Sprintf("a série %d chegou ao último número; troque a série", e.Serie)
	}
	return fmt.Sprintf("o número %d da série %d já foi usado pelo folio; o próximo precisa ser %d ou mais", e.Numero, e.Serie, e.Numero+1)
}

// BlockedError is returned by Queue for an account whose emission stopped
// (Emitter.BlockedReason). It is ErrBlocked, and says why.
type BlockedError struct {
	Reason string
}

func (e *BlockedError) Error() string {
	return ErrBlocked.Error() + ": " + e.Reason
}

// Unwrap makes errors.Is(err, ErrBlocked) true.
func (e *BlockedError) Unwrap() error {
	return ErrBlocked
}
