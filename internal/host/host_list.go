package host

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"kami/harness/session"
	"kami/internal/proactive"
	"kami/internal/sessionmeta"

	"github.com/google/uuid"
)

func defaultSessionWorkspace(root, id string) string {
	return filepath.Join(root, "workspaces", id)
}

func topLevelSession(header sessionformat.Header) bool {
	return readableHostSession(header)
}

func readableHostSession(header sessionformat.Header) bool {
	return header.ParentSession == "" && header.Origin != "subagent" && header.AgentPreset != proactive.PresetID
}

// findHostSession locates a journal by Session ID independently of its cwd.
// The traditional per-chat project path remains the common fast path.
func findHostSession(ctx context.Context, root, id string) (sessionformat.Header, error) {
	if uuid.Validate(id) != nil {
		return sessionformat.Header{}, os.ErrNotExist
	}
	logs := sessionLogRoot(root)
	fallback := defaultSessionWorkspace(root, id)
	key, err := sessionformat.ProjectKey(fallback)
	if err != nil {
		return sessionformat.Header{}, err
	}
	header, err := sessionformat.ReadProjectHeader(ctx, logs, key, id)
	if err == nil && readableHostSession(header) {
		return header, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return sessionformat.Header{}, err
	}
	projects, err := os.ReadDir(logs)
	if err != nil {
		return sessionformat.Header{}, err
	}
	for _, project := range projects {
		if !project.IsDir() || project.Name() == key {
			continue
		}
		header, err := sessionformat.ReadProjectHeader(ctx, logs, project.Name(), id)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return sessionformat.Header{}, err
		}
		if readableHostSession(header) {
			return header, nil
		}
	}
	return sessionformat.Header{}, os.ErrNotExist
}

// listHostSessions discovers conversations from durable journals, newest first.
// Several top-level Session IDs can share one project and its files. The cursor
// is the last Session of the previous page. Its place comes from its journal, so
// it still works after that Session was archived or hidden with its topic.
func listHostSessions(ctx context.Context, root, cursor string, limit int, visible ...func(string) bool) (sessionformat.SessionListPage, error) {
	if (cursor != "" && uuid.Validate(cursor) != nil) || limit < 1 || limit > 100 {
		return sessionformat.SessionListPage{}, errors.New("invalid Host Session page request")
	}
	var after sessionformat.Header
	if cursor != "" {
		var err error
		if after, err = findHostSession(ctx, root, cursor); err != nil {
			return sessionformat.SessionListPage{}, err
		}
	}
	logs := sessionLogRoot(root)
	candidates, err := hostSessionCandidates(ctx, logs)
	if err != nil {
		return sessionformat.SessionListPage{}, err
	}
	type listed struct {
		entry  hostSessionCandidate
		header sessionformat.Header
	}
	var rows []listed
	for _, entry := range candidates {
		header, err := sessionformat.ReadProjectHeader(ctx, logs, entry.project, entry.id)
		if ctx.Err() != nil {
			return sessionformat.SessionListPage{}, ctx.Err()
		}
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				slog.Warn("session could not be listed", "session", entry.id, "error", err)
			}
			continue
		}
		if cursor == "" || newestFirst(after, header) < 0 {
			rows = append(rows, listed{entry, header})
		}
	}
	slices.SortFunc(rows, func(a, b listed) int { return newestFirst(a.header, b.header) })
	// Whether a chat is shown takes more reading, so it is only checked until the page is full.
	page := sessionformat.SessionListPage{Sessions: make([]sessionformat.Header, 0, limit)}
	for _, row := range rows {
		header, ok, err := personalHostSession(ctx, root, logs, row.entry)
		if err != nil {
			return sessionformat.SessionListPage{}, err
		}
		if !ok || len(visible) > 0 && !visible[0](header.ID) {
			continue
		}
		if len(page.Sessions) == limit {
			page.NextCursor = page.Sessions[limit-1].ID
			break
		}
		page.Sessions = append(page.Sessions, header)
	}
	return page, nil
}

// newestFirst orders by creation time. The clients break ties the same way.
func newestFirst(a, b sessionformat.Header) int {
	return cmp.Or(cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.ID, b.ID))
}

func latestHostSession(ctx context.Context, root string, visible ...func(string) bool) (sessionformat.SessionListPage, error) {
	page, err := listHostSessions(ctx, root, "", 1, visible...)
	page.NextCursor = ""
	return page, err
}

type hostSessionCandidate struct{ id, project string }

func hostSessionCandidates(ctx context.Context, logs string) ([]hostSessionCandidate, error) {
	projects, err := os.ReadDir(logs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var candidates []hostSessionCandidate
	for _, project := range projects {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !project.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(logs, project.Name()))
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if id := entry.Name(); entry.IsDir() && uuid.Validate(id) == nil {
				candidates = append(candidates, hostSessionCandidate{id, project.Name()})
			}
		}
	}
	return candidates, nil
}

// personalHostSession leaves out a session whose files cannot be read, so that
// one damaged session does not hide the others.
func personalHostSession(ctx context.Context, root, logs string, entry hostSessionCandidate) (sessionformat.Header, bool, error) {
	meta, err := sessionmeta.Read(root, entry.id)
	if err == nil && meta.OwnerScope != "personal" {
		return sessionformat.Header{}, false, nil
	}
	var header sessionformat.Header
	ok := false
	if err == nil {
		header, ok, err = unarchivedHostSession(ctx, logs, entry)
	}
	if ctx.Err() != nil {
		return sessionformat.Header{}, false, ctx.Err()
	}
	if err != nil {
		slog.Warn("session could not be listed", "session", entry.id, "error", err)
		return sessionformat.Header{}, false, nil
	}
	return header, ok, nil
}

func unarchivedHostSession(ctx context.Context, logs string, entry hostSessionCandidate) (sessionformat.Header, bool, error) {
	header, err := sessionformat.ReadProjectHeader(ctx, logs, entry.project, entry.id)
	if errors.Is(err, os.ErrNotExist) {
		return sessionformat.Header{}, false, nil
	}
	if err != nil || !topLevelSession(header) {
		return sessionformat.Header{}, false, err
	}
	store := sessionformat.FileStore{Root: logs, ProjectCWD: header.CWD}
	archived, err := archivedChat(store, entry.id)
	return header, !archived && err == nil, err
}
