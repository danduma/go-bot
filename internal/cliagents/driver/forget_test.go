package driver_test

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

func recording(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cli.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func putFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func isGone(path string) bool { _, err := os.Lstat(path); return os.IsNotExist(err) }

func TestForgetClaudeRemovesOnlyThatConversation(t *testing.T) {
	const id, other = "11111111-2222-4333-8444-555555555555", "99999999-2222-4333-8444-555555555555"
	account := t.TempDir()
	at := func(id string) []string {
		return []string{
			filepath.Join(account, "projects", "-work", id+".jsonl"), filepath.Join(account, "projects", "-work", id, "subagents", "a.jsonl"),
			filepath.Join(account, "file-history", id, "a"), filepath.Join(account, "tasks", id, "1.json"),
			filepath.Join(account, "session-env", id, "a.sh"), filepath.Join(account, "debug", id+".txt"),
		}
	}
	kept := append(at(other), filepath.Join(account, ".credentials.json"), filepath.Join(account, "projects", "-work", "memory", "note.md"))
	for _, path := range append(at(id), kept...) {
		putFile(t, path)
	}
	env := driver.Environment{Private: account}
	for range 2 { // A conversation that has gone is no error.
		if err := driver.Forget(t.Context(), "claude", env, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range at(id) {
		if !isGone(path) {
			t.Errorf("%s is still there", path)
		}
	}
	for _, path := range kept {
		if isGone(path) {
			t.Errorf("%s was removed", path)
		}
	}
	for _, bad := range []string{"", "..", "../x", "-y", "a/b"} {
		if driver.Forget(t.Context(), "claude", env, bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// The answers are those of codex 0.180.0.
func TestForgetCodex(t *testing.T) {
	for name, answer := range map[string]string{
		"there":     `"result":{}`,
		"not there": `"error":{"code":-32600,"message":"no rollout found for thread id one"}`,
		"broken":    `"error":{"code":-32603,"message":"disk is full"}`,
	} {
		t.Run(name, func(t *testing.T) {
			env := clifixture.Environment(t, recording(t, `{"start":{"arguments":["app-server"]}}`,
				`{"in":{"id":1,"jsonrpc":"2.0","method":"initialize","params":"$_"}}`, `{"out":{"id":1,"result":{}}}`,
				`{"in":{"jsonrpc":"2.0","method":"initialized","params":"$_"}}`,
				`{"in":{"id":2,"jsonrpc":"2.0","method":"thread/delete","params":{"threadId":"one"}}}`, `{"out":{"id":2,`+answer+`}}`))
			if err := driver.Forget(t.Context(), "codex", env, "one"); (err != nil) != (name == "broken") {
				t.Fatal(err)
			}
		})
	}
}

// The answers are those of agy 1.6.4, which leaves the folder in brain.
func TestForgetAgy(t *testing.T) {
	for name, end := range map[string][]string{
		"there":     {`{"raw":"Deleted 1 conversation(s), reclaimed 8.0 KB.\n"}`, `{"exit":0}`},
		"not there": {`{"err":"Error: conversation \"one\" not found"}`, `{"exit":1}`},
		"broken":    {`{"err":"Error: database is locked"}`, `{"exit":1}`},
	} {
		t.Run(name, func(t *testing.T) {
			env := clifixture.Environment(t, recording(t, append([]string{`{"start":{"arguments":["conversations","clean","--yes","one"]}}`}, end...)...))
			brain := filepath.Join(env.Private, ".gemini", "antigravity-cli", "brain")
			plan, other := putFile(t, filepath.Join(brain, "one", "plan.md")), putFile(t, filepath.Join(brain, "two", "plan.md"))
			err := driver.Forget(t.Context(), "agy", env, "one")
			if broken := name == "broken"; (err != nil) != broken || isGone(plan) == broken {
				t.Fatal(err, isGone(plan))
			}
			if isGone(other) {
				t.Fatal("another conversation was removed")
			}
		})
	}
}

func TestForgetOpenCodeProcess(t *testing.T) {
	if os.Getenv("KAMI_TEST_FORGET") == "" {
		return
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	fmt.Println("server listening on http://" + listener.Addr().String())
	_ = http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, password, _ := r.BasicAuth()
		switch {
		case password != "forget-password" || r.Method != http.MethodDelete:
			http.Error(w, "wrong request", http.StatusBadRequest)
		case r.URL.Path == "/api/session/ses_one":
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/session/ses_gone":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"_tag":"SessionNotFoundError","sessionID":"ses_gone","message":"Session not found: ses_gone"}`)
		default:
			http.Error(w, "no", http.StatusInternalServerError)
		}
	}))
	os.Exit(0)
}

// The answers are those of OpenCode 2.6.7.
func TestForgetOpenCode(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for id, works := range map[string]bool{"ses_one": true, "ses_gone": true, "ses_broken": false} {
		env := driver.Environment{Binary: executable, Arguments: []string{"-test.run=^TestForgetOpenCodeProcess$", "--"},
			Variables: []string{"KAMI_TEST_FORGET=1", "OPENCODE_SERVER_PASSWORD=forget-password", driver.SessionVariable + "=forget-session"}, Files: t.TempDir(), Programs: clifixture.Unconfined{}}
		if err := driver.Forget(t.Context(), "opencode", env, id); (err == nil) != works {
			t.Errorf("%s: %v", id, err)
		}
	}
}
