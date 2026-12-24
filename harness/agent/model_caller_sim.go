//go:build sim

package agent

import (
	"context"

	sessionformat "kami/harness/session"
)

type modelCallerKey struct{}

// WithModelCaller tells the simulator which conversation makes the model
// requests of ctx, because a request does not say it.
func WithModelCaller(ctx context.Context, caller sessionformat.Header) context.Context {
	return context.WithValue(ctx, modelCallerKey{}, caller)
}

func ModelCallerFromContext(ctx context.Context) (sessionformat.Header, bool) {
	caller, ok := ctx.Value(modelCallerKey{}).(sessionformat.Header)
	return caller, ok
}
