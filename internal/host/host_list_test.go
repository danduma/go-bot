package host

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"kami/harness/session"
	"kami/internal/sessionmeta"
)

func TestHostListsOnlyActivatedTopLevelSessionsWithPages(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	ids := []string{"00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"}
	for i, id := range ids {
		workspace := filepath.Join(root, "workspaces", id)
		if err := os.MkdirAll(workspace, 0700); err != nil {
			t.Fatal(err)
		}
		store := sessionformat.FileStore{
			Root: filepath.Join(root, ".dsh", "sessions"), ProjectCWD: workspace,
			Claim: func(context.Context, string) (func(), error) { return func() {}, nil },
		}
		journal, err := store.Create(ctx, sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: id, CreatedAt: 1700000000000 - int64(i), CWD: workspace})
		if err != nil {
			t.Fatal(err)
		}
		if err := journal.Close(); err != nil {
			t.Fatal(err)
		}
	}
	// A child log is stored beside its parent, but cannot become a client
	// Session merely because it has its own valid v4 header and UUID.
	childID := "00000000-0000-4000-8000-000000000004"
	childStore := sessionformat.FileStore{
		Root: filepath.Join(root, ".dsh", "sessions"), ProjectCWD: filepath.Join(root, "workspaces", ids[0]),
		RootSessionID: ids[0], Claim: func(context.Context, string) (func(), error) { return func() {}, nil },
	}
	child, err := childStore.Create(ctx, sessionformat.Header{
		Type: "session", Version: sessionformat.Version, ID: childID, CreatedAt: 1700000000001,
		CWD: childStore.ProjectCWD, ParentSession: ids[0], Origin: "subagent", DelegationDepth: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Close(); err != nil {
		t.Fatal(err)
	}
	unactivated := "00000000-0000-4000-8000-000000000003"
	if err := os.MkdirAll(filepath.Join(root, "workspaces", unactivated), 0700); err != nil {
		t.Fatal(err)
	}
	page, err := listHostSessions(ctx, root, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Sessions) != 1 || page.Sessions[0].ID != ids[0] || page.NextCursor != ids[0] {
		t.Fatalf("first page = %+v", page)
	}
	page, err = listHostSessions(ctx, root, page.NextCursor, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Sessions) != 1 || page.Sessions[0].ID != ids[1] || page.NextCursor != "" {
		t.Fatalf("second page = %+v", page)
	}
	// Deleting or renaming ordinary workspace files must not erase the
	// Session from the history index; its v4 log remains authoritative.
	if err := os.Remove(filepath.Join(root, "workspaces", ids[0])); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "workspaces", ids[0])); !os.IsNotExist(err) {
		t.Fatalf("first workspace unexpectedly exists: %v", err)
	}
	page, err = listHostSessions(ctx, root, "", 100)
	if err != nil || len(page.Sessions) != 2 || page.Sessions[0].ID != ids[0] || page.Sessions[1].ID != ids[1] {
		t.Fatalf("history after workspace removal = %+v, %v", page, err)
	}
	page, err = latestHostSession(ctx, root)
	if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != ids[0] || page.NextCursor != "" {
		t.Fatalf("latest top-level session by creation time = %+v, %v", page, err)
	}
	parentStore := sessionformat.FileStore{Root: childStore.Root, ProjectCWD: childStore.ProjectCWD}
	if err := archiveChat(ctx, parentStore, ids[0]); err != nil {
		t.Fatal(err)
	}
	page, err = latestHostSession(ctx, root)
	if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != ids[1] {
		t.Fatalf("latest session after archive = %+v, %v", page, err)
	}
}

func TestManagedExecutionSessionsAreHiddenButRemainResumable(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	personal := "00000000-0000-4000-8000-000000000012"
	managed := "00000000-0000-4000-8000-000000000011"
	for i, id := range []string{personal, managed} {
		workspace := defaultSessionWorkspace(root, id)
		store := sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: workspace, Claim: func(context.Context, string) (func(), error) { return func() {}, nil }}
		journal, err := store.Create(ctx, sessionformat.Header{Type: "session", Version: 4, ID: id, CreatedAt: int64(i + 1), CWD: workspace})
		if err != nil {
			t.Fatal(err)
		}
		journal.Close()
	}
	meta := sessionmeta.Store{Root: sessionmeta.Directory(root)}
	if err := meta.Write(sessionmeta.Record{SessionID: managed, OwnerScope: "channel"}); err != nil {
		t.Fatal(err)
	}
	page, err := listHostSessions(ctx, root, "", 1)
	if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != personal || page.NextCursor != "" {
		t.Fatalf("managed session leaked into personal list: %+v %v", page, err)
	}
	latest, err := latestHostSession(ctx, root)
	if err != nil || len(latest.Sessions) != 1 || latest.Sessions[0].ID != personal {
		t.Fatalf("managed session became latest personal chat: %+v %v", latest, err)
	}
	if _, err = findHostSession(ctx, root, managed); err != nil {
		t.Fatalf("engine can no longer restore hidden session: %v", err)
	}
}

