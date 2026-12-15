package emit

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
)

// Create queues a note for the account under idemKey without the checks
// of Queue, so the tests can set up any note. The same key with the
// same note and reference returns the stored note with created false; with
// anything different it returns ErrIdemConflict.
func (s *Store) Create(ctx context.Context, accountID uuid.UUID, idemKey, reference string, n dfe.NoteInput, totalCents int64, now time.Time) (NFe, bool, error) {
	body, hash, err := encodeNote(n, reference)
	if err != nil {
		return NFe{}, false, fmt.Errorf("create: %w", err)
	}
	nfe, created, err := s.create(ctx, accountID, idemKey, reference, body, hash, totalCents, now)
	if err != nil {
		return NFe{}, false, fmt.Errorf("create: %w", err)
	}
	return nfe, created, nil
}
