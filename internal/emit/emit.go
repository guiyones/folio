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

	ErrIdemConflict = errors.New("esta Idempotency-Key já foi usada com outro conteúdo")
	ErrNotFound     = errors.New("nota não encontrada")

	// ErrLost is returned by Record when the note was claimed again after
	// the claim the result comes from: the late worker lost the note.
	ErrLost = errors.New("a nota foi pega de novo por outra rodada")

	// ErrNotStuck is returned by Retry for a note that is not stuck.
	ErrNotStuck = errors.New("a nota não está parada")

	// ErrNoDANFE is returned by DANFEMark for a note that is neither
	// authorized nor cancelled.
	ErrNoDANFE = errors.New("a nota não tem DANFE")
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
