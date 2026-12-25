package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/internal/cliagents/driver"
	"kami/internal/cliagents/tasks"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/kamitools"
)

// The engine journal owns identities and task lifetime. Resolve on every request,
// rather than caching the capabilities that happened to be enabled at launch.
type cliToolCatalog struct {
	engine *cliagent.Engine
	tasks  *tasks.Service // nil for the jobs of apps, which are no agents
	source func(context.Context, cliagent.ToolSession) ([]agent.Tool, agentpreset.Selection, error)
}

func (c *cliToolCatalog) resolve(ctx context.Context, token string) (kamitools.Session, error) {
	session, err := c.engine.ResolveToolSession(ctx, token)
	if err != nil {
		return kamitools.Session{}, err
	}
	tools, err := c.tools(ctx, session)
	return kamitools.Session{Tools: tools, FilesDir: session.FilesDir, Returned: func(text string) { c.engine.ToolReturned(token, text) }}, err
}

func (c *cliToolCatalog) tools(ctx context.Context, session cliagent.ToolSession) ([]agent.Tool, error) {
	helper := false
	var among []agent.Tool
	if c.tasks != nil {
		among = c.tasks.AgentTools(session.Session.Handle)
		if task, _ := c.tasks.Task(session.Session.Handle); task.Lead != "" {
			// A helper has the access of the chat that its orchestrator works for, and what
			// it asks the owner to approve belongs there.
			lead, _ := c.tasks.Task(task.Lead)
			session.Options.Parent, helper = lead.Parent, true
		}
	}
	available, selection, err := c.source(ctx, session)
	if err != nil {
		return nil, err
	}
	result := make([]agent.Tool, 0, len(available)+len(among)+1)
	for _, tool := range available {
		source := agentpreset.BuiltinToolSource(tool.Spec().Name)
		if contributed, ok := tool.(interface{ ContributionSource() string }); ok {
			source = agentpreset.SourceRef(contributed.ContributionSource())
		}
		if selection.Allows(tool.Spec().Name, source) {
			result = append(result, tool)
		}
	}
	result = append(result, among...)
	// Helpers ask their orchestrator; workflows collect their needs in their result.
	if session.Options.Parent != "" && !helper && !session.Options.OneOff {
		result = append(result, askKami{engine: c.engine, run: session.Run})
	}
	return result, nil
}

func cliToolServer(socket, token string) driver.ToolServer {
	return driver.KamiTools(token, socket)
}

type askKami struct {
	engine *cliagent.Engine
	run    enginebridge.RunRef
}

func (askKami) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: "ask_kami", Description: "Ask Kami a question as this task's orchestrator. Continue other work; the answer arrives as a message with question_id. Helpers ask their orchestrator instead.", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["question"],"properties":{"question":{"type":"string","minLength":1}}}`)}
}
func questionText(raw json.RawMessage) (string, error) {
	var args struct {
		Question string `json:"question"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return "", err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return "", fmt.Errorf("expected one question object")
	}
	if strings.TrimSpace(args.Question) == "" {
		return "", fmt.Errorf("question is required")
	}
	return args.Question, nil
}
func (askKami) Validate(raw json.RawMessage) error { _, err := questionText(raw); return err }
func (t askKami) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	text, err := questionText(raw)
	if err != nil {
		return "", err
	}
	id := uuid.NewString()
	if err = t.engine.Ask(ctx, t.run, enginebridge.Interaction{ID: id, Kind: "question", Title: text}); err != nil {
		return "", err
	}
	out, err := json.Marshal(map[string]string{"question_id": id, "message": "The answer will arrive as a message"})
	return string(out), err
}

type cliToolListener struct {
	server   *http.Server
	listener net.Listener
	done     chan struct{}
	once     sync.Once
	err      error
}

func listenCLITools(socket string, resolve kamitools.Resolver) (*cliToolListener, error) {
	return listenPrivately(socket, kamitools.NewHandler(resolve))
}

// listenPrivately serves the programs that Kami starts, on a socket that only they reach.
func listenPrivately(socket string, handler http.Handler) (*cliToolListener, error) {
	if err := os.MkdirAll(filepath.Dir(socket), 0700); err != nil {
		return nil, err
	}
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EADDRINUSE) {
		// A killed Host can leave a socket inode. Never unlink a live listener or
		// a regular file that happens to have the configured name.
		conn, dialErr := net.Dial("unix", socket)
		if dialErr == nil {
			_ = conn.Close()
			return nil, err
		}
		if errors.Is(dialErr, syscall.ECONNREFUSED) {
			if info, statErr := os.Lstat(socket); statErr == nil && info.Mode()&os.ModeSocket != 0 {
				if removeErr := os.Remove(socket); removeErr != nil {
					return nil, removeErr
				}
				listener, err = net.Listen("unix", socket)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(socket, 0600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	live := &cliToolListener{server: &http.Server{Handler: handler}, listener: listener, done: make(chan struct{})}
	go func() { defer close(live.done); _ = live.server.Serve(listener) }()
	return live, nil
}
func (l *cliToolListener) Close() error {
	if l == nil {
		return nil
	}
	l.once.Do(func() { l.err = l.server.Close(); <-l.done })
	return l.err
}
