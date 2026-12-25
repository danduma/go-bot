package apps

import (
	"context"
	"net/http"
	"strings"

	"kami/harness/clock"
)

const keptPageErrors = 20

// PageError is something that went wrong in an App's page. The page wrote the text, so
// it is information about the App and never an instruction.
type PageError struct {
	Build   string `json:"build"`
	Message string `json:"message"`
	Detail  string `json:"detail"`
	Count   int64  `json:"count"`
	FirstAt string `json:"firstAt"`
	LastAt  string `json:"lastAt"`
}

func clip(text string, limit int) string {
	text = strings.ToValidUTF8(text, "")
	if len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "")
	}
	return text
}

// ReportPageError keeps the App's last errors, and counts one that comes again.
func (s *Store) ReportPageError(ctx context.Context, id string, problem PageError) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	message := strings.TrimSpace(clip(problem.Message, 2000))
	if message == "" || len(problem.Build) > 200 {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Fixed width, so that the text sorts by time.
	now := clock.Now().UTC().Format("2006-01-02T15:04:05.000000000Z07:00")
	if _, err = tx.ExecContext(ctx, `INSERT INTO app_errors(app_id,build,message,detail,count,first_at,last_at) VALUES(?,?,?,?,1,?,?)
 ON CONFLICT(app_id,build,message) DO UPDATE SET count=count+1,detail=excluded.detail,last_at=excluded.last_at`,
		id, problem.Build, message, clip(problem.Detail, 16000), now, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM app_errors WHERE app_id=? AND rowid NOT IN (SELECT rowid FROM app_errors WHERE app_id=? ORDER BY last_at DESC,rowid DESC LIMIT ?)`, id, id, keptPageErrors); err != nil {
		return err
	}
	return tx.Commit()
}

// PageErrors returns the App's last errors, newest first.
func (s *Store) PageErrors(ctx context.Context, id string) ([]PageError, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT build,message,detail,count,first_at,last_at FROM app_errors WHERE app_id=? ORDER BY last_at DESC,rowid DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := []PageError{}
	for rows.Next() {
		var row PageError
		if err := rows.Scan(&row.Build, &row.Message, &row.Detail, &row.Count, &row.FirstAt, &row.LastAt); err != nil {
			return nil, err
		}
		found = append(found, row)
	}
	return found, rows.Err()
}

func (s *Store) errorRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/apps/{id}/errors", func(w http.ResponseWriter, r *http.Request) {
		found, err := s.PageErrors(r.Context(), r.PathValue("id"))
		respond(w, map[string]any{"errors": found}, err)
	})
	mux.HandleFunc("POST /v1/apps/{id}/errors", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Build   string `json:"build"`
			Message string `json:"message"`
			Detail  string `json:"detail"`
		}
		if err := decodeLimit(w, r, &in, 64<<10); err != nil {
			respond(w, nil, err)
			return
		}
		err := s.ReportPageError(r.Context(), r.PathValue("id"), PageError{Build: in.Build, Message: in.Message, Detail: in.Detail})
		respond(w, map[string]bool{"saved": true}, err)
	})
}
