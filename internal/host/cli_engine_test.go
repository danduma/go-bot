package host

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kami/enginebridge"
	sessionformat "kami/harness/session"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/testsupport/clifixture"
)

func TestHostCLIEngineSurvivesHostRestart(t *testing.T) {
	settings, _ := hostTestAccount(t)
	root := t.TempDir()
	open := func() *hostCLIAgents {
		t.Helper()
		h, err := openHostCLIAgents(t.Context(), root, clifixture.Unconfined{}, func(bool) []string { return nil }, settings, func(string, any) {}, cliagent.Options{}, taskHooks{})
		if err != nil || h == nil {
			t.Fatalf("open CLI runtime: %v", err)
		}
		t.Cleanup(func() {
			if err := h.Close(context.Background()); err != nil {
				t.Error(err)
			}
		})
		return h
	}
	h := open()
	if h.Engine.Backend == nil || h.Manager.Accounts == nil {
		t.Fatal("engine has no managed accounts")
	}
	if h.Engine.Root != (cliagents.Folders{Root: root}).Session("") {
		t.Fatalf("journal root: %s", h.Engine.Root)
	}
	s, err := h.Engine.Create(t.Context(), enginebridge.SessionOptions{Workspace: filepath.Join(root, "work"), Scope: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	ref := s.Ref()
	if active, _ := h.Engine.ExtraActivity(); active {
		t.Fatal("an empty session keeps the Host awake")
	}
	if err := h.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Engine.Create(t.Context(), enginebridge.SessionOptions{}); err == nil {
		t.Fatal("shutdown still accepts new sessions")
	}
	next := open()
	if _, err := next.Engine.Resume(t.Context(), ref); err != nil {
		t.Fatalf("resume after Host restart: %v", err)
	}
	if err := next.Engine.DeleteScope(t.Context(), "fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := next.Engine.Resume(t.Context(), ref); err == nil {
		t.Fatal("deleted scope survived")
	}
}

func TestHostCLIUsageAndQuotaReachAccountEvents(t *testing.T) {
	settings, _ := hostTestAccount(t)
	var usage hostCLIUsage
	h, err := openHostCLIAgents(t.Context(), t.TempDir(), clifixture.Unconfined{}, func(bool) []string { return nil }, settings, func(name string, data any) {
		if name == "agent.usage.changed" {
			usage = data.(hostCLIUsage)
		}
	}, cliagent.Options{}, taskHooks{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(context.Background())
	account := cliagents.NewAccount(cliagents.Codex, "synthetic", cliagents.SignedIn)
	account.Enabled = false // No install or vendor calls in this test.
	if _, err := h.Manager.Accounts.Installs.Store.Update(func(s *cliagents.State) error { s.Accounts = append(s.Accounts, account); return nil }); err != nil {
		t.Fatal(err)
	}
	used := driver.Usage{Input: 12, Output: 3}
	h.Engine.Backend.Observe(account.ID, driver.Event{Kind: driver.UsageChanged, Usage: &used})
	if usage.AccountID != account.ID || usage.Usage != used {
		t.Fatalf("usage: %+v", usage)
	}
	quota := driver.Quota{Known: true, CheckedAt: time.Now(), Windows: []driver.Window{{Name: "weekly", UsedPercent: 50}}}
	h.Engine.Backend.Observe(account.ID, driver.Event{Kind: driver.QuotaChanged, Quota: &quota})
	statuses, err := h.Manager.Accounts.Status()
	if err != nil || len(statuses) != 1 {
		t.Fatalf("accounts: %+v %v", statuses, err)
	}
	if len(statuses[0].Quota.Windows) != 1 || statuses[0].Quota.Windows[0].UsedPercent != 50 {
		t.Fatalf("quota: %+v", statuses[0].Quota)
	}
}

func TestHostCLIActivityIncludesExistingChannels(t *testing.T) {
	since := time.Now().Add(-time.Minute)
	channels := func() (sessionformat.ActivitySnapshot, error) {
		return sessionformat.ActivitySnapshot{Idle: false, Since: since}, nil
	}
	settings, _ := hostTestAccount(t)
	h, err := openHostCLIAgents(t.Context(), t.TempDir(), clifixture.Unconfined{}, func(bool) []string { return nil }, settings, func(string, any) {}, cliagent.Options{}, taskHooks{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(context.Background())
	for _, runtime := range []*hostCLIAgents{nil, h} {
		got, err := runtime.Activity(channels)()
		if err != nil || got.Idle || !got.Since.Equal(since) {
			t.Fatalf("channel activity: %+v %v", got, err)
		}
	}
}

func TestHostCLIEngineKeepsChatAvailableWithDamagedAccountList(t *testing.T) {
	settings, _ := hostTestAccount(t)
	root := t.TempDir()
	state := (cliagents.Folders{Root: root}).State()
	if err := os.MkdirAll(filepath.Dir(state), 0700); err != nil {
		t.Fatal(err)
	}
	content := []byte(`{"accounts":`)
	if err := os.WriteFile(state, content, 0600); err != nil {
		t.Fatal(err)
	}
	h, err := openHostCLIAgents(t.Context(), root, clifixture.Unconfined{}, func(bool) []string { return nil }, settings, func(string, any) {}, cliagent.Options{}, taskHooks{})
	if err != nil || h != nil {
		t.Fatalf("damaged agents prevented chat startup: %v %v", h, err)
	}
	if err := h.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile(state)
	if err != nil || string(kept) != string(content) {
		t.Fatalf("account list was replaced: %q %v", kept, err)
	}
}

func TestHostCLIEngineKeepsChatAvailableWithDamagedJournal(t *testing.T) {
	settings, _ := hostTestAccount(t)
	root := t.TempDir()
	folder := (cliagents.Folders{Root: root}).Session("7b0f4a53-6a0e-4c0c-9a51-3d3f7f1f0c11")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	journal, content := filepath.Join(folder, "journal.jsonl"), "not json\n"
	if err := os.WriteFile(journal, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := openHostCLIAgents(t.Context(), root, clifixture.Unconfined{}, func(bool) []string { return nil }, settings, func(string, any) {}, cliagent.Options{}, taskHooks{})
	if err != nil || h != nil {
		t.Fatalf("damaged journal prevented chat startup: %v %v", h, err)
	}
	kept, err := os.ReadFile(journal)
	if err != nil || string(kept) != content {
		t.Fatalf("journal was replaced: %q %v", kept, err)
	}
}
