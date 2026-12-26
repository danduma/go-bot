package executor

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"kami/harness/permission"
)

// SharedUser is the user and the group of everything that works for other people. It
// is one user, because they all share one home. The image names it in /etc/passwd;
// see build/Dockerfile.host.
const SharedUser = 60600

// SharedProcesses is how many processes and threads SharedUser may have at once, in
// all its programs together. That is enough for two tasks that both use a browser, and
// of the 1,024 that the Controller gives the container it leaves enough for the Host,
// the owner's task with a browser, and a new version on trial. docs/agents.md has the
// numbers.
const SharedProcesses = 576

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
	// everything outside Hidden and use terminals. Without it, a program runs as
	// SharedUser and sees the system's files and the folders named here, and nothing
	// else. Own and Write then belong to that user.
	Owner bool `json:"owner,omitempty"`
	// Offline is for a program that has to ask the Host for all it wants from the
	// network. It can make Unix sockets and no others, and neither can what it starts.
	Offline bool `json:"offline,omitempty"`
	// Groups mark all processes of the program, which cannot leave them. No file
	// belongs to these groups, so they open nothing.
	Groups []int `json:"groups,omitempty"`
	// Trial is for a program that has never run here. It needs Groups.
	Trial *Trial `json:"trial,omitempty"`
}

// Trial limits what a new and perhaps broken program can take from the Host. All its
// processes are ended when they go beyond one of these; see Program.Exceeded.
type Trial struct {
	// Processes is how many processes and threads it may have at once. It has this
	// room beside SharedProcesses, so that busy channels cannot make it fail.
	Processes int   `json:"processes"`
	Memory    int64 `json:"memory"` // bytes, of all its processes together
	// Room is how much must stay free on the disk of the first folder in Own.
	Room uint64 `json:"room,omitempty"`
}

// Program is a command that runs within an Access. Its Start returns only after
// the kernel has accepted the limits, or with the reason why it did not.
type Program struct {
	*exec.Cmd
	setup, report *os.File
	trial         *supervisor
}

// Exceeded says which limit of its Trial the program was ended for, if it was.
func (p *Program) Exceeded() string {
	if p.trial == nil {
		return ""
	}
	return p.trial.exceeded()
}

// NewProgram returns a command that is not confined. Tests use it to run stand-ins.
func NewProgram(cmd *exec.Cmd) *Program { return &Program{Cmd: cmd} }

func (p *Program) Start() error {
	if p.setup == nil {
		return p.Cmd.Start()
	}
	defer p.setup.Close()
	defer p.trial.discard()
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
	return p.trial.watch()
}

// Discard gives back what a program holds that will not be started.
func (p *Program) Discard() {
	if p.setup != nil {
		_ = p.setup.Close()
		_ = p.report.Close()
	}
	p.trial.discard()
}

func sandboxUnavailable(detail string) error {
	return permission.Failure{Code: "SANDBOX_UNAVAILABLE", Message: "Linux file sandbox unavailable: " + detail}
}

// WriteFile puts a file into one of the folders in Own or Read, for the program to
// find while it runs. A program may have put a link at that name or in its place, so
// the file is made under a new name and renamed.
func (a Access) WriteFile(folder, name string, data []byte) error {
	if !slices.Contains(a.Own, folder) && !slices.Contains(a.Read, folder) || filepath.Base(name) != name {
		return fmt.Errorf("%s in %s is not a file for this program", name, folder)
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	temporary := ".kami-" + rand.Text()
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil && !a.Owner {
		if slices.Contains(a.Own, folder) {
			err = file.Chown(SharedUser, SharedUser)
		} else {
			err = errors.Join(file.Chown(-1, SharedUser), file.Chmod(0o640))
		}
	}
	if err = errors.Join(err, file.Close()); err == nil {
		err = root.Rename(temporary, name)
	}
	if err != nil {
		_ = root.Remove(temporary)
	}
	return err
}
