package cliagents

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kami/internal/cliagents/driver"
)

func TestShellRunsOnTheChosenAccount(t *testing.T) {
	p := newPeople(t, slowly)
	p.codex("1.0.0", `case "$*" in *by-hand*) echo "$*"; cat "$CODEX_HOME/auth.json"; cat; exit 3;; *wait*) echo ready; read -r never;; esac
`+accountCodex)
	first, second := p.signedIn("", "anna"), p.signedIn("", "ben")
	account := func(id string) Account { return p.status(id).Account }
	folder := filepath.Join(p.root, "workspaces", "shell")
	must(t, os.MkdirAll(folder, 0o700))
	for id, who := range map[string]string{first: "anna", second: "ben"} {
		var out, errOut bytes.Buffer
		code, err := p.accounts.Shell(t.Context(), Session{Account: account(id), Workspace: folder}, folder, driver.Streams{In: strings.NewReader(" typed"), Out: &out, Err: &errOut}, "by-hand", "two words")
		if err != nil || code != 3 || !strings.Contains(out.String(), "by-hand two words\n"+who+" typed") {
			t.Fatal(code, err, out.String(), errOut.String())
		}
	}
	left, err := os.ReadDir(filepath.Dir(p.folders.Session("any")))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, entry := range left {
		if strings.HasPrefix(entry.Name(), "shell-") {
			t.Errorf("%s was left behind", entry.Name())
		}
	}

	off := account(first)
	off.Enabled = false
	if _, err := p.accounts.Shell(t.Context(), Session{Account: off, Workspace: folder}, folder, driver.Streams{}, "by-hand"); err == nil {
		t.Fatal("ran on an account that is turned off")
	}
}

type toldOnce struct{ once chan struct{} }

func (w toldOnce) Write(data []byte) (int, error) {
	select {
	case w.once <- struct{}{}:
	default:
	}
	return len(data), nil
}

func TestShellEndsWithTheHost(t *testing.T) {
	p := newPeople(t, slowly)
	p.codex("1.0.0", `case "$*" in *wait*) echo ready; while :; do sleep 0.1; done;; esac
`+accountCodex)
	account := p.status(p.signedIn("", "anna")).Account
	folder := filepath.Join(p.root, "workspaces", "shell")
	must(t, os.MkdirAll(folder, 0o700))
	ready, ended := toldOnce{make(chan struct{}, 1)}, make(chan error, 1)
	go func() {
		_, err := p.accounts.Shell(context.Background(), Session{Account: account, Workspace: folder}, folder, driver.Streams{Out: ready, Err: ready}, "wait")
		ended <- err
	}()
	<-ready.once
	p.accounts.Close()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestWrappersRunTheDefaultAccount(t *testing.T) {
	folders := Folders{t.TempDir()}
	for range 2 {
		must(t, folders.WriteWrappers())
	}
	tools := t.TempDir()
	must(t, os.WriteFile(filepath.Join(tools, "kami"), []byte("#!/bin/sh\nprintf '%s|' \"$@\"\n"), 0o700))
	entries, err := os.ReadDir(folders.Wrappers())
	if err != nil || len(entries) != len(specs) {
		t.Fatal(entries, err)
	}
	for _, spec := range specs {
		command := exec.Command(filepath.Join(folders.Wrappers(), string(spec.ID)), "exec", "two words")
		command.Env = []string{"PATH=" + tools + ":/usr/bin:/bin"}
		if out, err := command.CombinedOutput(); err != nil || string(out) != "agents|shell|--default|"+string(spec.ID)+"|--|exec|two words|" {
			t.Errorf("%s: %q %v", spec.ID, out, err)
		}
	}
}

func TestOverviewNamesTheVersionToGoBackTo(t *testing.T) {
	c := newComputer(t)
	installs := c.open()
	codex := func() Program {
		t.Helper()
		all, err := installs.Overview()
		if err != nil || len(all) != len(specs) || all[0].ID != Codex {
			t.Fatal(all, err)
		}
		return all[0]
	}
	if got := codex(); got.Version != "" || got.Previous != "" || got.Installing || !got.Channels {
		t.Fatalf("%+v", got)
	}
	c.codex("1.0.0", goodCodex)
	c.install(installs, Codex, "1.0.0")
	c.codex("1.1.0", goodCodex)
	c.update(installs, Codex, "1.1.0")
	if got := codex(); got.Version != "1.1.0" || got.Previous != "1.0.0" {
		t.Fatalf("%+v", got)
	}
	if version, err := installs.Hold(Codex, "1.1.0"); err != nil || version != "1.0.0" {
		t.Fatal(version, err)
	}
	if got := codex(); got.Version != "1.0.0" || got.Previous != "" {
		t.Fatalf("%+v", got)
	}
}
