package host

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"kami/internal/cliagents"
	"kami/internal/testsupport/clifixture"
)

// Without accounts nothing is downloaded, and a damaged list of them is a problem for
// the agents and not for the Host.
func TestTheHostStartsAndStopsWithoutAgents(t *testing.T) {
	for name, content := range map[string]string{"no list": "", "a damaged list": "{\"accounts\":", "an empty list": "{}"} {
		root := t.TempDir()
		state := cliagents.Folders{Root: root}.State()
		if content != "" {
			if err := os.MkdirAll(filepath.Dir(state), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(state, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		stop := keepAgentsCurrent(t.Context(), root, clifixture.Unconfined{}, func(bool) []string { return nil }, func(string, any) {})
		began := time.Now()
		stop()
		if waited := time.Since(began); waited > 5*time.Second {
			t.Errorf("%s: stopping took %s", name, waited)
		}
		if kept, err := os.ReadFile(state); content != "" && (err != nil || string(kept) != content) {
			t.Errorf("%s: became %q %v", name, kept, err)
		}
		if entries, _ := os.ReadDir(cliagents.Folders{Root: root}.Installs()); len(entries) > 0 {
			t.Errorf("%s: %v were installed", name, entries)
		}
	}
}

func TestHostReloadsModelsAfterAVersionSwitch(t *testing.T) {
	folders := cliagents.Folders{Root: t.TempDir()}
	store, err := cliagents.OpenStore(folders.State())
	if err != nil {
		t.Fatal(err)
	}
	account := cliagents.NewAccount(cliagents.Codex, "local fixture", cliagents.SignedIn)
	if _, err = store.Update(func(s *cliagents.State) error { s.Accounts = []cliagents.Account{account}; return nil }); err != nil {
		t.Fatal(err)
	}
	registry := clifixture.NewRegistry(t)
	installs, err := cliagents.OpenInstalls(t.Context(), cliagents.InstallOptions{Folders: folders, Store: store, Programs: clifixture.Unconfined{}, Client: registry.Client})
	if err != nil {
		t.Fatal(err)
	}
	defer installs.Close()
	lists := cliagents.NewModelLists(installs, cliagents.Environments{Folders: folders, Programs: clifixture.Unconfined{}, Home: func(bool) []string { return nil }})
	var changes []cliagents.ModelsChanged
	installs.Tell = agentUpdateEvents(t.Context(), lists, func(name string, data any) {
		if name == "agent.models.changed" {
			changes = append(changes, data.(cliagents.ModelsChanged))
		}
	})
	publish := func(version, model string) {
		registry.Answer("https://registry.npmjs.org/@openai/codex/latest", map[string]string{"name": "@openai/codex", "version": version})
		spec, _ := cliagents.SpecOf(cliagents.Codex)
		program, err := spec.Program("", runtime.GOARCH)
		if err != nil {
			t.Fatal(err)
		}
		platform := map[string]string{"amd64": "linux-x64", "arm64": "linux-arm64"}[runtime.GOARCH]
		registry.Publish("@openai/codex", version+"-"+platform, map[string]clifixture.File{
			strings.TrimPrefix(program, "package/"): {Program: true, Content: "#!/bin/sh\ncase \"$*\" in *--version*) echo " + version + "; exit;; esac\n" + `while read -r line; do
case "$line" in
*model/list*) echo '{"id":2,"result":{"data":[{"id":"` + model + `","displayName":"` + model + `"}]}}';;
*) echo '{"id":1,"result":{"userAgent":"catalog"}}';;
esac
done`},
		})
	}
	publish("1.0.0", "old")
	if _, err := installs.Install(t.Context(), cliagents.Codex); err != nil {
		t.Fatal(err)
	}
	publish("1.1.0", "new")
	if _, err := installs.Update(t.Context(), cliagents.Codex); err != nil {
		t.Fatal(err)
	}
	if len(changes) < 2 {
		t.Fatalf("no account model changes after switches: %v", changes)
	}
	last := changes[len(changes)-1]
	if last.AccountID != account.ID || last.Version != "1.1.0" || len(last.Added) != 1 || last.Added[0].ID != "new" || len(last.Removed) != 1 || last.Removed[0].ID != "old" {
		t.Fatalf("%+v", last)
	}
	if version, err := installs.Hold(cliagents.Codex, "1.1.0"); err != nil || version != "1.0.0" {
		t.Fatalf("rollback %q: %v", version, err)
	}
	last = changes[len(changes)-1]
	if last.Version != "1.0.0" || len(last.Added) != 1 || last.Added[0].ID != "old" || len(last.Removed) != 1 || last.Removed[0].ID != "new" {
		t.Fatalf("models after rollback: %+v", last)
	}

}
