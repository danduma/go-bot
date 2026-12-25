package cliagent

import (
	"context"
	"path/filepath"

	"kami/enginebridge"
	"kami/internal/cliagents/driver"
	"kami/internal/durablefs"
)

// ToolSession is a request-time snapshot of the engine-owned worker identity,
// scope and current work. The Host authorizes tools against these options.
type ToolSession struct {
	Token    string
	Session  enginebridge.SessionRef
	Run      enginebridge.RunRef
	Options  enginebridge.SessionOptions
	FilesDir string
}

func (e *Engine) ResolveToolSession(ctx context.Context, token string) (ToolSession, error) {
	if err := ctx.Err(); err != nil {
		return ToolSession{}, err
	}
	if token != "" {
		for _, s := range e.list() {
			s.mu.Lock()
			if s.data.Token == token {
				result, err := s.toolSession()
				s.mu.Unlock()
				return result, err
			}
			s.mu.Unlock()
		}
	}
	return ToolSession{}, enginebridge.NewError(driver.SessionMissing, "CLI tool session is unavailable")
}

// ToolSessionFor is for Host callers that already know a session reference.
// It does not authorize a worker; the Host must check the parent before answering.
func (e *Engine) ToolSessionFor(ctx context.Context, ref enginebridge.SessionRef) (ToolSession, error) {
	raw, err := e.Resume(ctx, ref)
	if err != nil {
		return ToolSession{}, err
	}
	s := raw.(*session)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.toolSession()
}

// The session lock keeps run selection and scope in the same snapshot. A queued
// run is usable during the MCP handshake, before the first Send has returned.
func (s *session) toolSession() (ToolSession, error) {
	if s.deleted || s.life.Err() != nil || s.engine.stopping() {
		return ToolSession{}, enginebridge.NewError(driver.SessionMissing, "CLI tool session is unavailable")
	}
	for _, r := range s.data.Runs {
		if r.Cancelled && !r.State.Terminal() {
			return ToolSession{}, enginebridge.NewError(driver.SessionMissing, "CLI tool session is stopping")
		}
	}
	var current *run
	for _, state := range []string{"running", "waiting", "queued"} {
		for _, r := range s.data.Runs {
			if !r.Cancelled && r.State.Execution == state {
				current = r
				break
			}
		}
		if current != nil {
			break
		}
	}
	if current == nil {
		return ToolSession{}, enginebridge.NewError(driver.SessionMissing, "CLI tool session has no active run")
	}
	files := filepath.Join(s.folder(), "files")
	if err := durablefs.EnsureDirectory(files); err != nil {
		return ToolSession{}, err
	}
	return ToolSession{Token: s.data.Token, Session: s.ref, Run: s.runRef(current), Options: copyJSON(s.data.Options), FilesDir: files}, nil
}
