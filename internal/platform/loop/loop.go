// Package loop runs a background job, like the scan or the emission, every
// tick.
package loop

import (
	"context"
	"time"
)

// Run calls once until it says nothing ran, then waits for the next tick,
// until ctx is done. An error goes to failed and also waits for the next
// tick; it never stops the loop.
func Run(ctx context.Context, tick time.Duration, once func(context.Context) (ran bool, err error), failed func(error)) {
	t := time.NewTicker(tick)
	defer t.Stop()

	for {
		for ctx.Err() == nil {
			ran, err := once(ctx)
			if err != nil {
				failed(err)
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
