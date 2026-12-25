package apps

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
)

// snapshotRecords needs filesMu and changeMu. The SQLite snapshot includes the
// change feed and retry receipts as well as live records and tombstones.
func (s *Store) snapshotRecords(ctx context.Context, id string) (recordSnapshot, error) {
	db, err := s.openRecords(ctx, id)
	if err != nil {
		return recordSnapshot{}, err
	}
	defer db.Close()
	return snapshotRecordDatabase(ctx, db)
}

func snapshotRecordDatabase(ctx context.Context, db *sql.DB) (recordSnapshot, error) {
	data := recordSnapshot{UpdatedAt: now()}
	if err := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(position),0) FROM changes").Scan(&data.Revision); err != nil {
		return data, err
	}
	temporary, err := os.MkdirTemp("", "kami-build-records-")
	if err != nil {
		return data, err
	}
	defer os.RemoveAll(temporary)
	target := filepath.Join(temporary, "records.sqlite")
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", target); err != nil {
		return data, err
	}
	data.Value, err = os.ReadFile(target)
	return data, err
}

func emptyRecordSnapshot(ctx context.Context) (recordSnapshot, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return recordSnapshot{}, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, recordsSchema); err != nil {
		return recordSnapshot{}, err
	}
	return snapshotRecordDatabase(ctx, db)
}

// describeRecordPosition reads without creating files. Metadata reads must not
// recreate storage while an App is being deleted.
func (s *Store) describeRecordPosition(ctx context.Context, app *App) error {
	path := s.recordsPath(app.ID)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("mode", "ro")
	q.Set("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	return db.QueryRowContext(ctx, "SELECT COALESCE(MAX(position),0) FROM changes").Scan(&app.Position)
}
