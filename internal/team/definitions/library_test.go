package definitions

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/uuid"
	"go-bot/enginebridge"
)

func testBot(name string) Bot {
	return Bot{Name: name, Title: "Engineer", Identity: "Build and verify carefully."}
}
func TestLibraryReferencesAtomicWritesAndBuiltinImmutability(t *testing.T) {
	root := t.TempDir()
	l, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := l.Catalog()
	if len(catalog.Bots) < 18 || len(catalog.Teams) < 6 {
		t.Fatal("missing built-in catalog")
	}
	builtin := catalog.Bots[0]
	builtin.Name = "changed"
	if _, err := l.SaveBot(builtin); enginebridge.Code(err) != "permission_denied" {
		t.Fatal("wrote builtin", err)
	}
	b, err := l.SaveBot(testBot("Lin"))
	if err != nil {
		t.Fatal(err)
	}
	staged := testBot("Pixel")
	staged.ID = "user:" + uuid.NewString()
	team, err := l.SaveTeam(TeamChange{Team: Team{Name: "Engineering", BotDefinitionIDs: []string{b.ID, staged.ID, "builtin:qa-engineer"}}, NewBots: []Bot{staged}})
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Delete("bots", b.ID); enginebridge.Code(err) != "definition_in_use" {
		t.Fatal("deleted referenced Bot", err)
	}
	before, err := os.ReadFile(filepath.Join(root, "library.json"))
	if err != nil {
		t.Fatal(err)
	}
	invalidBot := testBot("Uncommitted")
	invalidBot.ID = "user:" + uuid.NewString()
	if _, err = l.SaveTeam(TeamChange{Team: Team{Name: "Broken", BotDefinitionIDs: []string{invalidBot.ID, "missing"}}, NewBots: []Bot{invalidBot}}); err == nil {
		t.Fatal("accepted dangling reference")
	}
	after, _ := os.ReadFile(filepath.Join(root, "library.json"))
	if string(before) != string(after) {
		t.Fatal("partial write after failed nested definition save")
	}
	reopened, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := reopened.Catalog()
	found := false
	for _, v := range rows.Teams {
		found = found || v.ID == team.ID
	}
	if !found {
		t.Fatal("lost team definition on restart")
	}
	if err = reopened.Delete("teams", team.ID); err != nil {
		t.Fatal(err)
	}
	if err = reopened.Delete("bots", b.ID); err != nil {
		t.Fatal(err)
	}
	for _, v := range rows.Bots {
		if v.ID == staged.ID && v.Identity != staged.Identity {
			t.Fatal("nested definition changed")
		}
	}
}
func TestConcurrentLibrariesPreserveIndependentUpdates(t *testing.T) {
	root := t.TempDir()
	a, _ := New(root)
	b, _ := New(root)
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l := a
			if i%2 == 0 {
				l = b
			}
			_, err := l.SaveBot(testBot(uuid.NewString()))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	rows, err := a.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, v := range rows.Bots {
		if userID(v.ID) {
			count++
		}
	}
	if count != 20 {
		t.Fatal("lost concurrent update", count)
	}
}
