package cliagents

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	kamiskill "kami/internal/cli/skills/kami"
	"kami/internal/cliagents/driver"
	"kami/internal/durablefs"
	"kami/internal/executor"
)

// Folders finds the agents' files in the Host's data folder.
type Folders struct{ Root string }

func (f Folders) private(parts ...string) string {
	return filepath.Join(append([]string{f.Root, ".dsh", "agents"}, parts...)...)
}

func (f Folders) State() string { return f.private("agents.json") }

// Installs holds one folder per CLI and version.
func (f Folders) Installs() string { return f.private("installs") }

func (f Folders) Install(cli CLI, version string) string {
	return f.private("installs", string(cli), version)
}

// staging holds what is being installed. It is on the disk of Installs, so that a
// finished version can be renamed to its place, and outside of it, so that no task
// sees one that is not finished.
func (f Folders) staging(parts ...string) string {
	return f.private(append([]string{"staging"}, parts...)...)
}

// Account is the CLI's own folder: its login, conversations and settings.
func (f Folders) Account(account Account) string {
	return f.private("accounts", string(account.CLI), account.ID)
}

// Session holds Kami's record of a session, which its CLI cannot reach, and
// folders in it that the CLI can.
func (f Folders) Session(id string) string { return f.private("sessions", id) }

// Socket contains only the tool socket: the kernel grants connections by folder.
func (f Folders) Socket() string { return f.private("socket") }

// ToolSocket is inside the connection grant, away from other private sockets.
func (f Folders) ToolSocket() string { return filepath.Join(f.Socket(), "kami.sock") }

// Skills are those installed in Kami.
func (f Folders) Skills() string { return filepath.Join(f.Root, ".agents", "skills") }

func (f Folders) home(shared bool) string {
	if shared {
		return filepath.Join(f.Root, "home-restricted")
	}
	return filepath.Join(f.Root, "home")
}

// Session is what an environment is made for.
type Session struct {
	ID      string // Kami's id
	Token   string // the secret that Kami's tools know the session by
	Account Account
	Version string // of the CLI

	// Workspace is the task's folder. Without one, as for reading quota, the CLI
	// works in its temporary folder.
	Workspace string
	// AlsoWrite holds more folders named when the task was started, and the Git
	// folder behind a worktree as Kami made it. Never read that one from the task's
	// folder, where the CLI could have changed it.
	AlsoWrite []string
	// ReadOnly is for tasks started from a chat that may only read.
	ReadOnly bool
	// Channel is the folder of the channel that started the task, if other people
	// take part in it. The task then reaches nothing of the owner's and runs as
	// executor.SharedUser.
	Channel string
	// Variables are the owner's, such as shared logins of connected accounts.
	// Tasks from channels do not get them.
	Variables []string
}

// Environments makes the environment each CLI process runs in.
type Environments struct {
	Folders Folders
	// Home returns the variables of the lasting homes: the owner's, or the one for
	// sessions with other people.
	Home     func(owner bool) []string
	Programs driver.Programs
}

var _ driver.Programs = executor.Builder{}

// inherited are the only variables a CLI gets from the Host. All others could be
// secrets, starting with the Host's own token.
var inherited = []string{
	"LANG", "LC_ALL", "LC_CTYPE", "TZ", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "GIT_SSL_CAINFO", "AGENT_BROWSER_EXECUTABLE_PATH",
}

// replacesLogin would make a CLI use something else than its account, without
// saying so. They stay out wherever they come from.
var replacesLogin = []string{
	"OPENAI_API_KEY", "CODEX_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "GEMINI_API_KEY", "GOOGLE_API_KEY",
	"OPENAI_BASE_URL", "ANTHROPIC_BASE_URL", "GOOGLE_GEMINI_BASE_URL", "HOST_API_TOKEN",
}

