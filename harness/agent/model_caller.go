//go:build !sim

package agent

import (
	"context"

	sessionformat "kami/harness/session"
)

// WithModelCaller does nothing in this build. See model_caller_sim.go.
func WithModelCaller(ctx context.Context, _ sessionformat.Header) context.Context { return ctx }
