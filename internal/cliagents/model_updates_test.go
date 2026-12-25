package cliagents

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSwitchReloadsEveryAccountAndKeepsLastGoodModels(t *testing.T) {
	c := newComputer(t)
	publish := func(version, models string) {
		c.codex(version, `while read -r line; do
case "$line" in
*model/list*) echo '{"id":2,"result":{"data":`+models+`}}';;
*) echo '{"id":1,"result":{"userAgent":"catalog"}}';;
esac
done`)
	}
	publish("1.0.0", `[{"id":"first","displayName":"First"},{"id":"shared","displayName":"Shared"}]`)
	i := c.open()
	c.install(i, Codex, "1.0.0")
	first, second := NewAccount(Codex, "first", SignedIn), NewAccount(Codex, "second", SignedIn)
	second.Enabled = false // all accounts of the CLI, including disabled ones
	_, err := i.Store.Update(func(s *State) error {
		s.Accounts = []Account{first, second, NewAccount(Agy, "other", SignedIn)}
		return nil
	})
	must(t, err)
	lists := NewModelLists(i, Environments{Folders: c.folders, Programs: c.programs(), Home: func(bool) []string { return nil }})
	changes, err := lists.Refresh(t.Context(), Codex)
	must(t, err)
	same(t, "account count", len(changes), 2)
	for _, change := range changes {
		same(t, "first load", len(change.Added), 2)
	}
	publish("1.1.0", `[{"id":"shared","displayName":"Shared"},{"id":"new","displayName":"New"}]`)
	c.update(i, Codex, "1.1.0")
	changes, err = lists.Refresh(t.Context(), Codex)
	must(t, err)
	for _, change := range changes {
		same(t, "added", change.Added[0].ID, "new")
		same(t, "removed", change.Removed[0].ID, "first")
		same(t, "version", change.Version, "1.1.0")
	}
	// A failed refresh must not replace a useful list with an empty one.
	publish("1.2.0", `[]`)
	c.update(i, Codex, "1.2.0")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	changes, err = lists.Refresh(ctx, Codex)
	if err == nil || !strings.Contains(err.Error(), "no models") || len(changes) != 0 {
		t.Fatalf("%v %v", changes, err)
	}
	same(t, "last good models", len(lists.List(first.ID)), 2)
	same(t, "last good model", lists.List(first.ID)[1].ID, "new")
	copy := lists.List(first.ID)
	copy[0].ID = "changed"
	same(t, "returned copy", lists.List(first.ID)[0].ID, "shared")
}
