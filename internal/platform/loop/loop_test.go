package loop_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/guiyones/folio/internal/platform/loop"
)

// Run drains what is due, stops at an error until the next tick, and
// returns when ctx is done.
func TestRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Two runs, an error, then nothing due until the test ends.
	answers := []error{nil, nil, errors.New("banco fora")}
	var calls int
	var failed []error
	once := func(context.Context) (bool, error) {
		calls++
		if calls > len(answers) {
			cancel()
			return false, nil
		}
		return answers[calls-1] == nil, answers[calls-1]
	}

	done := make(chan struct{})
	go func() {
		loop.Run(ctx, time.Millisecond, once, func(err error) { failed = append(failed, err) })
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after ctx was done")
	}
	if calls != 4 || len(failed) != 1 || failed[0] != answers[2] {
		t.Errorf("calls = %d, failed = %v", calls, failed)
	}
}
