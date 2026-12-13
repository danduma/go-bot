package service

import (
	"context"
	"errors"
	"sync"
	"testing"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/store/files"
)

type failureGateway struct {
	*fakeGateway
	mu      sync.Mutex
	stage   string
	failure error
}

func (g *failureGateway) problem(stage string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stage == stage {
		return g.failure
	}
	return nil
}
func (g *failureGateway) Create(ctx context.Context, engine string, options enginebridge.SessionOptions) (enginebridge.Session, error) {
	if contextIdentity(options.Context) == "broken" {
		if err := g.problem("prepare"); err != nil {
			return nil, err
		}
	}
	s, err := g.fakeGateway.Create(ctx, engine, options)
	if err != nil {
		return nil, err
	}
	return &failureSession{s.(*fakeSession), g, contextIdentity(options.Context) == "broken"}, nil
}
func (g *failureGateway) Resume(ctx context.Context, ref enginebridge.SessionRef) (enginebridge.Session, error) {
	s, err := g.fakeGateway.Resume(ctx, ref)
	if err != nil {
		return nil, err
	}
	fs := s.(*fakeSession)
	fs.mu.Lock()
	broken := contextIdentity(fs.identity) == "broken"
	fs.mu.Unlock()
	if broken {
		if err := g.problem("resume"); err != nil {
			return nil, err
		}
	}
	return &failureSession{fs, g, broken}, nil
}

type failureSession struct {
	*fakeSession
	gateway *failureGateway
	broken  bool
}

func (s *failureSession) Submit(ctx context.Context, input enginebridge.Input) (enginebridge.RunRef, error) {
	if s.broken {
		if err := s.gateway.problem("submit"); err != nil {
			return enginebridge.RunRef{}, err
		}
	}
	return s.fakeSession.Submit(ctx, input)
}
func (s *failureSession) Inspect(ctx context.Context, ref enginebridge.RunRef) (enginebridge.RunState, error) {
	if s.broken {
		if err := s.gateway.problem("inspect"); err != nil {
			return enginebridge.RunState{}, err
		}
		for _, stage := range []string{"execute", "blocked"} {
			if err := s.gateway.problem(stage); err != nil {
				state := enginebridge.RunState{Admission: "accepted", Context: "applied", Execution: "failed", Failure: enginebridge.Failure(err, "execution_failed", "safe failure")}
				if stage == "blocked" {
					state.Execution, state.Context = "blocked", "pending"
				}
				return state, nil
			}
		}
	}
	return s.fakeSession.Inspect(ctx, ref)
}
func (s *failureSession) Result(ctx context.Context, ref enginebridge.RunRef) (enginebridge.FinalOutput, error) {
	if s.broken {
		if err := s.gateway.problem("result"); err != nil {
			return enginebridge.FinalOutput{}, err
		}
	}
	return s.fakeSession.Result(ctx, ref)
}

func TestEngineFailuresKeepTheirStageAndDoNotBlockOtherMembers(t *testing.T) {
	for _, tc := range []struct {
		stage, status string
		failure       error
	}{
		{"prepare", "failed", &enginebridge.Error{Code: "configuration_required", Message: "Configure the engine.", Action: "configure_engine"}},
		{"submit", "failed", &enginebridge.Error{Code: "authentication_required", Message: "Sign in again.", Rejected: true}},
		{"submit", "unknown", &enginebridge.Error{Code: "network_error", Message: "Connection interrupted.", Retryable: true}},
		{"inspect", "unknown", &enginebridge.Error{Code: "session_unavailable", Message: "Session unavailable."}},
		{"execute", "failed", &enginebridge.Error{Code: "rate_limited", Message: "Try later.", Retryable: true}},
		{"blocked", "blocked", &enginebridge.Error{Code: "configuration_required", Message: "Configure the engine."}},
		{"result", "unknown", &enginebridge.Error{Code: "storage_error", Message: "Result unavailable."}},
		{"submit", "unknown", errors.New("secret-provider-body")},
	} {
		t.Run(tc.stage+"/"+tc.status+"/"+enginebridge.Code(tc.failure), func(t *testing.T) {
			root := t.TempDir()
			store, err := files.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			g := &failureGateway{fakeGateway: &fakeGateway{sessions: map[string]*fakeSession{}}, stage: tc.stage, failure: tc.failure}
			s, err := New(context.Background(), store, g)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Close(); store.Close() })
			st, a, b, group, _ := twoBots(t, s, "broken")
			_, ids := postScenario(t, s, st.Team.ID, group, "work", a, b)
			view := awaitRun(t, s, st.Team.ID, ids[0], tc.status)
			r := view.Runs[ids[0]]
			stage := tc.stage
			if stage == "blocked" {
				stage = "execute"
			}
			if r.Failure == nil || r.Error == "" || r.Error == "secret-provider-body" || r.FailureStage != stage {
				t.Fatalf("lost diagnostic: %+v", r)
			}
			awaitRun(t, s, st.Team.ID, ids[1], "completed")
			if tc.stage == "blocked" {
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
				store, err = files.Open(root)
				if err != nil {
					t.Fatal(err)
				}
				s, err = New(context.Background(), store, g)
				if err != nil {
					t.Fatal(err)
				}
				view = awaitRun(t, s, st.Team.ID, ids[0], "blocked")
				if view.Runs[ids[0]].Failure.Code != "configuration_required" {
					t.Fatal("blocked diagnostic lost after restart")
				}
			}
			if tc.stage == "inspect" || tc.stage == "result" || tc.stage == "blocked" {
				g.mu.Lock()
				g.stage = ""
				g.mu.Unlock()
				view = awaitRun(t, s, st.Team.ID, ids[0], "completed")
				if r := view.Runs[ids[0]]; r.Error != "" || r.Failure != nil || r.FailureStage != "" {
					t.Fatalf("stale failure after recovery: %+v", r)
				}
				g.fakeGateway.mu.Lock()
				defer g.fakeGateway.mu.Unlock()
				for _, session := range g.sessions {
					session.mu.Lock()
					count := len(session.inputs)
					session.mu.Unlock()
					if count != 1 {
						t.Fatal("observation retried execution", count)
					}
				}
			}
		})
	}
}

func TestFailureIsPersistedWithPublicRun(t *testing.T) {
	s, _ := setupService(t)
	st, _, _, group, _ := twoBots(t, s, "")
	// A queued, unassigned attempt lets the test exercise storage independently
	// of any concrete engine or background execution.
	err := s.update(st.Team.ID, func(st *domain.State) error {
		st.Runs["failure"] = domain.Run{ID: "failure", ConversationID: group, Status: "queued"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	issue := &enginebridge.Error{Code: "permission_denied", Message: "Check permissions.", Action: "review_permissions"}
	if err := s.setFailure(st.Team.ID, "failure", "failed", "prepare", issue, "", ""); err != nil {
		t.Fatal(err)
	}
	view, _, err := s.store.Read(st.Team.ID)
	if err != nil || view.Runs["failure"].Failure == nil || view.Runs["failure"].Failure.Action != "review_permissions" {
		t.Fatal("diagnostic not persisted", err)
	}
}
