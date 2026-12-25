package hostruntime

import (
	"context"
	"errors"

	"kami/harness/assembly"
	"kami/harness/session"
)

// Stop rejects new messages, drains every already accepted inbox item, then
// closes the Session. A caller deadline converts the stop to an abort; the
// durable inbox and interrupted-turn repair determine recovery afterward.
func (r *NativeRuntime) Stop(ctx context.Context) error {
	// Preparation/setup may call back into other Go services. Never hold the
	// stop or state mutex while waiting for that creation transaction to drain.
	for {
		r.mu.Lock()
		starting := r.startDone
		if starting != nil {
			select {
			case <-starting:
				starting = nil
			default:
			}
		}
		cancel := r.startCancel
		if starting != nil && cancel != nil {
			r.stopping = true
		}
		r.mu.Unlock()
		if starting == nil {
			break
		}
		if cancel != nil {
			cancel()
		}
		select {
		case <-starting:
		case <-ctx.Done():
			r.Abort()
			return ctx.Err()
		}
	}
	r.stopMu.Lock()
	r.mu.Lock()
	if r.startDone != nil {
		select {
		case <-r.startDone:
		default:
			r.mu.Unlock()
			r.stopMu.Unlock()
			return r.Stop(ctx) // Start was admitted after the barrier check.
		}
	}
	defer r.stopMu.Unlock()
	if r.live == nil {
		attempted := r.startDone != nil
		r.mu.Unlock()
		if attempted {
			return nil // Failed preparation already released its resources.
		}
		return errors.New("native worker is not started")
	}
	if r.done == nil {
		live := r.live
		r.stopping = true
		r.mu.Unlock()
		return r.finishClose(live)
	}
	draining := !r.stopping
	r.stopping = true
	r.mu.Unlock()
	// Input admitted before this point must reach the inbox before the driver
	// drains it and before the Session closes.
	if err := r.settleAdmission(ctx); err != nil {
		r.Abort()
		return err
	}
	r.mu.Lock()
	if draining {
		if r.live.Questions != nil && r.live.Questions.Disable() && r.activeCancel != nil {
			r.activeCancel(context.Canceled)
		}
		close(r.drain)
		r.kick()
	}
	done, live := r.done, r.live
	r.mu.Unlock()
	if r.Factory.Schedule != nil && !r.HostOwnsSchedule {
		r.Factory.Schedule.Close()
	}
	select {
	case <-done:
	case <-ctx.Done():
		r.Abort()
		return ctx.Err()
	}
	return r.finishClose(live)
}

func (r *NativeRuntime) settleAdmission(ctx context.Context) error {
	if r.admission.TryLock() {
		r.admission.Unlock()
		return nil
	}
	settled := make(chan struct{})
	go func() {
		r.admission.Lock()
		defer r.admission.Unlock()
		close(settled)
	}()
	select {
	case <-settled:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Dispose is factory-owner teardown, rather than the UI's draining Stop.
// Upstream clears a ready machine's inbox on disposal, but failed/unpublished
// creation retains accepted input for recovery. Stop still drains every writer
// and resource; cancellation alone never transfers ownership of them.
func (r *NativeRuntime) Dispose(ctx context.Context) error {
	r.Abort()
	if err := r.settleAdmission(ctx); err != nil {
		return err
	}
	r.mu.Lock()
	live, ready, compactDone := r.live, r.done != nil, r.compactDone
	r.mu.Unlock()
	var err error
	if live != nil && ready && !r.dead() {
		err = live.Agent.CancelPending(ctx)
	}
	// A manual compaction runs outside the turn driver. Its cancellation must
	// settle before scoped effects or the Session writer can be closed.
	if compactDone != nil {
		select {
		case <-compactDone:
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		}
	}
	return errors.Join(err, r.Stop(ctx))
}

// Abort is for owner loss or process shutdown. It cancels the active turn;
// unlike Stop, it does not consume queued user messages before exiting.
func (r *NativeRuntime) Abort() {
	r.mu.Lock()
	r.stopping = true
	cancel := r.cancel
	startCancel := r.startCancel
	compactCancel := r.compactCancel
	r.mu.Unlock()
	if startCancel != nil {
		startCancel()
	}
	if cancel != nil {
		cancel()
	}
	if compactCancel != nil {
		compactCancel()
	}
	if r.Factory.Schedule != nil && !r.HostOwnsSchedule {
		r.Factory.Schedule.Close()
	}
}

func (r *NativeRuntime) Close() error {
	return r.Stop(context.Background())
}

// finishClose runs once. An uncertain last write still closes the journal and
// releases its claim, so it does not keep the Session from being reopened.
func (r *NativeRuntime) finishClose(live *assembly.NativeLive) error {
	r.closeOnce.Do(func() {
		r.closeError = r.closeLive(live)
		r.released.Store(r.closeError == nil || errors.Is(r.closeError, sessionformat.ErrV4UncertainWrite))
	})
	return r.closeError
}

func (r *NativeRuntime) closeLive(live *assembly.NativeLive) error {
	if r.titles != nil {
		r.titles.Close()
	}
	return live.Close()
}
