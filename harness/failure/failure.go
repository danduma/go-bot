//go:build !sim

// Package failure tells a simulator about work that failed although Kami went
// on. A person sees such a failure in the app or the log; a simulator would
// measure what followed from it as if it were Kami's normal behavior.
package failure

import "context"

// Report does nothing in this build. See failure_sim.go.
func Report(context.Context, error, string, ...any) {}
