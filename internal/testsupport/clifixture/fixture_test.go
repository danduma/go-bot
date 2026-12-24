package clifixture

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func play(t *testing.T, recording, input string, arguments ...string) (int, string, string) {
	t.Helper()
	var out, failure bytes.Buffer
	variables := map[string]string{"CODEX_HOME": "/account"}
	player := Player{Arguments: arguments, Variable: func(name string) (string, bool) { value, found := variables[name]; return value, found },
		In: strings.NewReader(input), Out: &out, Err: &failure}
	return player.Play(strings.NewReader(recording)), out.String(), failure.String()
}

const conversation = `
{"start":{"arguments":["app-server"],"variables":{"CODEX_HOME":"$home","OPENAI_API_KEY":null}}}
{"in":{"id":1,"method":"start","params":{"message":"$message","...":true}}}
{"after":30,"out":{"id":1,"echo":"$message","text":"in $home"}}
{"err":"a warning"}
{"in":{"id":2,"message":"$message"}}
{"raw":"half a li"}
{"exit":3}
`

func TestReplaysWhatWasRecorded(t *testing.T) {
	started := time.Now()
	code, out, failure := play(t, conversation, `{"method":"start","id":1,"params":{"message":"m-1","effort":"high"}}
{"id":2,"message":"m-1"}
`, "app-server")
	if code != 3 || out != `{"echo":"m-1","id":1,"text":"in /account"}`+"\nhalf a li" || failure != "a warning\n" {
		t.Fatalf("code %d, output %q, errors %q", code, out, failure)
	}
	if time.Since(started) < 30*time.Millisecond {
		t.Fatal("the recorded pause was left out")
	}
}

func TestRefusesWhatWasNotRecorded(t *testing.T) {
	const first = `{"id":1,"method":"start","params":{"message":"m-1"}}` + "\n"
	for name, test := range map[string]struct {
		input, says string
		arguments   []string
	}{
		"another argument": {first, "arguments", []string{"exec"}},
		"another value":    {`{"id":1,"method":"stop","params":{"message":"m-1"}}` + "\n", "method", nil},
		"a field too many": {`{"id":1,"method":"start","params":{"message":"m-1"},"more":1}` + "\n", "more was not in the recording", nil},
		"a field missing":  {`{"id":1,"params":{"message":"m-1"}}` + "\n", "method is missing", nil},
		"a changed id":     {first + `{"id":2,"message":"m-2"}` + "\n", "not the earlier $message", nil},
		"no more input":    {first, "input ended", nil},
	} {
		arguments := test.arguments
		if arguments == nil {
			arguments = []string{"app-server"}
		}
		if code, _, failure := play(t, conversation, test.input, arguments...); code != Mismatch || !strings.Contains(failure, test.says) {
			t.Errorf("%s: code %d, errors %q", name, code, failure)
		}
	}
	if code, _, failure := play(t, `{"in":{"id":1}}`, "{\"id\":1}\n{\"id\":2}\n"); code != Mismatch || !strings.Contains(failure, "recording is over") {
		t.Errorf("an extra line: code %d, errors %q", code, failure)
	}
}

// A driver starts the stand-in the way it starts its CLI.
func TestRunsAsAProgram(t *testing.T) {
	recording := t.TempDir() + "/recording.jsonl"
	if err := os.WriteFile(recording, []byte("{\"in\":{\"id\":\"$id\"}}\n{\"out\":{\"id\":\"$id\"}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := Environment(t, recording)
	program, err := env.Programs.Program(env.Access, env.Variables, env.Binary)
	if err != nil {
		t.Fatal(err)
	}
	input, _ := program.StdinPipe()
	output, _ := program.StdoutPipe()
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(input, "{\"id\":\"x\"}\n")
	_ = input.Close()
	answer, _ := io.ReadAll(output)
	if err := program.Wait(); err != nil || string(answer) != "{\"id\":\"x\"}\n" {
		t.Fatalf("%q %v", answer, err)
	}
}
