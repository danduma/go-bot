package executor

import (
	"io"
	"os"
	"os/exec"

	"kami/harness/permission"
)

// Access lists the folders that a confined program may use. The kernel can only
// allow, so whatever is not listed here is refused.
type Access struct {
	// Own holds the program's private folders. Kami makes them, so they may lie
	// in Hidden.
	Own []string `json:"own,omitempty"`
	// Write holds the folders a task works in. Their names can come from a model
	// or from a chat, so one that would reach into Hidden or into the system is
	// refused, by whatever path it is named.
	Write []string `json:"write,omitempty"`
	// Read holds files and folders that Kami made for the program to read. Like
	// Own, they may lie in Hidden.
	Read []string `json:"read,omitempty"`
	// Look holds folders of a task that it may read but not change.
	Look []string `json:"look,omitempty"`
	// Connect holds folders of sockets that the program may connect to. Kernels
	// before ABI 9 cannot limit this, and there it changes nothing.
	Connect []string `json:"connect,omitempty"`
	// Hidden holds what no program may see unless Own or Read names it.
	Hidden []string `json:"hidden,omitempty"`
	// Owner is for work in which only the owner takes part. It may read
	// everything outside Hidden and use terminals. Without it, a program sees
	// the system's files and the folders named here, and nothing else.
	Owner bool `json:"owner,omitempty"`
}

// Program is a command that runs within an Access. Its Start returns only after
// the kernel has accepted the limits, or with the reason why it did not.
type Program struct {
	*exec.Cmd
	setup, report *os.File
}

// NewProgram returns a command that is not confined. Tests use it to run stand-ins.
func NewProgram(cmd *exec.Cmd) *Program { return &Program{Cmd: cmd} }

func (p *Program) Start() error {
	if p.setup == nil {
		return p.Cmd.Start()
	}
	defer p.setup.Close()
	err := p.Cmd.Start()
	_ = p.report.Close()
	if err != nil {
		return err
	}
	// The program's own copy closes when it starts, which ends this read.
	failure, err := io.ReadAll(io.LimitReader(p.setup, 4096))
	if err != nil || len(failure) > 0 {
		_ = p.Process.Kill()
		_ = p.Wait()
		if err != nil {
			return err
		}
		return sandboxUnavailable(string(failure))
	}
	return nil
}

// Discard gives back what a program holds that will not be started.
func (p *Program) Discard() {
	if p.setup != nil {
		_ = p.setup.Close()
		_ = p.report.Close()
	}
}

func sandboxUnavailable(detail string) error {
	return permission.Failure{Code: "SANDBOX_UNAVAILABLE", Message: "Linux file sandbox unavailable: " + detail}
}
