package files

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"go-bot/internal/team/domain"
)

func fixture(t *testing.T) (*Store, domain.State) {
	t.Helper()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := domain.NewState(domain.Team{ID: uuid.NewString(), Name: "Engineering", CreatedAt: time.Now().UTC()})
	cid := uuid.NewString()
	state.Conversations[cid] = domain.Conversation{ID: cid, Kind: "group"}
	state.Messages[cid] = []domain.Message{}
	if err = store.Create(state); err != nil {
		t.Fatal(err)
	}
	return store, state
}
func TestMessagesAndQueuedRunsRecoverTogether(t *testing.T) {
	store, state := fixture(t)
	id := state.Team.ID
	cid := ""
	for k := range state.Conversations {
		cid = k
	}
	_, err := store.Update(id, func(st *domain.State) error {
		st.Messages[cid] = append(st.Messages[cid], domain.Message{ID: "m1", Seq: 1})
		st.Runs["r1"] = domain.Run{ID: "r1", Status: "queued", ConversationID: cid}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(store.Root())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, seq, err := reopened.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	if seq != 2 || len(got.Messages[cid]) != 1 || got.Runs["r1"].Status != "queued" {
		t.Fatalf("transaction did not recover atomically: %+v", got)
	}
	got.Team.Name = "caller mutation"
	again, _, _ := reopened.Read(id)
	if again.Team.Name == got.Team.Name {
		t.Fatal("read leaked mutable store state")
	}
}
func TestTailRepairAndCompleteRecordCorruption(t *testing.T) {
	store, state := fixture(t)
	root, id := store.Root(), state.Team.ID
	store.Close()
	path := filepath.Join(root, id, "journal", "0000000000000001.jsonl")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"payload":`)
	f.Close()
	repaired, _ := Open(root)
	if _, _, err = repaired.Read(id); err != nil {
		t.Fatal(err)
	}
	repaired.Close()
	data, _ := os.ReadFile(path)
	if string(data) != string(original) {
		t.Fatal("tail was not repaired to the last complete record")
	}
	data[15] ^= 1
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	corrupt, _ := Open(root)
	defer corrupt.Close()
	if _, _, err = corrupt.Read(id); err == nil {
		t.Fatal("complete corrupt record was silently accepted")
	}
	if after, _ := os.ReadFile(path); string(after) != string(data) {
		t.Fatal("corrupt complete record was modified")
	}
}
func TestOneWriterAndNewMessageSequence(t *testing.T) {
	store, state := fixture(t)
	defer store.Close()
	id := state.Team.ID
	if _, _, err := store.Read(id); err != nil {
		t.Fatal(err)
	}
	other, _ := Open(store.Root())
	defer other.Close()
	if _, _, err := other.Read(id); err == nil {
		t.Fatal("second writer acquired Team")
	}
	cid := ""
	for k := range state.Conversations {
		cid = k
	}
	_, err := store.Update(id, func(st *domain.State) error {
		st.Messages[cid] = append(st.Messages[cid], domain.Message{ID: "m1", Seq: 1})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Update(id, func(st *domain.State) error {
		st.Messages[cid] = append(st.Messages[cid], domain.Message{ID: "bad-sequence", Seq: 5})
		return nil
	})
	if err == nil {
		t.Fatal("non-contiguous new message was accepted")
	}
}
func TestSymlinkTeamCannotEscapeStore(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	id := uuid.NewString()
	if err := os.Symlink(outside, filepath.Join(root, id)); err != nil {
		t.Fatal(err)
	}
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, _, err = store.Read(id); err == nil {
		t.Fatal("symlink Team directory was accepted")
	}
}

func TestOptionalEmptyMessageFieldsDoNotBlockLaterTransactions(t *testing.T) {
	store, state := fixture(t)
	defer store.Close()
	cid := ""
	for id := range state.Conversations {
		cid = id
	}
	_, err := store.Update(state.Team.ID, func(st *domain.State) error {
		st.Messages[cid] = append(st.Messages[cid], domain.Message{ID: "member-final", Seq: 1, Targets: []string{}, ReplyTo: []string{}, Content: []domain.Block{{Type: "text", Text: "Reply to internal mail"}}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.Update(state.Team.ID, func(st *domain.State) error { return nil })
	if err != nil || first.Seq != 2 {
		t.Fatalf("no-op changed durable state: %+v %v", first, err)
	}
	_, err = store.Update(state.Team.ID, func(st *domain.State) error { st.Team.Name = "Renamed"; return nil })
	if err != nil {
		t.Fatal("valid follow-up transaction blocked by JSON round-trip:", err)
	}
	_, err = store.Update(state.Team.ID, func(st *domain.State) error {
		st.Messages[cid] = append(st.Messages[cid], domain.Message{ID: "next", Seq: 2, Content: []domain.Block{{Type: "text", Text: "Next public message"}}})
		return nil
	})
	if err != nil {
		t.Fatal("valid append was blocked:", err)
	}
}

// breakWrites makes the next write of this Team fail after its journal opened.
func breakWrites(t *testing.T, store *Store, id string) {
	t.Helper()
	e, err := store.get(id)
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	readOnly, err := os.Open(e.file.Name())
	if err != nil {
		t.Fatal(err)
	}
	_ = e.file.Close()
	e.file = readOnly
}

func TestFailedWriteReplaysTheJournalOnNextAccess(t *testing.T) {
	store, state := fixture(t)
	defer store.Close()
	id := state.Team.ID
	rename := func(name string) error {
		_, err := store.Update(id, func(st *domain.State) error { st.Team.Name = name; return nil })
		return err
	}
	if err := rename("kept"); err != nil {
		t.Fatal(err)
	}
	breakWrites(t, store, id)
	if err := rename("lost"); err == nil {
		t.Fatal("failed write was reported as committed")
	}
	// The failed write left part of a record, and rotation left an empty segment.
	journal := filepath.Join(store.Root(), id, "journal")
	f, err := os.OpenFile(filepath.Join(journal, "0000000000000001.jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"payload":`)
	f.Close()
	got, seq, err := store.Read(id)
	if err != nil || got.Team.Name != "kept" || seq != 2 {
		t.Fatalf("recovered Team = %q at %d, %v", got.Team.Name, seq, err)
	}
	other, _ := Open(store.Root())
	defer other.Close()
	if _, _, err := other.Read(id); err == nil {
		t.Fatal("recovery gave up the writer lock")
	}
	breakWrites(t, store, id)
	if err := rename("lost"); err == nil {
		t.Fatal("failed write was reported as committed")
	}
	if err := os.WriteFile(filepath.Join(journal, "0000000000000002.jsonl"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := rename("written"); err != nil {
		t.Fatal(err)
	}
	if teams, err := store.List(); err != nil || len(teams) != 1 || teams[0].Name != "written" || teams[0].Unavailable {
		t.Fatalf("teams = %+v, %v", teams, err)
	}
}

func TestFailedRecoveryIsTriedAgain(t *testing.T) {
	store, state := fixture(t)
	id := state.Team.ID
	if _, _, err := store.Read(id); err != nil {
		t.Fatal(err)
	}
	breakWrites(t, store, id)
	rename := func(st *domain.State) error { st.Team.Name = "written"; return nil }
	if _, err := store.Update(id, rename); err == nil {
		t.Fatal("failed write was reported as committed")
	}
	manifest := filepath.Join(store.Root(), id, "manifest.json")
	if err := os.Rename(manifest, manifest+".away"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Read(id); err == nil {
		t.Fatal("read an unverified Team")
	}
	if err := os.Rename(manifest+".away", manifest); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(id, rename); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotIsUnaffectedByLaterCommits(t *testing.T) {
	store, state := fixture(t)
	defer store.Close()
	id := state.Team.ID
	put := func(status string) {
		t.Helper()
		if _, err := store.Update(id, func(st *domain.State) error {
			run := st.Runs["r"]
			run.ID, run.Status = "r", status
			if run.Delivery == nil {
				run.Delivery = &domain.Delivery{}
			} else {
				run.Delivery.Applied = true
			}
			st.Runs["r"] = run
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	put("queued")
	before, seq, err := store.Snapshot(id)
	if err != nil {
		t.Fatal(err)
	}
	if allocations := testing.AllocsPerRun(20, func() { _, _, _ = store.Snapshot(id) }); allocations > 5 {
		t.Fatalf("snapshot made %.0f allocations", allocations)
	}
	put("running")
	if run := before.Runs["r"]; run.Status != "queued" || run.Delivery.Applied {
		t.Fatalf("snapshot changed: %+v", run)
	}
	if after, next, err := store.Snapshot(id); err != nil || next != seq+1 || after.Runs["r"].Status != "running" {
		t.Fatal("snapshot missed the commit", next, err)
	}
}
