package dfe

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Sizes of xJust (TJust), the reason of a cancellation.
const (
	minJustification = 15
	maxJustification = 255
)

// cStatAlreadyCancelled refuses a cancellation because the note is already
// cancelled at SEFAZ.
const cStatAlreadyCancelled = "218"

// protocolRE matches nProt, the 15 digits of an authorization protocol.
var protocolRE = regexp.MustCompile(`^[0-9]{15}$`)

// CancelRequest is the cancellation of one authorized note. CNPJ is the
// emitter, Key the note, Protocol the nProt of its authorization and
// Justification why it is cancelled: 15 to 255 characters SEFAZ accepts,
// without spaces at the ends. At is when the event happens (dhEvento).
type CancelRequest struct {
	CNPJ, Key, Protocol, Justification string
	At                                 time.Time
}

// Cancelar sends the cancellation (event 110111) of the note r.Key to the
// authorizer of the emitter's state, not to the Ambiente Nacional. 135 and
// 155 (accepted after the deadline) are success, with the procEventoNFe in
// XML; 573 gives EventOutcomeAlready, the event was already there. Any other answer,
// such as 501 (deadline over), is a *RejectedError, whose Outcome tells a
// refusal from a service that is down and from 218, the note is already
// cancelled. An invalid request, a Client without authorizer or a signature
// that fails comes back as a *NotSentError, before SEFAZ is called.
func (c *Client) Cancelar(ctx context.Context, r CancelRequest) (EventResult, error) {
	if c.auth == nil {
		return EventResult{}, &NotSentError{Err: ErrNoAuthorizer}
	}
	if !protocolRE.MatchString(r.Protocol) {
		return EventResult{}, notSent("protocolo %q precisa ter 15 dígitos", r.Protocol)
	}
	if err := CheckJustification(r.Justification); err != nil {
		return EventResult{}, &NotSentError{Err: err}
	}
	if r.At.IsZero() {
		return EventResult{}, notSent("data do cancelamento ausente")
	}

	return c.sendEvent(ctx, c.auth.RecepcaoEvento, event{
		orgao: c.auth.UF,
		cnpj:  r.CNPJ,
		key:   r.Key,
		tipo:  EventCancel,
		at:    r.At,
		det: `<descEvento>Cancelamento</descEvento><nProt>` + r.Protocol + `</nProt>` +
			`<xJust>` + escapeText(r.Justification) + `</xJust>`,
		ok:   []string{CStatEventoLate},
		done: []string{cStatAlreadyCancelled},
	})
}

// What CheckJustification finds wrong in a justification.
var (
	ErrJustificationSpace  = errors.New("justificativa com espaço no começo ou no fim")
	ErrJustificationChars  = errors.New("justificativa com caractere não aceito pela SEFAZ")
	ErrJustificationLength = fmt.Errorf("justificativa fora do tamanho, de %d a %d caracteres", minJustification, maxJustification)
)

// CheckJustification checks s, the reason of a cancellation, against TJust:
// no space at the ends (ErrJustificationSpace), only characters SEFAZ
// accepts (ErrJustificationChars) and 15 to 255 of them
// (ErrJustificationLength). It refuses, instead of fixing, so that what the
// caller keeps is what SEFAZ got.
func CheckJustification(s string) error {
	if s != strings.TrimSpace(s) {
		return ErrJustificationSpace
	}
	for _, r := range s {
		if !sefazRune(r) {
			return fmt.Errorf("%w: %q", ErrJustificationChars, r)
		}
	}
	if n := utf8.RuneCountInString(s); n < minJustification || n > maxJustification {
		return fmt.Errorf("%w: tem %d", ErrJustificationLength, n)
	}
	return nil
}
