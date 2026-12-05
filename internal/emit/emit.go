// Package emit issues NF-e for an account: the emitter data, the numbering
// and the queue of notes waiting for SEFAZ.
package emit

import "errors"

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
)
