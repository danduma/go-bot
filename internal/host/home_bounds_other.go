//go:build !linux

package host

import (
	"os/exec"

	"kami/internal/executor"
)

// The Host runs on Linux. Elsewhere only tests work on a home, and it is their own.
func boundProgram(_ executor.Access, environment []string, name string, arguments ...string) (*executor.Program, error) {
	command := exec.Command(name, arguments...)
	command.Env = environment
	return executor.NewProgram(command), nil
}
