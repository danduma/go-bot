package executor

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"kami/internal/agentfs"
)

// hostSecrets are the variables of the Host that no command gets. With its token a
// command could answer an approval itself; the others would replace a CLI's login.
var hostSecrets = []string{
	"HOST_API_TOKEN",
	"OPENAI_API_KEY", "CODEX_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "GEMINI_API_KEY", "GOOGLE_API_KEY",
	"OPENAI_BASE_URL", "ANTHROPIC_BASE_URL",
}

// privateData is the folder with Kami's own records: saved sign-ins, settings,
// approvals and chats. Kami's commands and file tools reach only the entries named
// below, in every permission mode. Otherwise a command could take a saved sign-in and
// make a change that waits for the owner.
type privateData struct{ folder string }

// The entries that commands work with. Commands may change the first ones when their
// permission mode lets them.
var (
	privateEditable = []string{"skills", "AGENTS.md"}
	privateReadable = []string{"attachments", "plugins/profile/node_modules", "agents/bin", "agents/installs"}
)

const privateSocket = "agents/socket" // of Kami's tools, which know each session

func (p *privateData) paths(names []string) []string {
	var out []string
	for _, name := range names {
		path := filepath.Join(p.folder, name)
		if _, err := os.Lstat(path); err == nil {
			out = append(out, path)
		}
	}
	return out
}

var errPrivate = errors.New("this path holds Kami's own records or the variables of a process, which commands and tools cannot open")

// limit is for the tools that open files in the Host's own process.
func (p *privateData) limit(path string) (string, error) {
	if real, err := agentfs.Inside("/proc", path); err == nil {
		process, _, _ := strings.Cut(strings.TrimPrefix(real, "/proc/"), "/")
		if _, err := strconv.Atoi(process); err == nil {
			return "", errPrivate
		}
	}
	real, err := agentfs.Inside(p.folder, path)
	if err != nil {
		return path, nil // It leads elsewhere, or nowhere, which the tool itself reports.
	}
	folder, err := filepath.EvalSymlinks(p.folder)
	if err != nil {
		return "", err
	}
	for _, name := range slices.Concat(privateEditable, privateReadable) {
		if relative, err := filepath.Rel(filepath.Join(folder, name), real); err == nil && filepath.IsLocal(relative) {
			return path, nil
		}
	}
	return "", errPrivate
}
