// Package cliagents owns the coding CLIs that do Kami's work: which ones there
// are, the accounts they are signed in to, and the bounds each one runs in.
package cliagents

import (
	"errors"
	"path"
	"slices"
)

// CLI names one of the supported programs.
type CLI string

const (
	Codex    CLI = "codex"
	Claude   CLI = "claude"
	Agy      CLI = "agy"
	OpenCode CLI = "opencode"
)

// Spec is what Kami has to know about a CLI. Paths were checked on Linux with
// codex 0.180.0, Claude Code 2.1.358, agy 1.6.4 and OpenCode 2.6.7.
type Spec struct {
	ID   CLI
	Name string // for people

	// Package is the npm package whose latest version counts. Where Latest is set,
	// that address names the version instead, because npm keeps an older line too.
	Package string
	Latest  string
	// parts holds the program in the vendor's npm registry, as a package and version
	// for each kind of computer. Kami downloads that package itself. Package would only
	// add a script that copies the program out of it, and OpenCode's script fails
	// within bounds. None of these packages has scripts or needs others.
	parts map[string]string // by GOARCH; {version} stands for the version
	// Manifest is the address of the version, download and sha512 of a CLI that
	// is not on npm. {arch} stands for amd64 or arm64.
	Manifest string
	// program is the executable in an install folder. It is started directly: a
	// script in front of it would take the signals and the lines meant for it.
	program map[string]string // by GOARCH

	// Private is the variable that names the account's folder. A CLI without one
	// gets a home of its own, in which Folders lead to the account's folder.
	Private string
	Folders []string
	// OwnHome moves HOME too. Otherwise only the XDG folders move.
	OwnHome bool
	// Skills is where the CLI looks for skills, in its private folder or home.
	Skills string

	// Terminals says that the CLI runs its commands in terminals (PTYs) and has no
	// setting against it. The kernel can only open /dev/pts as a whole, with the
	// terminals of all other sessions in it, so such a CLI works only for the owner.
	Terminals bool

	Variables []string // always set
	Arguments []string // before all others
	// SignIn is the command that prints a link and waits. OpenCode has none; its
	// server signs in.
	SignIn []string
}

var specs = []Spec{
	{
		ID: Codex, Name: "Codex", Package: "@openai/codex",
		parts: map[string]string{"amd64": "@openai/codex/{version}-linux-x64", "arm64": "@openai/codex/{version}-linux-arm64"},
		program: map[string]string{
			"amd64": "package/vendor/x86_64-unknown-linux-musl/bin/codex",
			"arm64": "package/vendor/aarch64-unknown-linux-musl/bin/codex",
		},
		Private: "CODEX_HOME",
		// Codex writes its own skills into skills/.system, so only a folder beside
		// it can be a link.
		Skills: "skills/kami",
		// Its commands run in login shells otherwise, and Debian's profile sets PATH
		// back to the system's, so nothing installed in the lasting home is found.
		Arguments: []string{"-c", `cli_auth_credentials_store="file"`, "-c", "allow_login_shell=false"},
		SignIn:    []string{"login", "--device-auth"},
	},
	{
		ID: Claude, Name: "Claude Code", Package: "@anthropic-ai/claude-code",
		parts:   map[string]string{"amd64": "@anthropic-ai/claude-code-linux-x64/{version}", "arm64": "@anthropic-ai/claude-code-linux-arm64/{version}"},
		program: map[string]string{"amd64": "package/claude", "arm64": "package/claude"},
		Private: "CLAUDE_CONFIG_DIR",
		Skills:  "skills",
		// The Host runs as root, which Claude accepts only inside a sandbox.
		Variables: []string{"IS_SANDBOX=1", "DISABLE_AUTOUPDATER=1"},
		SignIn:    []string{"auth", "login", "--claudeai"},
	},
	{
		ID: Agy, Name: "Antigravity",
		Manifest: "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_{arch}.json",
		program:  map[string]string{"amd64": "antigravity", "arm64": "antigravity"},
		Folders:  []string{".gemini"}, OwnHome: true,
		Skills:    ".agents/skills",
		Terminals: true,
		Variables: []string{"AGY_CLI_DISABLE_AUTO_UPDATE=1"},
		SignIn:    []string{"login", "--no-browser"},
	},
	{
		ID: OpenCode, Name: "OpenCode", Package: "@opencode/cli",
		Latest: "https://opencode.ai/update/api/latest/cli/npm",
		// The baseline program also runs on processors without AVX2, which rented
		// computers often hide.
		parts:     map[string]string{"amd64": "@opencode/cli-linux-x64-baseline/{version}", "arm64": "@opencode/cli-linux-arm64/{version}"},
		program:   map[string]string{"amd64": "package/bin/opencode", "arm64": "package/bin/opencode"},
		Folders:   []string{".config/opencode", ".local/share/opencode", ".local/state/opencode", ".cache/opencode"},
		Skills:    ".config/opencode/skills/kami",
		Variables: []string{"OPENCODE_DISABLE_AUTOUPDATE=1"},
	},
}

// Specs lists the supported CLIs.
func Specs() []Spec { return slices.Clone(specs) }

// SpecOf returns the definition of one CLI.
func SpecOf(cli CLI) (Spec, error) {
	for _, spec := range specs {
		if spec.ID == cli {
			return spec, nil
		}
	}
	return Spec{}, errors.New("unknown agent " + string(cli))
}

// Program returns the executable in an install folder.
func (s Spec) Program(folder, goarch string) (string, error) {
	program, ok := s.program[goarch]
	if !ok {
		return "", errors.New(s.Name + " does not run on this kind of computer (" + goarch + ")")
	}
	return path.Join(folder, program), nil
}
