package cliagents

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const writerVariable = "KAMI_TEST_ACCOUNT_WRITER"

// TestMain lets the test start itself as a second Host that adds accounts, or as one
// that installs a version and is ended in the middle of it.
func TestMain(m *testing.M) {
	if root := os.Getenv(updaterVariable); root != "" {
		beUpdater(root)
	}
	if path := os.Getenv(writerVariable); path != "" {
		store, err := OpenStore(path)
		for count := 0; err == nil; count++ {
			name := fmt.Sprintf("%s-%d", os.Args[1], count)
			if _, err = store.Update(func(s *State) error {
				s.Accounts = append(s.Accounts, NewAccount(Codex, name, SignedIn))
				return nil
			}); err == nil {
				fmt.Println(name) // Saved, so it must still be there after a crash.
			}
			if os.Args[2] == fmt.Sprint(count+1) {
				os.Exit(0)
			}
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func openStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agents", "agents.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	return store, path
}

func names(t *testing.T, store *Store) map[string]bool {
	t.Helper()
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, account := range state.Accounts {
		out[account.Name] = true
	}
	return out
}

func TestStoreSurvivesAReopen(t *testing.T) {
	store, path := openStore(t)
	work, home := NewAccount(Codex, "Work", SignedIn), NewAccount(Claude, "Home", KamiSettings)
	work.Note, home.Enabled, home.ForChannels = "for clients", false, true
	if _, err := store.Update(func(s *State) error {
		s.Accounts = []Account{home, work}
		s.Installed[Codex] = Installed{Version: "0.180.0", Previous: "0.179.0", Held: []string{"0.181.0"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	again, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	state, err := again.Read()
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(state.Accounts) != fmt.Sprint([]Account{home, work}) {
		t.Fatalf("accounts or their order changed: %+v", state.Accounts)
	}
	if got := state.Installed[Codex]; got.Version != "0.180.0" || got.Previous != "0.179.0" || len(got.Held) != 1 {
		t.Fatalf("versions = %+v", got)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v, %v", info.Mode(), err)
	}
}

// Writers in this process and in others add accounts at the same time.
func TestWritersDoNotLoseEachOthersAccounts(t *testing.T) {
	store, path := openStore(t)
	const each = 15
	var wait sync.WaitGroup
	failures := make(chan error, 100)
	for writer := range 3 {
		wait.Go(func() {
			command := exec.Command(os.Args[0], fmt.Sprintf("process%d", writer), fmt.Sprint(each))
			command.Env = append(os.Environ(), writerVariable+"="+path)
			if output, err := command.CombinedOutput(); err != nil {
				failures <- fmt.Errorf("%w: %s", err, output)
			}
		})
	}
	for writer := range 3 {
		wait.Go(func() {
			for count := range each {
				if _, err := store.Update(func(s *State) error {
					s.Accounts = append(s.Accounts, NewAccount(Agy, fmt.Sprintf("local%d-%d", writer, count), SignedIn))
					return nil
				}); err != nil {
					failures <- err
				}
			}
		})
	}
	wait.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	if got := names(t, store); len(got) != 6*each {
		t.Fatalf("%d of %d accounts are left", len(got), 6*each)
	}
}

// A writer is killed at any moment. The file is then the old one or the new one,
// and holds everything that was reported as saved.
func TestStoreSurvivesACrash(t *testing.T) {
	store, path := openStore(t)
	saved := map[string]bool{}
	for round := range 12 {
		command := exec.Command(os.Args[0], fmt.Sprintf("round%d", round), "0")
		command.Env = append(os.Environ(), writerVariable+"="+path)
		var output strings.Builder
		command.Stdout = &output
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(60+round*7) * time.Millisecond)
		_ = command.Process.Kill()
		_ = command.Wait()
		lines := strings.SplitAfter(output.String(), "\n")
		for _, line := range lines {
			if name, whole := strings.CutSuffix(line, "\n"); whole {
				saved[name] = true
			}
		}
		got := names(t, store)
		for name := range saved {
			if !got[name] {
				t.Fatalf("round %d: %s was saved and is gone", round, name)
			}
		}
	}
	if len(saved) == 0 {
		t.Fatal("no writer saved anything before it was killed")
	}
}

func TestFailedChangeKeepsTheOldFile(t *testing.T) {
	store, path := openStore(t)
	if _, err := store.Update(func(s *State) error {
		s.Accounts = []Account{NewAccount(Codex, "Work", SignedIn)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	refused := errors.New("no")
	for name, change := range map[string]func(*State) error{
		"an error":     func(s *State) error { s.Accounts = nil; return refused },
		"the same id":  func(s *State) error { s.Accounts = append(s.Accounts, s.Accounts[0]); return nil },
		"a path as id": func(s *State) error { s.Accounts[0].ID = "../codex"; return nil },
		"another CLI":  func(s *State) error { s.Accounts[0].CLI = "gemini"; return nil },
	} {
		if _, err := store.Update(change); err == nil {
			t.Errorf("%s was saved", name)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatalf("the file changed:\n%s", after)
	}
}

func TestFieldsOfANewerKamiAreKept(t *testing.T) {
	store, path := openStore(t)
	newer := `{"theme":{"a":[1]},"accounts":[{"id":"abc","cli":"codex","name":"Work","enabled":true,"source":"signed-in","createdAt":"2026-12-25T00:00:00Z","colour":"red"}],
"installed":{"codex":{"version":"1.0.0","channel":"beta"}}}`
	if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(func(s *State) error {
		s.Accounts[0].Name = "Office"
		s.Accounts = append(s.Accounts, NewAccount(Claude, "Home", SignedIn))
		installed := s.Installed[Codex]
		installed.Version = "1.1.0"
		s.Installed[Codex] = installed
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var got struct {
		Theme     json.RawMessage
		Accounts  []struct{ Name, Colour string }
		Installed map[string]struct{ Version, Channel string }
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Theme) == 0 || got.Accounts[0].Colour != "red" || got.Accounts[0].Name != "Office" || len(got.Accounts) != 2 || got.Installed["codex"].Channel != "beta" || got.Installed["codex"].Version != "1.1.0" {
		t.Fatalf("lost something:\n%s", data)
	}
}

func TestAccountIDsSayNothing(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		id := NewAccount(Codex, "someone@example.com", SignedIn).ID
		if seen[id] || !identifier.MatchString(id) || strings.Contains(id, "someone") {
			t.Fatalf("id %q", id)
		}
		seen[id] = true
	}
}
