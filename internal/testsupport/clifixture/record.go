package clifixture

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

// These variables make a program that imports this package stand between a driver and
// the real CLI, and write what they say to each other in the form of a recording.
const (
	RecordVariable  = "CLIFIXTURE_RECORD"  // the file to write
	ProgramVariable = "CLIFIXTURE_PROGRAM" // the real CLI
)

type tape struct {
	mu   sync.Mutex
	file *os.File
	last time.Time
}

func (t *tape) add(kind string, value any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	step := map[string]any{kind: value}
	now := time.Now()
	if pause := now.Sub(t.last).Milliseconds(); pause > 0 && kind != "in" && kind != "start" {
		step["after"] = pause
	}
	t.last = now
	var line bytes.Buffer
	encoder := json.NewEncoder(&line)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(step)
	_, _ = t.file.Write(line.Bytes())
}

// pass copies lines and records each one before it goes on.
func (t *tape) pass(from io.Reader, to io.Writer, kind string) {
	lines := bufio.NewReader(from)
	for {
		line, err := lines.ReadBytes('\n')
		if text := strings.TrimSuffix(string(line), "\n"); len(line) > 0 {
			switch {
			case kind == "err":
				t.add(kind, text)
			case json.Valid(line):
				t.add(kind, json.RawMessage(text))
			default:
				t.add("raw", string(line))
			}
			if _, err := to.Write(line); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func record(path, program string) int {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "clifixture:", err)
		return Mismatch
	}
	defer file.Close()
	t := &tape{file: file, last: time.Now()}
	t.add("start", map[string]any{"arguments": os.Args[1:]})
	// The CLI is in the same group, and gets the signal too.
	signal.Ignore(syscall.SIGTERM)
	command := exec.Command(program, os.Args[1:]...)
	input, inErr := command.StdinPipe()
	output, outErr := command.StdoutPipe()
	problems, errErr := command.StderrPipe()
	if err := errors.Join(inErr, outErr, errErr, command.Start()); err != nil {
		fmt.Fprintln(os.Stderr, "clifixture:", err)
		return Mismatch
	}
	go func() {
		t.pass(os.Stdin, input, "in")
		_ = input.Close()
	}()
	var reading sync.WaitGroup
	reading.Go(func() { t.pass(output, os.Stdout, "out") })
	reading.Go(func() { t.pass(problems, os.Stderr, "err") })
	reading.Wait()
	_ = command.Wait()
	code := command.ProcessState.ExitCode()
	t.add("exit", code)
	return code
}