var versionName = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$`)

// Open prepares the folders of a session and returns the environment for one
// process. Call it again for every process, so that it sees the current homes.
func (e Environments) Open(s Session) (driver.Environment, error) {
	none := driver.Environment{}
	spec, err := SpecOf(s.Account.CLI)
	if err != nil {
		return none, err
	}
	if !identifier.MatchString(s.ID) || !identifier.MatchString(s.Account.ID) || !versionName.MatchString(s.Version) || s.Token == "" {
		return none, errors.New("invalid agent session")
	}
	shared := s.Channel != ""
	if shared != s.Account.ForChannels {
		if shared {
			return none, errors.New("this account is for the owner's own tasks; a task from a channel needs an account set aside for channels")
		}
		return none, errors.New("this account is set aside for channels, so the owner's own tasks cannot use it")
	}
	if shared {
		if spec.Terminals {
			return none, errors.New(spec.Name + " cannot work for a channel: it runs commands in terminals, and through those other people could reach the owner's; choose another agent")
		}
		for _, folder := range append([]string{s.Workspace}, s.AlsoWrite...) {
			if relative, err := filepath.Rel(s.Channel, folder); folder != "" && (err != nil || !filepath.IsLocal(relative)) {
				return none, errors.New("a task from a channel can only work in that channel's folder")
			}
		}
	}
	program, err := spec.Program(e.Folders.Install(spec.ID, s.Version), runtime.GOARCH)
	if err != nil {
		return none, err
	}

	account, session := e.Folders.Account(s.Account), e.Folders.Session(s.ID)
	files, tools := filepath.Join(session, "files"), filepath.Join(session, "tools")
	temporary := e.temporary(s.ID)
	for _, folder := range []string{account, files, tools, e.Folders.Installs(), e.Folders.Socket(), e.Folders.Skills()} {
		if err := durablefs.EnsureDirectory(folder); err != nil {
			return none, err
		}
	}
	readable := []string{e.Folders.Installs(), tools}
	if !shared {
		// The owner's PATH names the wrappers, with which a task runs another CLI by hand.
		if err := e.Folders.WriteWrappers(); err != nil {
			return none, fmt.Errorf("prepare the programs of the agents: %w", err)
		}
		readable = append(readable, e.Folders.Wrappers())
		if err := kamiskill.Install(e.Folders.Skills()); err != nil {
			return none, fmt.Errorf("prepare the Kami skill: %w", err)
		}
	}
	if err := os.MkdirAll(temporary, 0o700); err != nil {
		return none, err
	}

	home := e.Folders.home(shared)
	variables := variableList{}
	for _, name := range inherited {
		if value, found := os.LookupEnv(name); found {
			variables.set(name + "=" + value)
		}
	}
	variables.set(e.Home(!shared)...)
	if !shared {
		variables.set(s.Variables...)
	}
	variables.set("HOME="+home, "SHELL=/bin/bash", "TMPDIR="+temporary, driver.SessionVariable+"="+s.Token)
	variables.set(spec.Variables...)

	own := []string{account, files, temporary}
	if spec.Private != "" {
		variables.set(spec.Private + "=" + account)
		if err := linkSkills(account, spec.Skills, e.Folders.Skills(), shared); err != nil {
			return none, fmt.Errorf("prepare the skills of %s: %w", spec.Name, err)
		}
	} else {
		view := filepath.Join(session, "home")
		if err := e.openView(view, home, account, spec, shared); err != nil {
			return none, fmt.Errorf("prepare the home of %s: %w", spec.Name, err)
		}
		own = append(own, view)
		if spec.OwnHome {
			variables.set("HOME=" + view)
		}
		variables.set("XDG_CONFIG_HOME="+filepath.Join(view, ".config"), "XDG_DATA_HOME="+filepath.Join(view, ".local", "share"),
			"XDG_STATE_HOME="+filepath.Join(view, ".local", "state"), "XDG_CACHE_HOME="+filepath.Join(view, ".cache"))
	}
	if spec.ID == OpenCode {
		variables.set("OPENCODE_SERVER_PASSWORD=" + rand.Text())
	}

	access := executor.Access{
		Own: own, Read: readable, Connect: []string{e.Folders.Socket()},
		Hidden: []string{e.Folders.private("..")}, Owner: !shared, Groups: groupsOf(s.Token),
	}
	folders := append([]string{}, s.AlsoWrite...)
	if s.Workspace != "" {
		folders = append(folders, s.Workspace)
	}
	if s.ReadOnly {
		access.Look = append(folders, home)
	} else {
		access.Write = append(folders, home)
	}
	return driver.Environment{
		Binary: program, Arguments: slices.Clone(spec.Arguments), Variables: variables.list(replacesLogin),
		Private: account, Files: files, Tools: tools, Access: access, Programs: e.Programs,
	}, nil
}

// temporary is outside the data folder, because nothing in it has to last. Its
// name is short: some programs put sockets there, and those allow few characters.
func (e Environments) temporary(session string) string {
	digest := sha256.Sum256([]byte(e.Folders.Root + "\x00" + session))
	return filepath.Join(os.TempDir(), "kami-agent-"+hex.EncodeToString(digest[:6]))
}

// Groups marks the processes of an app's job in the same way as those of a CLI.
func Groups(token string) []int { return groupsOf(token) }

// groupsOf returns two group numbers that together belong to one session. Ordinary
// groups are below this range, and above 65535 some containers have none.
func groupsOf(token string) []int {
	digest := sha256.Sum256([]byte("groups\x00" + token))
	const first, count = 20000, 20000
	return []int{first + int(binary.BigEndian.Uint32(digest[:]))%count, first + count + int(binary.BigEndian.Uint32(digest[4:]))%count}
}

// Remove deletes the files of a session. Its processes must have been stopped.
func (e Environments) Remove(session string) error {
	if !identifier.MatchString(session) {
		return errors.New("invalid agent session")
	}
	return errors.Join(os.RemoveAll(e.Folders.Session(session)), os.RemoveAll(e.temporary(session)))
}

// variableList keeps the last value given for a name.
type variableList []string

func (v *variableList) set(entries ...string) {
	for _, entry := range entries {
		name, _, _ := strings.Cut(entry, "=")
		v.remove(name)
		*v = append(*v, entry)
	}
}

func (v *variableList) remove(name string) {
	*v = slices.DeleteFunc(*v, func(entry string) bool { return strings.HasPrefix(entry, name+"=") })
}

func (v variableList) list(without []string) []string {
	out := slices.Clone(v)
	for _, name := range without {
		out.remove(name)
	}
	return out
}
