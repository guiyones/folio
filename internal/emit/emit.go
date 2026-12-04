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
)
