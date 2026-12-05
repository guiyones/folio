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
// XML; 573 gives Duplicate, the event was already there. Any other answer,
// such as 501 (deadline over), is a *RejectedError. An invalid request
// comes back as an error before SEFAZ is called.
func (c *Client) Cancelar(ctx context.Context, r CancelRequest) (EventResult, error) {
	if c.auth == nil {
		return EventResult{}, ErrNoAuthorizer
	}
	if !protocolRE.MatchString(r.Protocol) {
		return EventResult{}, fmt.Errorf("protocolo %q precisa ter 15 dígitos", r.Protocol)
	}
	if err := checkJustification(r.Justification); err != nil {
		return EventResult{}, err
	}
	if r.At.IsZero() {
		return EventResult{}, errors.New("data do cancelamento ausente")
	}

	return c.sendEvent(ctx, c.auth.RecepcaoEvento, event{
		orgao: c.auth.UF,
		cnpj:  r.CNPJ,
		key:   r.Key,
		tipo:  EventCancel,
		at:    r.At,
		det: `<descEvento>Cancelamento</descEvento><nProt>` + r.Protocol + `</nProt>` +
			`<xJust>` + escapeText(r.Justification) + `</xJust>`,
		ok: []string{CStatEventoLate},
	})
}

// checkJustification checks s against TJust. It refuses, instead of
// fixing, so that what the caller keeps is what SEFAZ got.
func checkJustification(s string) error {
	if s != strings.TrimSpace(s) {
		return errors.New("justificativa com espaço no começo ou no fim")
	}
	for _, r := range s {
		if !sefazRune(r) {
			return fmt.Errorf("justificativa: caractere não aceito pela SEFAZ: %q", r)
		}
	}
	if n := utf8.RuneCountInString(s); n < minJustification || n > maxJustification {
		return fmt.Errorf("justificativa com %s (de %d a %d)", plural(n, "caractere", "caracteres"), minJustification, maxJustification)
	}
	return nil
}
