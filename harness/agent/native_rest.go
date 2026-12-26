package agent

import (
	"context"
	"errors"
	"log/slog"
)

// What a chat does while nobody waits for it, so that the next answer starts sooner.

// PrepareAhead gets the tools, skills and instruction files ready before the first message.
// Every step looks at them again, but then only for what has changed. An error is left to
// that step, which can tell the owner.
func (a *NativeLoop) PrepareAhead(ctx context.Context) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if ctx.Err() != nil || a.session.Inbox().StartsTurn() {
		return // The turn does it at once.
	}
	if err := a.refreshTools(ctx); err != nil {
		slog.Debug("prepare the tools of a chat", "error", err)
		return
	}
	if a.skillCatalogForStep != nil && a.skillCatalogTool != nil && a.tools[a.skillCatalogTool.Spec().Name] == a.skillCatalogTool {
		if _, err := a.skillCatalogForStep(ctx); err != nil {
			slog.Debug("prepare the skills of a chat", "error", err)
		}
	}
	if a.instructionsForStep != nil {
		if _, err := a.instructionsForStep(ctx, a.instructionTouched); err != nil {
			slog.Debug("prepare the instructions of a chat", "error", err)
		}
	}
}

// CompactAfterReply shortens a long conversation between turns, before it is so long that
// the next message would have to wait for it. maybeCompactNativePressure still looks before
// each request. The driver cancels ctx when a message arrives; the conversation then stays
// as it was.
func (a *NativeLoop) CompactAfterReply(ctx context.Context) (bool, error) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	threshold, retain := a.nativePressureThreshold()
	if threshold <= 0 || a.session.Inbox().StartsTurn() {
		return false, nil
	}
	threshold = threshold * 3 / 4
	full := func() (bool, error) {
		surface, err := a.session.ModelSurface()
		if err != nil {
			return false, err
		}
		tokens, err := a.nativeMeasuredRequestTokens(surface)
		return tokens >= threshold, err
	}
	if long, err := full(); err != nil || !long {
		return false, err
	}
	a.mu.Lock()
	ctx, err := a.pinTurnModel(ctx)
	a.mu.Unlock()
	if err != nil {
		return false, err
	}
	compacted, err := a.compactNative(ctx, 0, retain)
	var failed *nativeSummaryFailure
	if errors.As(err, &failed) {
		return false, nil // The conversation is unchanged, and the next turn can still do it.
	}
	return compacted, err
}
