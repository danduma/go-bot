package apps

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"

	"kami/internal/approvals"
)

// Two changes of an App cannot be undone, so they wait for the owner's tap whoever asks:
// putting an old copy of the records in place of the current ones, and deleting the App.

const (
	recordRestoreApproval = "app.records.restore"
	deleteApproval        = "app.delete"
)

// AppRequest is what became of such a request.
type AppRequest struct {
	Deleted  bool               `json:"deleted,omitempty"`
	Pending  bool               `json:"pending,omitempty"`
	Approval *approvals.Request `json:"approval,omitempty"`
}

type allowedAppChange struct {
	App   string `json:"app"`
	Build string `json:"build,omitempty"`
	Copy  string `json:"copy,omitempty"` // the SHA-256 of the records that the card is about
}

// pageOrigin is the chat for what a client asks. A page cannot choose it.
func (s *Store) pageOrigin() approvals.Origin {
	if s.deskOrigin == nil {
		return approvals.Origin{}
	}
	return s.deskOrigin()
}

// askOwner makes a card, or returns the one that waits in the chat for the same change.
func (s *Store) askOwner(kind string, origin approvals.Origin, title, detail string, change allowedAppChange) (AppRequest, error) {
	s.askMu.Lock()
	defer s.askMu.Unlock()
	if s.desk == nil {
		return AppRequest{}, ErrRecordApprovalUnavailable
	}
	payload, err := json.Marshal(change)
	if err != nil {
		return AppRequest{}, err
	}
	waiting, err := s.desk.WaitingIn(origin.Chat)
	if err != nil {
		return AppRequest{}, err
	}
	for _, r := range waiting {
		if r.Kind == kind && bytes.Equal(r.Payload, payload) {
			r.Payload = nil
			return AppRequest{Pending: true, Approval: &r}, nil
		}
	}
	r, err := s.desk.Create(approvals.Draft{Kind: kind, Origin: origin, Card: approvals.Card{Title: title, Detail: detail, Payload: payload}})
	if err != nil {
		return AppRequest{}, err
	}
	return AppRequest{Pending: true, Approval: &r}, nil
}

// RequestDelete deletes an App at once only if its owner asks and it holds nothing of theirs.
func (s *Store) RequestDelete(ctx context.Context, id string, origin approvals.Origin, owner bool) (AppRequest, error) {
	if !validID(id) {
		return AppRequest{}, ErrNotFound
	}
	if owner {
		err := s.delete(ctx, id, true)
		if !errors.Is(err, errHoldsData) {
			return AppRequest{Deleted: err == nil}, err
		}
	}
	v, err := s.Get(ctx, id)
	if err != nil {
		return AppRequest{}, err
	}
	return s.askOwner(deleteApproval, origin, fmt.Sprintf("Delete the App %q?", v.Title),
		fmt.Sprintf("App: %s (%s)\nThis deletes its records, uploads, project, builds and chat. It cannot be undone.", v.Title, id), allowedAppChange{App: id})
}

func (s *Store) deleteAllowed(ctx context.Context, r approvals.Request) (string, error) {
	var change allowedAppChange
	if err := json.Unmarshal(r.Payload, &change); err != nil {
		return "", errors.Join(approvals.ErrNotMade, err)
	}
	if err := s.Delete(ctx, change.App); err != nil {
		if _, there := s.Get(ctx, change.App); there == nil {
			err = errors.Join(approvals.ErrNotMade, err)
		}
		return "", err
	}
	return "The App was deleted.", nil
}

// RequestRecordRestore asks the owner to replace the records with the copy that was made when
// a kept build was published.
func (s *Store) RequestRecordRestore(ctx context.Context, id, build string, origin approvals.Origin) (AppRequest, error) {
	v, err := s.Get(ctx, id)
	if err != nil {
		return AppRequest{}, err
	}
	s.publishMu.Lock() // So that the copy is not swept away.
	defer s.publishMu.Unlock()
	kept, records, err := s.recordCopy(ctx, id, build)
	if err != nil {
		return AppRequest{}, err
	}
	return s.askOwner(recordRestoreApproval, origin, fmt.Sprintf("Restore old records of the App %q?", v.Title),
		fmt.Sprintf("App: %s (%s)\nThe copy of %s, with %d records, replaces all current records. What was added or changed since then is lost.", v.Title, id, kept.Data.UpdatedAt, len(records)),
		allowedAppChange{App: id, Build: build, Copy: kept.Data.SHA256})
}

