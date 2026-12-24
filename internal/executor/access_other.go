//go:build !linux

package executor

// Program refuses: only Linux can confine a program.
func (Builder) Program(Access, []string, string, ...string) (*Program, error) {
	return nil, SandboxSupport()
}

// SandboxSupport reports why confined programs cannot run on this computer.
func SandboxSupport() error { return sandboxUnavailable("it needs Linux") }
