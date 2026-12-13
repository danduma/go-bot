package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
	"go-bot/enginebridge"
	"go-bot/harness/agentpreset"
	"go-bot/harness/attachments"
	"go-bot/harness/schedule"
	"go-bot/harness/session"
	"go-bot/internal/engineadapters/nativehost"
	"go-bot/internal/executor"
	"go-bot/internal/hostruntime"
	"go-bot/internal/httpapi"
	"go-bot/internal/sessionmeta"
)

const teamCoordinatorPreset = "team-coordinator"

func coordinatorPresetDefinition() agentpreset.Definition {
	names := []string{"shellexecute", "readfile", "writefile", "editfile", "listfiles", "glob", "grep", "job_output", "job_list", "job_kill", "present"}
	return agentpreset.Definition{ID: teamCoordinatorPreset, Name: "Team coordinator", Description: "Internal persistent group coordinator", Tools: agentpreset.Selection{AllowNames: &names}, LocalTools: []string{}}
}

// coordinatorHosts reuses native assembly and adapter code without registering
// a coordinator as a public member engine or using the personal journal root.
type coordinatorHosts struct {
	mu             sync.Mutex
	engines        map[string]*nativehost.Engine
	root           string
	workspaceRoot  string
	userID         string
	build          func(string, string, string) (*hostruntime.NativeRuntime, error)
	metadata       *sessionmeta.Store
	files          attachments.FileStore
	images         attachments.Store
	prepare        func(string) error
	removeSettings func(context.Context, []string) error
	claim          sessionformat.OwnerClaim
}

func (h *coordinatorHosts) Open(ctx context.Context, teamID, cid string, ref *enginebridge.SessionRef, options enginebridge.SessionOptions) (enginebridge.Session, error) {
	workspace := filepath.Join(h.workspaceRoot, teamID)
	if uuid.Validate(teamID) != nil || !filepath.IsAbs(workspace) || options.Workspace != workspace {
		return nil, enginebridge.NewError("invalid_input", "coordinator workspace does not match Team workspace")
	}
	h.mu.Lock()
	if h.engines == nil {
		h.engines = map[string]*nativehost.Engine{}
	}
	e := h.engines[teamID]
	if e == nil {
		dir := filepath.Join(h.root, teamID, "coordinator")
		if err := os.MkdirAll(workspace, 0700); err != nil {
			h.mu.Unlock()
			return nil, err
		}
		host := &hostruntime.NativeHost{UserID: h.userID}
		host.Build = func(sid string, resume bool) (*hostruntime.NativeRuntime, error) {
			r, err := h.build(sid, workspace, teamCoordinatorPreset)
			if err != nil {
				return nil, err
			}
			r.Factory.Storage = executor.NativeFileStorage{Store: sessionformat.FileStore{Root: filepath.Join(dir, "sessions"), ProjectCWD: workspace, Claim: h.claim}, SessionID: sid}
			r.Factory.Memory = nil
			r.Factory.SessionSearch = nil
			r.Factory.MemoryChanged = nil
			r.Factory.Schedule = nil
			return r, nil
		}
		host.BuildInWorkspace = func(sid string, create schedule.TargetCreate) (*hostruntime.NativeRuntime, error) {
			if create.CWD != workspace {
				return nil, errors.New("coordinator workspace changed")
			}
			return host.Build(sid, false)
		}
		e = &nativehost.Engine{ID: "team-coordinator:" + teamID, JournalRoot: filepath.Join(dir, "sessions"), DeleteSessionSettings: h.removeSettings, Host: host, Metadata: h.metadata, Files: h.files, Images: h.images, PrepareSession: h.prepare}
		h.engines[teamID] = e
	}
	h.mu.Unlock()
	if ref != nil {
		return e.ResumeConfigured(ctx, *ref, options.Context)
	}
	return e.Create(ctx, options)
}
func (h *coordinatorHosts) Wake() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.engines {
		e.Host.WakeSessions()
	}
}
func (h *coordinatorHosts) Close() {
	h.mu.Lock()
	all := make([]*nativehost.Engine, 0, len(h.engines))
	for _, e := range h.engines {
		all = append(all, e)
	}
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, e := range all {
		_ = e.Host.Close(ctx)
	}
}

