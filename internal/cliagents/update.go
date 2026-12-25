package cliagents

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// Run keeps the CLIs that are in use up to date until ctx ends. Nobody has to ask for
// it, and there is no setting against it.
func (i *Installs) Run(ctx context.Context) {
	// failed counts the rounds in a row in which a CLI could not be updated, and next
	// is when it is tried again.
	failed, next := map[CLI]int{}, map[CLI]time.Time{}
	for wait := i.timing.first; ; {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		clis, err := i.wanted()
		if err != nil {
			slog.Error("read which agents are in use", "error", err)
			wait = i.timing.retry
			continue
		}
		wait = i.timing.every
		// One after the other, because each takes much of the disk and the network.
		for _, cli := range clis {
			if left := time.Until(next[cli]); left > 0 {
				wait = min(wait, left)
				continue
			}
			_, err := i.Update(ctx, cli)
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				failed[cli] = 0
				next[cli] = time.Now().Add(i.timing.every)
				continue
			}
			slog.Warn("keep an agent up to date", "cli", cli, "error", err)
			pause := i.pause(err, failed[cli])
			failed[cli]++
			next[cli] = time.Now().Add(pause)
			wait = min(wait, pause)
		}
	}
}

// pause is how long to wait after a failure. Looking for a version costs nothing, so
// that is repeated steadily until the network is back. A download that fails again
// and again would fill the line, so its pauses grow.
func (i *Installs) pause(err error, before int) time.Duration {
	if !errors.As(err, new(passing)) && !errors.As(err, new(doubt)) {
		return i.timing.every // held, or something that waiting does not change
	}
	pause := i.timing.retry
	if errors.As(err, new(unreachable)) {
		return pause
	}
	for range before {
		pause = min(2*pause, i.timing.every)
	}
	return pause
}