// recordCopy reads the records that are kept with a build. It needs publishMu.
func (s *Store) recordCopy(ctx context.Context, id, build string) (keptBuild, []Record, error) {
	index, err := s.index(id)
	if err != nil {
		return keptBuild{}, nil, err
	}
	at := slices.IndexFunc(index.Builds, func(kept keptBuild) bool { return kept.ID == build })
	if at < 0 {
		return keptBuild{}, nil, ErrNotFound
	}
	kept := index.Builds[at]
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: s.blobPath(id, kept.Data.SHA256), RawQuery: "mode=ro&immutable=1"}).String())
	if err != nil {
		return kept, nil, err
	}
	defer db.Close()
	records, err := liveRecords(ctx, db)
	return kept, records, err
}

func liveRecords(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) ([]Record, error) {
	rows, err := db.QueryContext(ctx, "SELECT collection,id,value,deleted,position,updated_at FROM records WHERE deleted=0 ORDER BY collection,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []Record
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, rows.Err()
}

func (s *Store) restoreAllowed(ctx context.Context, r approvals.Request) (string, error) {
	var change allowedAppChange
	err := json.Unmarshal(r.Payload, &change)
	if err == nil {
		err = s.restoreRecords(ctx, change, r.ID)
	}
	if err != nil {
		return "", errors.Join(approvals.ErrNotMade, err)
	}
	return "The records are as they were in the copy.", nil
}

// restoreRecords makes the current records those of a copy. Each difference is a change of its
// own in the feed, so that every device gets it, and unsent changes are not lost. Unlike an
// ordinary save, it replaces whole records and brings deleted ones back.
func (s *Store) restoreRecords(ctx context.Context, change allowedAppChange, request string) error {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	kept, old, err := s.recordCopy(ctx, change.App, change.Build)
	if errors.Is(err, ErrNotFound) || err == nil && kept.Data.SHA256 != change.Copy {
		return errors.New("Kami does not have this copy of the records any more")
	}
	if err != nil {
		return err
	}
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	db, err := s.openRecords(ctx, change.App)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := liveRecords(ctx, tx)
	if err != nil {
		return err
	}
	extra := map[[2]string]Record{}
	for _, r := range current {
		extra[[2]string{r.Collection, r.ID}] = r
	}
	var next []Record
	for _, r := range old {
		key := [2]string{r.Collection, r.ID}
		if is, ok := extra[key]; !ok || !bytes.Equal(is.Value, r.Value) {
			next = append(next, r)
		}
		delete(extra, key)
	}
	for _, r := range current {
		if _, ok := extra[[2]string{r.Collection, r.ID}]; ok {
			r.Value, r.Deleted = json.RawMessage(`{}`), true
			next = append(next, r)
		}
	}
	var newest int64
	for i, r := range next {
		if newest, err = restoreRecord(ctx, tx, r, fmt.Sprintf("restore:%s:%d", request, i)); err != nil {
			return recordStorageError(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return recordStorageError(err)
	}
	if newest != 0 {
		s.announce(change.App, newest)
	}
	return nil
}

func restoreRecord(ctx context.Context, tx *sql.Tx, r Record, changeID string) (int64, error) {
	m := RecordMutation{ChangeID: changeID, Operation: "put", Collection: r.Collection, ID: r.ID, Value: r.Value}
	if r.Deleted {
		m.Operation, m.Value = "delete", nil
	}
	request, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO collections(name) VALUES(?)", r.Collection); err != nil {
		return 0, err
	}
	at := now()
	saved, err := tx.ExecContext(ctx, recordLogSQL, m.ChangeID, string(request), r.Collection, r.ID, m.Operation, string(r.Value), r.Deleted, at)
	if err != nil {
		return 0, err
	}
	position, err := saved.LastInsertId()
	if err == nil {
		_, err = tx.ExecContext(ctx, recordSaveSQL, r.Collection, r.ID, string(r.Value), r.Deleted, position, at)
	}
	return position, err
}
