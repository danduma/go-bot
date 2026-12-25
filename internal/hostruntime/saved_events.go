package hostruntime

import (
	"context"

	sessionformat "kami/harness/session"
)

// followSaved hands on what is saved from position next.
func (r *NativeRuntime) followSaved(ctx context.Context, live *sessionformat.LiveSession, next int) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for {
		changed := live.Committed() // Before reading, so nothing slips in between.
		events, err := live.DurableEventsFrom(next)
		if err != nil {
			return
		}
		if len(events) > 0 {
			next += len(events)
			r.EventsSaved(ctx, events)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-r.done:
			return
		case <-changed:
		}
	}
}
