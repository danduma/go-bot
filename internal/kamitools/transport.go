// Package kamitools forwards a worker's calls to its existing, scoped Go tools.
package kamitools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"kami/harness/agent"
)

const (
	DefaultSocket    = "/root/harness/.dsh/agents/socket/kami.sock"
	SessionEnv       = "KAMI_SESSION"
	ToolTimeout      = 10 * time.Minute
	LargeResultBytes = 100 * 1024
	SessionHeader    = "X-Kami-Session"
)

// Session contains only enabled tools bound to this caller's permissions.
// FilesDir is the session's files/ folder, not a path supplied by the caller.
type Session struct {
	Tools    []agent.Tool
	FilesDir string
	// Whole returns results of any size as they are. A script has no context to fill.
	Whole bool
	// Returned hears what the worker is told, for the record of its session.
	Returned func(text string)
}

type Resolver func(context.Context, string) (Session, error)

type Call struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type Result struct {
	Text    string `json:"text"`
	IsError bool   `json:"isError,omitempty"`
}

// NewHandler is served on the Host's private Unix socket. Resolve must enforce
// session authorization on every request, including after tools are disabled.
func NewHandler(resolve Resolver) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		token := r.Header.Get(SessionHeader)
		if token == "" {
			http.Error(w, "worker session required", http.StatusUnauthorized)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), ToolTimeout)
		defer cancel()
		session, err := resolve(ctx, token)
		if err != nil {
			http.Error(w, "worker session unavailable", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/tools":
			specs := make([]agent.ToolSpec, 0, len(session.Tools))
			for _, tool := range session.Tools {
				specs = append(specs, tool.Spec())
			}
			_ = json.NewEncoder(w).Encode(specs)
		case r.Method == http.MethodPost && r.URL.Path == "/tools/call":
			var call Call
			if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
				http.Error(w, "invalid tool call", http.StatusBadRequest)
				return
			}
			result := execute(ctx, session, call)
			if session.Returned != nil {
				session.Returned(result.Text)
			}
			_ = json.NewEncoder(w).Encode(result)
		default:
			http.NotFound(w, r)
		}
	})
}

func execute(ctx context.Context, session Session, call Call) Result {
	for _, tool := range session.Tools {
		if tool.Spec().Name != call.Name {
			continue
		}
		raw := call.Arguments
		if len(raw) == 0 {
			raw = json.RawMessage(`{}`)
		}
		text, err := tool.Execute(ctx, raw)
		if err != nil {
			if text != "" {
				text += "\n"
			}
			text += err.Error()
		}
		if session.Whole {
			return Result{Text: text, IsError: err != nil}
		}
		preview, saveErr := storeResult(session.FilesDir, text)
		if saveErr != nil {
			return Result{Text: fmt.Sprintf("saving tool output: %v", saveErr), IsError: true}
		}
		return Result{Text: preview, IsError: err != nil}
	}
	return Result{Text: fmt.Sprintf("Tool %q is not available in this session", call.Name), IsError: true}
}

func storeResult(dir, text string) (string, error) {
	if len(text) <= LargeResultBytes {
		return text, nil
	}
	if dir == "" {
		return "", fmt.Errorf("session files directory is missing")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, "tool-output-*.txt")
	if err != nil {
		return "", err
	}
	path := file.Name()
	if _, err = file.WriteString(text); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err = file.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	end := 4096
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return fmt.Sprintf("Full tool output saved to %s (%d bytes). Beginning:\n%s", path, len(text), strings.TrimRight(text[:end], "\n")), nil
}
