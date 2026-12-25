package cliagents

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// pacing says when the loop looks at a CLI again. It also counts what others asked for,
// so an installation that failed when an account was added is tried again soon.
type pacing struct {
	failed int // times in a row
	next   time.Time
}

// Run keeps the CLIs that are in use up to date until ctx ends. Nobody has to ask for
// it, and there is no setting against it. Each CLI is updated by itself, so a slow
// download holds up no other.
func (i *Installs) Run(ctx context.Context) {
	for wait := i.timing.look; ; {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = i.timing.look
		clis, err := i.wanted()
		if err != nil {
			slog.Error("read which agents are in use", "error", err)
			wait = i.timing.retry
			continue
		}
		for _, cli := range clis {
			i.mu.Lock()
			due := i.jobs[cli] == nil && !time.Now().Before(i.pacing[cli].next)
			i.mu.Unlock()
			if due {
				_, _ = i.start(cli, false) // fails only when Kami ends
			}
		}
	}
}

// paceLocked plans the next look after one has ended.
func (i *Installs) paceLocked(cli CLI, err error) {
	if err == nil {
		i.pacing[cli] = pacing{next: time.Now().Add(i.timing.every)}
		return
	}
	if i.life.Err() != nil {
		return
	}
	slog.Warn("keep an agent up to date", "cli", cli, "error", err)
	before := i.pacing[cli].failed
	i.pacing[cli] = pacing{failed: before + 1, next: time.Now().Add(i.pause(err, before))}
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
