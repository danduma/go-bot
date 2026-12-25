package driver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

// missingVariable makes the test program a server like OpenCode's, without one of
// its operations.
const missingVariable = "KAMI_TEST_OPENCODE_WITHOUT"

func TestMain(m *testing.M) {
	if without, found := os.LookupEnv(missingVariable); found {
		beOpenCode(without)
	}
	if deaths, found := os.LookupEnv(fakeVariable); found {
		beClaude(deaths)
	}
	os.Exit(m.Run())
}

func beOpenCode(without string) {
	paths := map[string]map[string]any{}
	for _, operation := range []string{"post /api/session", "post /api/session/{sessionID}/prompt", "post /api/session/{sessionID}/interrupt", "post /api/session/{sessionID}/model",
		"get /api/session/{sessionID}/message", "get /api/event"} {
		method, path, _ := strings.Cut(operation, " ")
		if operation == without {
			method = "patch"
		}
		paths[path] = map[string]any{method: map[string]any{}}
	}
	mux := http.NewServeMux()
	answer := func(path string, value any) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if _, password, _ := r.BasicAuth(); password != os.Getenv("OPENCODE_SERVER_PASSWORD") || path == without {
				http.Error(w, "no", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(value)
		})
	}
	answer("/api/info", map[string]string{"version": "2.0.0"})
	answer("/openapi.json", map[string]any{"paths": paths})
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	fmt.Println("a line before it\nserver listening on http://" + server.Addr().String())
	_ = http.Serve(server, mux)
	os.Exit(1)
}

func TestCheckOpenCode(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for without, says := range map[string]string{"": "", "/api/info": "401", "post /api/session/{sessionID}/prompt": "POST /api/session/{sessionID}/prompt", "get /api/event": "GET /api/event"} {
		env := driver.Environment{Binary: executable, Files: t.TempDir(), Programs: clifixture.Unconfined{},
			Variables: []string{driver.SessionVariable + "=check-" + filepath.Base(t.TempDir()) + without, "OPENCODE_SERVER_PASSWORD=secret", missingVariable + "=" + without}}
		err := driver.CheckOpenCode(t.Context(), env)
		if says == "" && err != nil || says != "" && (err == nil || !strings.Contains(err.Error(), says)) {
			t.Errorf("without %q: %v", without, err)
		}
	}
}

func TestChecksOfTheOthers(t *testing.T) {
	codex := `{"start":{"arguments":["app-server"]}}
{"in":{"id":1,"method":"initialize","params":"$_"}}
`
	recorded, err := os.ReadFile(recorded("signed-out.1"))
	if err != nil {
		t.Fatal(err)
	}
	// Without the arguments, as it gets tools as well, and without the end.
	claude := strings.ReplaceAll(string(recorded[bytes.IndexByte(recorded, '\n')+1:bytes.LastIndex(recorded, []byte(`{"after"`))]), `"content":"Hello."`, `"content":"$text"`)
	greeting := strings.Join(claudeHello, "\n") + "\n" + hears("m") + "\n" + strings.Join(begins("m"), "\n") + "\n"
	acp := `{"start":{"arguments":["acp"]}}
{"in":{"jsonrpc":"2.0","id":1,"method":"initialize","params":"$_"}}
`
	for name, test := range map[string]struct {
		check           func(context.Context, driver.Environment) error
		recording, says string
	}{
		"codex":                              {driver.CheckCodex, codex + `{"out":{"method":"configWarning","params":{}}}` + "\n" + `{"out":{"id":1,"result":{"userAgent":"kami/0.180.0"}}}`, ""},
		"codex refuses":                      {driver.CheckCodex, codex + `{"out":{"id":1,"error":{"message":"Invalid request"}}}`, "Invalid request"},
		"codex ends":                         {driver.CheckCodex, codex + `{"err":"error: no such command"}` + "\n" + `{"exit":2}`, "code 2: error: no such command"},
		"claude without a record":            {driver.Claude{}.Check, claude, "did not record"},
		"claude without models":              {driver.CheckClaude, claudeHello[0] + "\n" + `{"out":{"type":"control_response","response":{"subtype":"success","request_id":"$hello","response":{}}}}`, "named no models"},
		"claude is cut short":                {driver.CheckClaude, claudeHello[0] + "\n" + `{"raw":"{\"type\":\"contr"}` + "\n" + `{"exit":0}`, "ended with code 0"},
		"claude ends":                        {driver.CheckClaude, greeting + `{"err":"a bug"}` + "\n" + `{"exit":1}`, "ended with code 1: a bug"},
		"claude ends later":                  {driver.CheckClaude, greeting + repeats("m") + "\n" + says("One.") + "\n" + `{"err":"a bug"}` + "\n" + `{"exit":1}`, "ended with code 1: a bug"},
		"claude does not repeat the message": {driver.CheckClaude, greeting + ends, "without repeating the message"},
		"claude ends a turn in another way":  {driver.CheckClaude, greeting + repeats("m") + "\n" + `{"out":{"type":"result","is_error":"perhaps"}}`, "could not read"},
		"acp":                                {driver.CheckACP, acp + `{"out":{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}}`, ""},
		"acp of a later kind":                {driver.CheckACP, acp + `{"out":{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":2}}}`, "initialize was answered with"},
	} {
		t.Run(name, func(t *testing.T) {
			recording := filepath.Join(t.TempDir(), "recording.jsonl")
			if err := os.WriteFile(recording, []byte(test.recording+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			err := test.check(t.Context(), clifixture.Environment(t, recording))
			if test.says == "" && err != nil || test.says != "" && (err == nil || !strings.Contains(err.Error(), test.says)) {
				t.Errorf("%v, want %q", err, test.says)
			}
		})
	}
}

func TestCheckClaude(t *testing.T) {
	if err := (driver.Claude{}).Check(t.Context(), fakeEnvironment(t, 0)); err != nil {
		t.Error(err)
	}
}

// Claude Code can begin another turn by itself, and record it, before the check has read
// that the first one ended. Only a message that Kami did not send is wrong there.
func TestCheckClaudeWithAnotherTurnInTheRecord(t *testing.T) {
	for origin, says := range map[string]string{"task_notification": "", "human": "did not record"} {
		env := fakeEnvironment(t, 0)
		env.Variables = append(env.Variables, followsVariable+"="+origin)
		err := driver.CheckClaude(t.Context(), env)
		if says == "" && err != nil || says != "" && (err == nil || !strings.Contains(err.Error(), says)) {
			t.Errorf("a second turn from %q: %v, want %q", origin, err, says)
		}
	}
}

func TestACheckEndsInTime(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	folder := t.TempDir()
	env := driver.Environment{Binary: "/bin/sh", Arguments: []string{"-c", "echo thinking >&2; sleep 60"}, Files: folder, Programs: clifixture.Unconfined{},
		Variables: []string{"PATH=/usr/bin:/bin", driver.SessionVariable + "=slow-" + filepath.Base(folder)}}
	within(t, 10*time.Second, "a check of a silent CLI", func() {
		if err := driver.CheckCodex(ctx, env); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "thinking") {
			t.Error(err)
		}
	})
}
