//go:build !linux

package executor

import (
	"context"
	"os/exec"

	"kami/harness/permission"
	"kami/internal/agentfs"
)

func probeSandbox(context.Context) error {
	return permission.Failure{Code: "SANDBOX_UNAVAILABLE", Message: "Linux file sandbox unavailable"}
}

// command starts a search as it is: without a sandbox there is no shell either.
func (*privateData) command(ctx context.Context, binary string, arguments ...string) (*exec.Cmd, error) {
	return exec.CommandContext(ctx, binary, arguments...), nil
}

func confineMutation(ctx context.Context) context.Context {
	return agentfs.WithFileEffects(ctx, func(ctx context.Context, _ agentfs.FileEffect) error { return probeSandbox(ctx) })
}
