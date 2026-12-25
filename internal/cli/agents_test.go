package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kami/internal/kamitools"
)

func typed(text string) io.ReadCloser { return io.NopCloser(strings.NewReader(text)) }

type sentCommand struct {
	name      string
	arguments string
	shell     kamitools.ShellRequest
}

type answers struct {
	sent    *sentCommand
	replies map[string]string
}

func (a answers) Do(_ context.Context, name string, raw json.RawMessage) (any, error) {
	*a.sent = sentCommand{name: name, arguments: string(raw)}
	return json.RawMessage(a.replies[name]), nil
}

func (a answers) Shell(_ context.Context, r kamitools.ShellRequest, in io.Reader, out, _ io.Writer) (int, error) {
	*a.sent = sentCommand{name: "shell", shell: r}
	_, err := io.Copy(out, in)
	return 4, err
}

func agentServer(t *testing.T, replies map[string]string) *sentCommand {
	t.Helper()
	folder, err := os.MkdirTemp("", "kami-cli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	listener, err := net.Listen("unix", filepath.Join(folder, "s"))
	if err != nil {
		t.Fatal(err)
	}
	sent := &sentCommand{}
	server := &http.Server{Handler: kamitools.WithAgents(func(context.Context, string) (kamitools.AgentCommands, error) { return answers{sent, replies}, nil }, http.NotFoundHandler())}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	t.Setenv("KAMI_SOCKET", filepath.Join(folder, "s"))
	t.Setenv("KAMI_SESSION", "one")
	return sent
}

func TestAgentsCommands(t *testing.T) {
	folder := t.TempDir()
	t.Chdir(folder)
	folder, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	sent := agentServer(t, map[string]string{
		"status": `{"agents":[{"agent":"codex","name":"Codex","version":"1.2.0"},{"agent":"claude","name":"Claude Code"}],
			"accounts":[{"id":"a1","agent":"codex","name":"Work","enabled":true,"signed_in":true,"quota":{"known":true,"windows":[{"name":"5h","usedPercent":42,"resetsAt":"2026-12-24T10:00:00Z"}]}},{"id":"a2","agent":"claude","name":"Home","enabled":false}],
			"tasks":[{"agent_id":"t1","description":"Fix it","state":"running","agent":{"cli":"codex","name":"Work"},"step":"go test"}]}`,
		"add":    `{"sign_in":"s1","account":"a3","state":"waiting","url":"https://example.com/sign-in","user_code":"AB-CD","needs_code":true}`,
		"code":   `{"sign_in":"s1","account":"a3","state":"checking"}`,
		"run":    `{"agent_id":"t2","job":"General assistant"}`,
		"send":   `{}`,
		"stop":   `{}`,
		"read":   `{"agent_id":"t2","state":"completed","description":"Fix it","changed_files":["a.go"],"result":"All fixed."}`,
		"update": `[{"agent":"codex","version":"1.3.0"},{"agent":"claude","error":"offline"}]`,
	})
	run := `{"account":"","agent":"codex","cwd":"","description":"Fix the bug","effort":"","job":"","model":"","prompt":"Fix the bug","worktree":false}`
	for _, c := range []struct {
		args            string
		input           string
		arguments, says string
	}{
		{"status", "", `{}`, "Work  ready  5h: 42% used, resets 2026-12-24 10:00 UTC"},
		{"add codex --name Work", "", `{"account":"","agent":"codex","name":"Work","note":""}`, "kami agents code s1 <code>"},
		{"add --account Home", "", `{"account":"Home","agent":"","name":"","note":""}`, "Type this code there: AB-CD"},
		{"code s1 1234", "", `{"code":"1234","sign_in":"s1"}`, "checking"},
		{"run --agent codex Fix the bug", "", run, "t2\n"},
		{"run Fix the bug --agent codex", "", run, "t2\n"},
		{"run --agent codex -", "Fix the bug", run, "t2\n"},
		{"run --cwd sub --worktree --description D --job J --account A --model M --effort high -- --literal", "",
			`{"account":"A","agent":"","cwd":"` + filepath.Join(folder, "sub") + `","description":"D","effort":"high","job":"J","model":"M","prompt":"--literal","worktree":true}`, "t2\n"},
		{"send t2 --question q1 Use the second", "", `{"message":"Use the second","question_id":"q1","task":"t2"}`, "has the message"},
		{"read t2", "", `{"task":"t2"}`, "Changed: a.go\n\nAll fixed."},
		{"stop t2", "", `{"task":"t2"}`, "was stopped"},
		{"update", "", `{"agent":""}`, "claude offline"},
		{"update codex", "", `{"agent":"codex"}`, "codex 1.3.0"},
	} {
		t.Run(c.args, func(t *testing.T) {
			words := append([]string{"agents"}, strings.Fields(c.args)...)
			var out, errOut bytes.Buffer
			if err := Run(t.Context(), words, typed(c.input), &out, &errOut); err != nil {
				t.Fatal(err)
			}
			if sent.name != words[1] || sent.arguments != c.arguments || !strings.Contains(out.String(), c.says) {
				t.Fatalf("sent %s %s\nshown %s", sent.name, sent.arguments, out.String())
			}
			out.Reset()
			if err := Run(t.Context(), append([]string{"agents", words[1], "--json"}, words[2:]...), typed(c.input), &out, &errOut); err != nil || !json.Valid(out.Bytes()) || sent.arguments != c.arguments {
				t.Fatalf("%v %s", err, out.String())
			}
		})
	}
	for _, wrong := range []string{"", "nothing", "status x", "add", "add codex --account x", "code s1", "run", "send t2", "read", "stop a b", "update a b", "shell", "shell a --default codex", "status --wrong"} {
		*sent = sentCommand{}
		if err := Run(t.Context(), append([]string{"agents"}, strings.Fields(wrong)...), typed(""), io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "usage: kami agents") || sent.name != "" {
			t.Errorf("%q: %v, sent %q", wrong, err, sent.name)
		}
	}
}

func TestAgentsShellKeepsArgumentsAndExitCode(t *testing.T) {
	t.Chdir(t.TempDir())
	folder, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	sent := agentServer(t, nil)
	var out bytes.Buffer
	err = Run(t.Context(), []string{"agents", "shell", "Work", "--", "exec", "--json", "a b", "--", ""}, typed("typed"), &out, io.Discard)
	var code ExitCode
	if !errors.As(err, &code) || code != 4 || out.String() != "typed" {
		t.Fatal(err, out.String())
	}
	if r := sent.shell; r.Account != "Work" || r.Default != "" || r.Folder != folder || strings.Join(r.Arguments, "|") != "exec|--json|a b|--|" {
		t.Fatalf("%+v", r)
	}
	if err := Run(t.Context(), []string{"agents", "shell", "--default", "codex", "--"}, typed(""), io.Discard, io.Discard); !errors.As(err, &code) || sent.shell.Default != "codex" || len(sent.shell.Arguments) != 0 {
		t.Fatal(err, sent.shell)
	}
}

func TestAgentsNeedsAShellOfKamis(t *testing.T) {
	t.Setenv("KAMI_SESSION", "")
	if err := Run(t.Context(), []string{"agents", "status"}, nil, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "KAMI_SESSION") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run(t.Context(), []string{"agents", "help"}, nil, &out, io.Discard); err != nil || !strings.Contains(out.String(), "usage: kami agents") {
		t.Fatal(err, out.String())
	}
}
