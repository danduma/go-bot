package kamitools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// echoAgents does what a test can see from outside: it repeats what it was given.
type echoAgents struct{ stopped chan struct{} }

func (echoAgents) Do(_ context.Context, name string, arguments json.RawMessage) (any, error) {
	if name == "stop" {
		return nil, errors.New("there is no such task")
	}
	return map[string]any{"did": name, "with": arguments}, nil
}

func (e echoAgents) Shell(ctx context.Context, r ShellRequest, in io.Reader, out, errOut io.Writer) (int, error) {
	switch r.Default {
	case "missing":
		return 0, errors.New("no account can work")
	case "wait":
		_, _ = io.WriteString(out, "ready")
		<-ctx.Done()
		close(e.stopped)
		return 0, ctx.Err()
	}
	_, _ = io.WriteString(errOut, strings.Join(r.Arguments, "|"))
	_, err := io.Copy(out, in)
	return 300, err
}

func serveAgents(t *testing.T, agents echoAgents) string {
	t.Helper()
	socket := testSocket(t)
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: WithAgents(func(_ context.Context, token string) (AgentCommands, error) {
		if token != "good" {
			return nil, errors.New("unknown")
		}
		return agents, nil
	}, NewHandler(func(context.Context, string) (Session, error) { return sessionTools(t), nil }))}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return socket
}

func TestAgentCommandsShareTheSocketWithTheTools(t *testing.T) {
	socket := serveAgents(t, echoAgents{})
	client := NewClient(socket, "good")
	value, err := client.Agents(t.Context(), "read", map[string]string{"task": "one"})
	if err != nil || string(value) != `{"did":"read","with":{"task":"one"}}` {
		t.Fatal(string(value), err)
	}
	if _, err := client.Agents(t.Context(), "stop", nil); err == nil || err.Error() != "there is no such task" {
		t.Fatal(err)
	}
	if specs, err := client.List(t.Context()); err != nil || len(specs) != 1 {
		t.Fatal(specs, err)
	}
	other := NewClient(socket, "other")
	if _, err := other.Agents(t.Context(), "read", nil); err == nil || !strings.Contains(err.Error(), "session is over") {
		t.Fatal(err)
	}
	if _, err := other.Shell(t.Context(), ShellRequest{Default: "codex"}, nil, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "session is over") {
		t.Fatal(err)
	}
}

func TestShellCarriesLongStreamsBothWays(t *testing.T) {
	client := NewClient(serveAgents(t, echoAgents{}), "good")
	long := bytes.Repeat([]byte("0123456789abcdef"), 24*maxFrame/16+1)
	var out, errOut bytes.Buffer
	code, err := client.Shell(t.Context(), ShellRequest{Default: "codex", Arguments: []string{"a", "", "b c"}}, bytes.NewReader(long), &out, &errOut)
	if err != nil || code != 300 || !bytes.Equal(out.Bytes(), long) || errOut.String() != "a||b c" {
		t.Fatal(code, err, out.Len(), errOut.String())
	}
	if _, err := client.Shell(t.Context(), ShellRequest{Default: "missing"}, nil, io.Discard, io.Discard); err == nil || err.Error() != "no account can work" {
		t.Fatal(err)
	}
}

type cancelsAtFirst struct{ cancel func() }

func (w cancelsAtFirst) Write(data []byte) (int, error) { w.cancel(); return len(data), nil }

func TestShellStopsWithItsCaller(t *testing.T) {
	agents := echoAgents{stopped: make(chan struct{})}
	client := NewClient(serveAgents(t, agents), "good")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := client.Shell(ctx, ShellRequest{Default: "wait"}, nil, cancelsAtFirst{cancel}, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-agents.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the CLI goes on without its caller")
	}
}

// typing counts what a caller has sent, and says when it has begun.
type typing struct {
	left  int
	sent  atomic.Int64
	begun chan struct{}
	once  sync.Once
}

func (r *typing) Read(data []byte) (int, error) {
	if r.sent.Load() > 0 {
		r.once.Do(func() { close(r.begun) })
	}
	if r.left == 0 {
		return 0, io.EOF
	}
	size := min(len(data), r.left)
	r.left -= size
	r.sent.Add(int64(size))
	return size, nil
}

type cancelsAfter struct {
	begun  chan struct{}
	cancel func()
}

func (w cancelsAfter) Write(data []byte) (int, error) { <-w.begun; w.cancel(); return len(data), nil }

func TestShellStopsWithItsCallerWhileInputIsUnread(t *testing.T) {
	for _, size := range []int{1 << 20, 64 << 20} {
		agents := echoAgents{stopped: make(chan struct{})}
		client := NewClient(serveAgents(t, agents), "good")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		in := &typing{left: size, begun: make(chan struct{})}
		if _, err := client.Shell(ctx, ShellRequest{Default: "wait"}, in, cancelsAfter{in.begun, cancel}, io.Discard); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		select {
		case <-agents.stopped:
		case <-time.After(5 * time.Second):
			t.Fatalf("with %d bytes of unread input the CLI goes on without its caller", size)
		}
		if sent := in.sent.Load(); sent > 8<<20 {
			t.Fatalf("%d bytes were taken that nobody reads", sent)
		}
	}
}
