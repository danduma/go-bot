package service

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/store/files"
)

type teamStop struct {
	done chan struct{}
	once sync.Once
}

func (s *Service) teamStop(id string) *teamStop {
	v, _ := s.workerStops.LoadOrStore(id, &teamStop{done: make(chan struct{})})
	return v.(*teamStop)
}

func uniqueBotName(st domain.State, name, except string) error {
	for id, b := range st.Bots {
		if id != except && b.Active && strings.EqualFold(strings.TrimSpace(name), b.Name) {
			return enginebridge.NewError("invalid_input", "Bot names must be unique within a Team")
		}
	}
	return nil
}
func (s *Service) lifecycle(teamID string) *sync.RWMutex {
	v, _ := s.lifecycleLocks.LoadOrStore(teamID, &sync.RWMutex{})
	return v.(*sync.RWMutex)
}

// resumeDelete finishes a deletion that the previous Service did not complete.
func (s *Service) resumeDelete(teamID string) {
	st, _, err := s.store.Read(teamID)
	if err == nil {
		err = s.Delete(s.ctx, teamID, st.Team.DeletingWorkspace)
	}
	if err != nil && !errors.Is(err, files.ErrNotFound) && s.ctx.Err() == nil {
		slog.Warn("finish deleting a Team", "team", teamID, "error", err)
	}
}

// Delete first withdraws admission durably, then aborts engine-owned sessions.
// It continues when the caller leaves and ends with the Service.
// A failed cleanup can be retried without allowing new executions in between.
func (s *Service) Delete(ctx context.Context, teamID string, deleteWorkspace bool) error {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	gate := s.lifecycle(teamID)
	gate.Lock()
	defer gate.Unlock()
	if _, err := s.store.Update(teamID, func(st *domain.State) error {
		st.Team.Deleting, st.Team.DeletingWorkspace, st.Team.Archived = true, deleteWorkspace, true
		return nil
	}); err != nil {
		return err
	}
	stop := s.teamStop(teamID)
	stop.once.Do(func() { close(stop.done) })
	cleanup, ok := s.bridge.(enginebridge.ScopeDeleter)
	if !ok {
		return enginebridge.NewError("unsupported", "Engine gateway cannot delete owned sessions")
	}
	for _, scope := range []string{"team:" + teamID, "team-direct:" + teamID} {
		if err := cleanup.DeleteScope(ctx, scope); err != nil {
			return err
		}
	}
	if s.cleanupCoordinator != nil {
		if err := s.cleanupCoordinator(ctx, teamID); err != nil {
			return err
		}
	}
	if deleteWorkspace {
		if workspace := s.workspace(teamID); workspace != "" {
			if err := os.RemoveAll(workspace); err != nil {
				return err
			}
		}
	}
	if err := s.store.Delete(teamID); err != nil {
		return err
	}
	s.publish(teamID, Event{Type: "deleted"})
	return nil
}
