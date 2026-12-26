// Package clifixture stands in for a coding CLI in tests. It reads a recorded
// conversation, checks that it is sent what the real CLI was sent, and answers
// what the real CLI answered, after the same pauses.
//
// A recording has one JSON object per line:
//
//	{"start":{"arguments":["app-server"],"variables":{"CODEX_HOME":"$home"}}}
//	{"in":{"id":1,"method":"initialize","params":"$_"}}
//	{"after":120,"out":{"id":1,"result":{}}}
//	{"after":10,"raw":"half a li"}
//	{"err":"warning: something"}
//	{"until":"/a/file"}
//	{"after":50,"exit":1}
//
// "in" is the next line the CLI must receive, "out" a line it writes, "raw" text
// without a line end, "err" a line on its error output. "after" is the pause
// before a step, in milliseconds. "until" waits for a file, which a test creates when
// the CLI may go on. In "in", a string "$name" accepts any value and
// remembers it, and the same name stands for that value from then on, also inside
// longer strings of "out". "$_" accepts any value. An object with "...":true may
// have further fields. A recording ends when its input is closed, or with "exit".
package clifixture

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/executor"
)

// Mismatch is the exit code when the CLI was sent something else than recorded.
const Mismatch = 86

// RecordingVariable names the file to replay.
const RecordingVariable = "CLIFIXTURE_RECORDING"

type step struct {
	Start *struct {
		Arguments []any          `json:"arguments"`
		Variables map[string]any `json:"variables"`
	} `json:"start"`
	After int             `json:"after"`
	Until string          `json:"until"`
	In    json.RawMessage `json:"in"`
	Out   json.RawMessage `json:"out"`
	Raw   *string         `json:"raw"`
	Err   *string         `json:"err"`
	Exit  *int            `json:"exit"`
}

// Player replays one recording.
type Player struct {
	Arguments []string
	Variable  func(string) (string, bool)
	In        io.Reader
	Out, Err  io.Writer
	names     map[string]any
}

// Play returns the exit code of the CLI.
func (p *Player) Play(recording io.Reader) int {
	code, err := p.play(recording)
	if err != nil {
		fmt.Fprintln(p.Err, "clifixture:", err)
		return Mismatch
	}
	return code
}

func (p *Player) play(recording io.Reader) (int, error) {
	p.names = map[string]any{}
	input, steps := bufio.NewReader(p.In), bufio.NewReader(recording)
	for number := 1; ; number++ {
		line, readErr := steps.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return 0, readErr
		}
		if len(strings.TrimSpace(string(line))) > 0 {
			var s step
			decoder := json.NewDecoder(strings.NewReader(string(line)))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&s); err != nil {
				return 0, fmt.Errorf("line %d of the recording: %w", number, err)
			}
			time.Sleep(time.Duration(s.After) * time.Millisecond)
			if s.Exit != nil {
				return *s.Exit, nil
			}
			if err := p.take(s, input); err != nil {
				return 0, fmt.Errorf("line %d of the recording: %w", number, err)
			}
		}
		if readErr != nil {
			break
		}
	}
	if extra, err := input.ReadBytes('\n'); len(extra) > 0 {
		return 0, fmt.Errorf("the recording is over, but this arrived: %s", extra)
	} else if !errors.Is(err, io.EOF) {
		return 0, err
	}
	return 0, nil
}

func (p *Player) take(s step, input *bufio.Reader) error {
	switch {
	case s.Start != nil:
		if s.Start.Arguments != nil {
			actual := make([]any, len(p.Arguments))
			for index, argument := range p.Arguments {
				actual[index] = argument
			}
			if err := p.match(s.Start.Arguments, actual, "arguments"); err != nil {
				return err
			}
		}
		for name, want := range s.Start.Variables {
			value, found := p.Variable(name)
			if want == nil {
				if found {
					return fmt.Errorf("the variable %s should not be set", name)
				}
				continue
			}
			if !found {
				return fmt.Errorf("the variable %s is not set", name)
			}
			if err := p.match(want, value, name); err != nil {
				return err
			}
		}
	case s.Until != "":
		for {
			if _, err := os.Stat(s.Until); err == nil {
				return nil
			}
			time.Sleep(time.Millisecond)
		}
	case s.In != nil:
		line, err := input.ReadBytes('\n')
		if err != nil {
			return fmt.Errorf("expected %s, but the input ended with %q: %w", s.In, line, err)
		}
		var want, got any
		if err := json.Unmarshal(s.In, &want); err != nil {
			return err
		}
		if err := json.Unmarshal(line, &got); err != nil {
			return fmt.Errorf("received a line that is not JSON: %q", line)
		}
		if err := p.match(want, got, ""); err != nil {
			return fmt.Errorf("%w\nexpected %s\nreceived %s", err, s.In, line)
		}
	case s.Out != nil:
		var value any
		if err := json.Unmarshal(s.Out, &value); err != nil {
			return err
		}
		data, err := json.Marshal(p.fill(value))
		if err != nil {
			return err
		}
		_, err = p.Out.Write(append(data, '\n'))
		return err
	case s.Raw != nil:
		_, err := io.WriteString(p.Out, *s.Raw)
		return err
	case s.Err != nil:
		_, err := fmt.Fprintln(p.Err, *s.Err)
		return err
	}
	return nil
}

