package nativehost

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"go-bot/enginebridge"
	"go-bot/harness/session"
	"go-bot/internal/hostruntime"
)

// DeleteScope uses engine-owned metadata and journals, including old sessions
// replaced by context resets. The caller does not need native session IDs.
func (e *Engine) DeleteScope(ctx context.Context, scope string) error {
	if scope == "" || scope == "personal" {
		return enginebridge.NewError("invalid_input", "an application-owned scope is required")
	}
	records, err := e.Metadata.ListScope(scope)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return nil
	}
	if !filepath.IsAbs(e.JournalRoot) {
		return enginebridge.NewError("unsupported", "session deletion storage is unavailable")
	}
	owned := map[string]bool{}
	for _, r := range records {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.Host.DisposeSession(ctx, r.SessionID); err != nil && !errors.Is(err, hostruntime.ErrHostSessionAbsent) {
			return nativeError(err, "session_unavailable")
		}
		owned[r.SessionID] = true
	}
	type entry struct{ id, parent, path string }
	journals := []entry{}
	projects, err := os.ReadDir(e.JournalRoot)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return err
	}
	for _, project := range projects {
		if !project.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(e.JournalRoot, project.Name()))
		if err != nil {
			return err
		}
		for _, v := range entries {
			if !v.IsDir() {
				continue
			}
			header, err := sessionformat.ReadProjectHeader(ctx, e.JournalRoot, project.Name(), v.Name())
			if err != nil {
				if owned[v.Name()] {
					return err
				}
				continue
			}
			journals = append(journals, entry{id: header.ID, parent: header.ParentSession, path: filepath.Join(e.JournalRoot, project.Name(), v.Name())})
		}
	}
	for changed := true; changed; {
		changed = false
		for _, j := range journals {
			if owned[j.parent] && !owned[j.id] {
				owned[j.id] = true
				changed = true
			}
		}
	}
	for _, j := range journals {
		if owned[j.id] {
			if err := os.RemoveAll(j.path); err != nil {
				return err
			}
		}
	}
	if e.DeleteSessionSettings != nil {
		ids := make([]string, 0, len(owned))
		for id := range owned {
			ids = append(ids, id)
		}
		if err := e.DeleteSessionSettings(ctx, ids); err != nil {
			return nativeError(err, "storage_error")
		}
	}
	for _, r := range records {
		if err := e.Metadata.Delete(r.SessionID); err != nil {
			return err
		}
	}
	return nil
}