func TestDamagedSessionsDoNotHideTheOthers(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	ids := []string{"00000000-0000-4000-8000-000000000021", "00000000-0000-4000-8000-000000000022", "00000000-0000-4000-8000-000000000023"}
	for i, id := range ids {
		workspace := defaultSessionWorkspace(root, id)
		store := sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: workspace, Claim: func(context.Context, string) (func(), error) { return func() {}, nil }}
		journal, err := store.Create(ctx, sessionformat.Header{Type: "session", Version: 4, ID: id, CreatedAt: int64(i + 1), CWD: workspace})
		if err != nil {
			t.Fatal(err)
		}
		journal.Close()
	}
	meta := sessionmeta.Store{Root: sessionmeta.Directory(root)}
	if err := meta.Write(sessionmeta.Record{SessionID: ids[0], OwnerScope: "channel"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessionmeta.Directory(root), ids[1]+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if page, err := listHostSessions(ctx, root, "", 100); err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != ids[2] {
		t.Fatalf("list: %+v %v", page, err)
	}
	if page, err := latestHostSession(ctx, root); err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != ids[2] {
		t.Fatalf("latest: %+v %v", page, err)
	}
	if records, err := meta.ListScope("channel"); err != nil || len(records) != 1 || records[0].SessionID != ids[0] {
		t.Fatalf("scope: %+v %v", records, err)
	}
	journals, _ := filepath.Glob(filepath.Join(sessionLogRoot(root), "*", ids[2], "*"))
	if len(journals) == 0 {
		t.Fatal("no journal")
	}
	for _, path := range journals {
		if err := os.WriteFile(path, []byte("{broken\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if page, err := listHostSessions(ctx, root, "", 100); err != nil || len(page.Sessions) != 0 {
		t.Fatalf("damaged header: %+v %v", page, err)
	}
}

func TestHostListsNewestFirstAcrossFilteredPages(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	id := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
	// Creation order differs from ID order, and chats 2 and 5 were made at the same time.
	for n, created := range map[int]int64{1: 30, 2: 50, 3: 10, 4: 60, 5: 50, 6: 20, 7: 40} {
		workspace := defaultSessionWorkspace(root, id(n))
		store := sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: workspace, Claim: func(context.Context, string) (func(), error) { return func() {}, nil }}
		journal, err := store.Create(ctx, sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: id(n), CreatedAt: created, CWD: workspace})
		if err != nil {
			t.Fatal(err)
		}
		if err := journal.Close(); err != nil {
			t.Fatal(err)
		}
	}
	hidden := map[string]bool{id(5): true, id(3): true}
	visible := func(id string) bool { return !hidden[id] }
	pages := func(limit int, between func(cursor string)) (ids []string) {
		t.Helper()
		for cursor := ""; ; {
			page, err := listHostSessions(ctx, root, cursor, limit, visible)
			if err != nil {
				t.Fatal(err)
			}
			if page.NextCursor != "" && len(page.Sessions) != limit {
				t.Fatalf("short page with more to come: %+v", page)
			}
			for _, row := range page.Sessions {
				ids = append(ids, row.ID)
			}
			if cursor = page.NextCursor; cursor == "" {
				return ids
			}
			if len(ids) > 10 {
				t.Fatal("pages repeat", ids)
			}
			if between != nil {
				between(cursor)
			}
		}
	}
	want := []string{id(4), id(2), id(7), id(1), id(6)}
	for limit := 1; limit <= 6; limit++ {
		if got := pages(limit, nil); !slices.Equal(got, want) {
			t.Fatalf("pages of %d: %v, want %v", limit, got, want)
		}
	}
	hidden = map[string]bool{}
	if got, want := pages(2, nil), []string{id(4), id(2), id(5), id(7), id(1), id(6), id(3)}; !slices.Equal(got, want) {
		t.Fatalf("equal times: %v, want %v", got, want)
	}
	// The last chat of a page can leave the list before the next page is read.
	got := pages(2, func(cursor string) {
		if cursor == id(2) {
			store := sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: defaultSessionWorkspace(root, cursor)}
			if err := archiveChat(ctx, store, cursor); err != nil {
				t.Fatal(err)
			}
			return
		}
		hidden[cursor] = true
	})
	if want := []string{id(4), id(2), id(5), id(7), id(1), id(6), id(3)}; !slices.Equal(got, want) {
		t.Fatalf("cursor chat left the list: %v, want %v", got, want)
	}
}
