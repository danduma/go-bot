package driver_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

func byHand(t *testing.T, script string) (driver.Environment, string) {
	t.Helper()
	folder := t.TempDir()
	program := filepath.Join(folder, "cli")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return driver.Environment{Binary: program, Arguments: []string{"--own"}, Variables: []string{"PATH=/usr/bin:/bin", driver.SessionVariable + "=run-" + filepath.Base(filepath.Dir(folder)) + filepath.Base(folder)},
		Programs: clifixture.Unconfined{}}, folder
}

func savedProcessEnds(t *testing.T, file string) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a program goes on")
		}
	}
}

func TestRunByHandPassesEverythingThrough(t *testing.T) {
	env, folder := byHand(t, `echo "$*"; pwd; cat; echo no >&2; exit 7`)
	var out, errOut bytes.Buffer
	code, err := driver.Run(t.Context(), env, folder, driver.Streams{In: strings.NewReader("said"), Out: &out, Err: &errOut}, "a b", "c")
	if err != nil || code != 7 || errOut.String() != "no\n" {
		t.Fatal(code, err, errOut.String())
	}
	if !strings.HasPrefix(out.String(), "--own a b c\n") || !strings.Contains(out.String(), filepath.Base(folder)+"\nsaid") {
		t.Fatalf("%q", out.String())
	}
}

func TestRunByHandTellsOfASignal(t *testing.T) {
	env, folder := byHand(t, `kill -TERM $$`)
	if code, err := driver.Run(t.Context(), env, folder, driver.Streams{Out: io.Discard, Err: io.Discard}); err != nil || code != 128+int(syscall.SIGTERM) {
		t.Fatal(code, err)
	}
}

// Whoever types does not have to end the input, and a command left behind ends with the CLI.
func TestRunByHandLeavesNothingBehind(t *testing.T) {
	env, folder := byHand(t, `sleep 60 & echo $! > left; echo done`)
	typing, _ := io.Pipe()
	defer typing.Close()
	var out bytes.Buffer
	code, err := driver.Run(t.Context(), env, folder, driver.Streams{In: typing, Out: &out, Err: io.Discard})
	if err != nil || code != 0 || out.String() != "done\n" {
		t.Fatal(code, err, out.String())
	}
	savedProcessEnds(t, filepath.Join(folder, "left"))
}

func TestRunByHandStopsWithItsCaller(t *testing.T) {
	env, folder := byHand(t, `trap '' TERM; echo $$ > self; echo ready; while :; do sleep 0.1; done`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader, writer := io.Pipe()
	go func() { _, _ = reader.Read(make([]byte, 1)); cancel(); _, _ = io.Copy(io.Discard, reader) }()
	if _, err := driver.Run(ctx, env, folder, driver.Streams{Out: writer, Err: io.Discard}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	savedProcessEnds(t, filepath.Join(folder, "self"))
}