var placeholder = regexp.MustCompile(`\$[A-Za-z][A-Za-z0-9]*`)

func (p *Player) match(want, got any, at string) error {
	switch want := want.(type) {
	case string:
		if want == "$_" {
			return nil
		}
		if placeholder.FindString(want) == want && want != "" {
			known, found := p.names[want]
			if !found {
				p.names[want] = got
				return nil
			}
			if !reflect.DeepEqual(known, got) {
				return fmt.Errorf("%s: %v is not the earlier %s, %v", at, got, want, known)
			}
			return nil
		}
	case map[string]any:
		actual, ok := got.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: %v is not an object", at, got)
		}
		open := want["..."] == true
		for name, value := range want {
			if name == "..." {
				continue
			}
			if _, found := actual[name]; !found {
				return fmt.Errorf("%s.%s is missing", at, name)
			}
			if err := p.match(value, actual[name], at+"."+name); err != nil {
				return err
			}
		}
		for name := range actual {
			if _, found := want[name]; !found && !open {
				return fmt.Errorf("%s.%s was not in the recording", at, name)
			}
		}
		return nil
	case []any:
		actual, ok := got.([]any)
		if !ok || len(actual) != len(want) {
			return fmt.Errorf("%s: %v does not match %v", at, got, want)
		}
		for index := range want {
			if err := p.match(want[index], actual[index], fmt.Sprintf("%s[%d]", at, index)); err != nil {
				return err
			}
		}
		return nil
	}
	if !reflect.DeepEqual(want, got) {
		return fmt.Errorf("%s: %v is not %v", at, got, want)
	}
	return nil
}

// fill puts remembered values in place of their names.
func (p *Player) fill(value any) any {
	switch value := value.(type) {
	case string:
		if known, found := p.names[value]; found {
			return known
		}
		return placeholder.ReplaceAllStringFunc(value, func(name string) string {
			if known, found := p.names[name]; found {
				return fmt.Sprint(known)
			}
			return name
		})
	case map[string]any:
		for name := range value {
			value[name] = p.fill(value[name])
		}
	case []any:
		for index := range value {
			value[index] = p.fill(value[index])
		}
	}
	return value
}

// init makes every program that imports this package a stand-in when it is
// started with a recording, so a test can start itself as its CLI.
func init() {
	if path := os.Getenv(RecordVariable); path != "" {
		os.Exit(record(path, os.Getenv(ProgramVariable)))
	}
	if script := os.Getenv(ScriptVariable); script != "" {
		if err := serveCodex(script, os.Getenv("CODEX_HOME"), os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "clifixture:", err)
			os.Exit(Mismatch)
		}
		os.Exit(0)
	}
	path := os.Getenv(RecordingVariable)
	if path == "" {
		return
	}
	recording, err := os.Open(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "clifixture:", err)
		os.Exit(Mismatch)
	}
	player := Player{Arguments: os.Args[1:], Variable: os.LookupEnv, In: os.Stdin, Out: os.Stdout, Err: os.Stderr}
	os.Exit(player.Play(recording))
}

// Environment returns one in which a driver starts the recording instead of its CLI.
func Environment(t testing.TB, recording string, variables ...string) driver.Environment {
	t.Helper()
	path, err := filepath.Abs(recording)
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	variables = append(variables, "PATH="+os.Getenv("PATH"), "HOME="+folder, "TMPDIR="+folder,
		driver.SessionVariable+"=fixture-"+filepath.Base(folder), RecordingVariable+"="+path)
	return driver.Environment{Binary: program, Variables: variables, Private: folder, Files: t.TempDir(), Tools: t.TempDir(), Programs: Unconfined{}}
}

// Unconfined starts programs without a sandbox, for tests on any computer.
type Unconfined struct{}

func (Unconfined) Program(_ executor.Access, environment []string, path string, arguments ...string) (*executor.Program, error) {
	command := exec.Command(path, arguments...)
	command.Env = append([]string{}, environment...)
	return executor.NewProgram(command), nil
}
