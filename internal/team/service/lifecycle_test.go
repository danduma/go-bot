package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/store/files"
)

type deletingGateway struct {
	*fakeGateway
	scopeMu sync.Mutex
	scopes  []string
	fail    bool
}

func (g *deletingGateway) DeleteScope(_ context.Context, scope string) error {
	g.scopeMu.Lock()
	defer g.scopeMu.Unlock()
	g.scopes = append(g.scopes, scope)
	if g.fail {
		return errors.New("cleanup unavailable")
	}
	return nil
}
func TestDeleteWithdrawsAdmissionAndKeepsWorkspaceUnlessRequested(t *testing.T) {
	root := t.TempDir()
	store, _ := files.Open(filepath.Join(root, "teams"))
	defer store.Close()
	g := &deletingGateway{fakeGateway: &fakeGateway{sessions: map[string]*fakeSession{}}}
	s, err := New(t.Context(), store, g, WithWorkspaceRoot(filepath.Join(root, "workspaces")))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st, err := s.Create(CreateInput{Name: "Delete me"})
	if err != nil {
		t.Fatal(err)
	}
	workspace := s.workspace(st.Team.ID)
	file := filepath.Join(workspace, "result.txt")
	os.WriteFile(file, []byte("deliverable"), 0600)
	g.fail = true
	if err = s.Delete(t.Context(), st.Team.ID, false); err == nil {
		t.Fatal("lost cleanup failure")
	}
	if _, _, err = s.Post(st.Team.ID, groupOf(st), []domain.Block{{Type: "text", Text: "cannot enter"}}, nil); enginebridge.Code(err) != "team_deleting" {
		t.Fatal("accepted input during deletion", err)
	}
	if _, err = s.AddBot(st.Team.ID, BotInput{Name: "late", EngineRef: "fake"}); enginebridge.Code(err) != "team_deleting" {
		t.Fatal("added bot during deletion", err)
	}
	g.fail = false
	if err = s.Delete(t.Context(), st.Team.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Read(st.Team.ID); !errors.Is(err, files.ErrNotFound) {
		t.Fatal("deleted Team remained readable", err)
	}
	if _, err = os.Stat(file); err != nil {
		t.Fatal("removed preserved workspace", err)
	}
	st, err = s.Create(CreateInput{Name: "Delete files"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(t.Context(), st.Team.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(s.workspace(st.Team.ID)); !os.IsNotExist(err) {
		t.Fatal("workspace retained", err)
	}
}
func TestDeleteContinuesWhenItsRequestEnds(t *testing.T) {
	store, _ := files.Open(t.TempDir())
	defer store.Close()
	g := &leavingGateway{deletingGateway: &deletingGateway{fakeGateway: &fakeGateway{sessions: map[string]*fakeSession{}}}}
	s, err := New(t.Context(), store, g)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st, err := s.Create(CreateInput{Name: "Delete me"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	g.leave = cancel // The browser closes while sessions are being removed.
	if err := s.Delete(ctx, st.Team.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Read(st.Team.ID); !errors.Is(err, files.ErrNotFound) {
		t.Fatal("Team was left marked as deleting", err)
	}
}

type leavingGateway struct {
	*deletingGateway
	leave context.CancelFunc
}

func (g *leavingGateway) DeleteScope(ctx context.Context, scope string) error {
	g.leave()
	if err := ctx.Err(); err != nil {
		return err
	}
	return g.deletingGateway.DeleteScope(ctx, scope)
}

func TestTitleAndTeamInstructionsAreInstanceContext(t *testing.T) {
	s, g := setupService(t)
	st, err := s.Create(CreateInput{Name: "Team", Instructions: "Shared goal.", Bots: []BotInput{{Name: "Lin", Title: "Backend", Identity: "OWN_IDENTITY_ONCE", EngineRef: "fake"}, {Name: "Pixel", Title: "Frontend", Identity: "Peer role.", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, b := range st.Bots {
		if b.Name == "Lin" {
			id = b.ID
		}
	}
	cid := groupOf(st)
	_, ids, err := s.Post(st.Team.ID, cid, []domain.Block{{Type: "text", Text: "Hello"}}, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	done := awaitRun(t, s, st.Team.ID, ids[0], "completed")
	run := done.Runs[ids[0]]
	g.mu.Lock()
	session := g.sessions[run.Ref.Session.Handle]
	g.mu.Unlock()
	session.mu.Lock()
	text := session.identity.Text
	session.mu.Unlock()
	for _, want := range []string{"Backend", "Frontend", "Shared goal.", "Peer role."} {
		if !strings.Contains(text, want) {
			t.Fatal("missing context", want, text)
		}
	}
	if strings.Count(text, "OWN_IDENTITY_ONCE") != 1 || strings.Contains(text, "engineRef") || strings.Contains(text, "revision") {
		t.Fatal("duplicated identity or runtime fields leaked", text)
	}
	if err = s.UpdateBot(st.Team.ID, id, BotInput{Name: "LIN", Title: "Senior backend", Identity: "New identity", EngineRef: "fake"}); err != nil {
		t.Fatal(err)
	}
	if done.Messages[cid][1].Sender.Title != "Backend" {
		t.Fatal("missing historical title")
	}
	if _, err = s.AddBot(st.Team.ID, BotInput{Name: "lin", EngineRef: "fake"}); err == nil {
		t.Fatal("accepted ambiguous mention name")
	}
}

func TestListOmitsUnreadableTeamsWithoutDeletingTheirFiles(t *testing.T) {
	s, _ := setupService(t)
	healthy, err := s.Create(CreateInput{Name: "Healthy"})
	if err != nil {
		t.Fatal(err)
	}
	brokenID := "c9cdf31b-214b-4f3a-a000-264a0577bb11"
	if err = os.MkdirAll(filepath.Join(s.store.Root(), brokenID), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := s.store.List()
	if err != nil || len(raw) != 2 {
		t.Fatal("diagnostic scan lost entries", raw, err)
	}
	listed, err := s.List()
	if err != nil || len(listed) != 1 || listed[0].ID != healthy.Team.ID {
		t.Fatal("unavailable team exposed", listed, err)
	}
	if _, err = os.Stat(filepath.Join(s.store.Root(), brokenID)); err != nil {
		t.Fatal("listing silently deleted files", err)
	}
}

func TestInterruptedDeletionFinishesAfterRestart(t *testing.T) {
	root := t.TempDir()
	store, _ := files.Open(filepath.Join(root, "teams"))
	defer store.Close()
	g := &deletingGateway{fakeGateway: &fakeGateway{sessions: map[string]*fakeSession{}}, fail: true}
	open := func() *Service {
		s, err := New(t.Context(), store, g, WithWorkspaceRoot(filepath.Join(root, "workspaces")))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	workspaces := map[bool]string{}
	ids := []string{}
	for _, remove := range []bool{false, true} {
		st, err := s.Create(CreateInput{Name: "Delete me"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, st.Team.ID)
		workspaces[remove] = s.workspace(st.Team.ID)
		if err := s.Delete(t.Context(), st.Team.ID, remove); err == nil {
			t.Fatal("cleanup did not fail")
		}
	}
	s.Close()
	g.fail = false
	s = open()
	defer s.Close()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		_, _, first := s.Read(ids[0])
		_, _, second := s.Read(ids[1])
		if errors.Is(first, files.ErrNotFound) && errors.Is(second, files.ErrNotFound) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Teams are still being deleted: %v %v", first, second)
		}
	}
	if _, err := os.Stat(workspaces[false]); err != nil {
		t.Fatal("removed preserved workspace", err)
	}
	if _, err := os.Stat(workspaces[true]); !os.IsNotExist(err) {
		t.Fatal("workspace retained", err)
	}
}