func (h *coordinatorHosts) Activity() (sessionformat.ActivitySnapshot, error) {
	h.mu.Lock()
	all := make([]*nativehost.Engine, 0, len(h.engines))
	for _, e := range h.engines {
		all = append(all, e)
	}
	h.mu.Unlock()
	out := sessionformat.ActivitySnapshot{Idle: true}
	for _, e := range all {
		a, err := e.Host.Activity()
		if err != nil {
			return out, err
		}
		out.Idle = out.Idle && a.Idle
		if a.Since.After(out.Since) {
			out.Since = a.Since
		}
	}
	return out, nil
}

// PresentationSessions reads only this coordinator's native facts. Reading a
// cold Team never activates an Agent; reset sessions remain readable here.
func (h *coordinatorHosts) PresentationSessions(ctx context.Context, teamID string) ([]httpapi.PresentationSession, error) {
	if uuid.Validate(teamID) != nil {
		return nil, os.ErrNotExist
	}
	dir := filepath.Join(h.root, teamID, "coordinator")
	workspace := filepath.Join(h.workspaceRoot, teamID)
	project, err := sessionformat.ProjectKey(workspace)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(dir, "sessions", project))
	if os.IsNotExist(err) {
		return []httpapi.PresentationSession{}, nil
	}
	if err != nil {
		return nil, err
	}
	store := sessionformat.FileStore{Root: filepath.Join(dir, "sessions"), ProjectCWD: workspace}
	result := []httpapi.PresentationSession{}
	for _, entry := range entries {
		if !entry.IsDir() || uuid.Validate(entry.Name()) != nil {
			continue
		}
		artifact, err := store.ReadArtifact(ctx, entry.Name())
		if err != nil {
			return nil, err
		}
		result = append(result, httpapi.PresentationSession{SessionID: entry.Name(), Events: artifact.Events})
	}
	return result, nil
}
func (h *coordinatorHosts) PresentationWorkspace(ctx context.Context, teamID, sid string) (string, error) {
	if uuid.Validate(teamID) != nil || uuid.Validate(sid) != nil {
		return "", os.ErrNotExist
	}
	dir := filepath.Join(h.root, teamID, "coordinator")
	workspace := filepath.Join(h.workspaceRoot, teamID)
	store := sessionformat.FileStore{Root: filepath.Join(dir, "sessions"), ProjectCWD: workspace}
	if _, err := store.ReadHeader(ctx, sid); err != nil {
		return "", err
	}
	return workspace, nil
}
func (h *coordinatorHosts) StreamPresentationSessions() map[string]httpapi.NativePresentationRuntime {
	h.mu.Lock()
	defer h.mu.Unlock()
	result := map[string]httpapi.NativePresentationRuntime{}
	for teamID, e := range h.engines {
		sessions, _ := e.Host.StreamSessions()
		for id, r := range sessions {
			result[id] = httpapi.NativePresentationRuntime{TeamID: teamID, Runtime: r}
		}
	}
	return result
}

// Delete owns coordinator engine lifecycle; TeamService never touches its logs.
func (h *coordinatorHosts) Delete(ctx context.Context, teamID string) error {
	h.mu.Lock()
	e := h.engines[teamID]
	h.mu.Unlock()
	if e == nil {
		e = &nativehost.Engine{Host: &hostruntime.NativeHost{UserID: h.userID}, Metadata: h.metadata, JournalRoot: filepath.Join(h.root, teamID, "coordinator", "sessions"), DeleteSessionSettings: h.removeSettings}
	}
	if err := e.DeleteScope(ctx, "team-coordinator:"+teamID); err != nil {
		return err
	}
	if err := e.Host.Close(ctx); err != nil {
		return err
	}
	h.mu.Lock()
	if h.engines[teamID] == e {
		delete(h.engines, teamID)
	}
	h.mu.Unlock()
	return nil
}
