package apps

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"kami/harness/clock"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const MaxRecordQueryRows = 1000
const RecordQueryTimeout = 5 * time.Second

type RecordQueryResult struct {
	Columns   []string `json:"columns"`
	Rows      [][]any  `json:"rows"`
	Truncated bool     `json:"truncated"`
}

// QueryRecords runs a single read-only statement against this App's database.
// records(collection,id,value,deleted,position,updated_at) is the public SQL
// shape. Use json_extract(value,'$.field') for user fields and deleted=0 for
// live records. Bind values through args. The result never exceeds 1,000 rows.
func (s *Store) QueryRecords(ctx context.Context, id, query string, args ...any) (RecordQueryResult, error) {
	result := RecordQueryResult{Rows: [][]any{}}
	if !oneRecordQuery(query) {
		return result, ErrInvalid
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := clock.NewTimer(RecordQueryTimeout)
	defer timer.Stop()
	go func() {
		select {
		case <-timer.C:
			cancel()
		case <-ctx.Done():
		}
	}()
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	// Ensure an empty App has a database too, then reopen with SQLite's own
	// read-only file mode. The grammar check below only limits the statement
	// count and excludes ATTACH; it does not attempt to recognize every SQL write.
	initialized, err := s.openRecords(ctx, id)
	if err != nil {
		return result, err
	}
	if err := initialized.Close(); err != nil {
		return result, err
	}
	u := url.URL{Scheme: "file", Path: s.recordsPath(id)}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return result, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	result.Columns, err = rows.Columns()
	if err != nil {
		return result, err
	}
	for rows.Next() {
		if len(result.Rows) == MaxRecordQueryRows {
			result.Truncated = true
			break
		}
		values := make([]any, len(result.Columns))
		dest := make([]any, len(values))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return result, err
		}
		for i, v := range values {
			if raw, ok := v.([]byte); ok {
				values[i] = string(raw)
			}
		}
		result.Rows = append(result.Rows, values)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	return result, ctx.Err()
}

// SQLite accepts semicolons inside quoted names, strings and comments. Scan
// those constructs so normal queries work without admitting a second statement.
func oneRecordQuery(query string) bool {
	first := ""
	ended := false
	for i := 0; i < len(query); {
		c := query[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' {
			i++
			continue
		}
		if c == '-' && i+1 < len(query) && query[i+1] == '-' {
			i += 2
			for i < len(query) && query[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(query) && query[i+1] == '*' {
			end := strings.Index(query[i+2:], "*/")
			if end < 0 {
				return false
			}
			i += end + 4
			continue
		}
		if ended {
			return false
		}
		if first == "" {
			start := i
			for i < len(query) && ((query[i] >= 'a' && query[i] <= 'z') || (query[i] >= 'A' && query[i] <= 'Z')) {
				i++
			}
			first = strings.ToUpper(query[start:i])
			if first != "SELECT" && first != "WITH" && first != "EXPLAIN" && first != "VALUES" {
				return false
			}
			continue
		}
		if c == ';' {
			ended = true
			i++
			continue
		}
		if c == '\'' || c == '"' || c == '`' || c == '[' {
			end := c
			if c == '[' {
				end = ']'
			}
			i++
			closed := false
			for i < len(query) {
				if query[i] == end {
					i++
					if end != ']' && i < len(query) && query[i] == end {
						i++
						continue
					}
					closed = true
					break
				}
				i++
			}
			if !closed {
				return false
			}
			continue
		}
		i++
	}
	return first != ""
}

// ExportRecords writes one ZIP with source/, records.sqlite, uploads/ and
// uploads.json (the uploaded files' names and metadata). VACUUM INTO gives a
// standalone, transactionally consistent SQLite snapshot, never a live-file
// copy that might omit a journal. No source code is executed.
func (s *Store) ExportRecords(ctx context.Context, id string, out io.Writer) error {
	// Exclusive file access also prevents uploads being registered halfway
	// through the export and prevents deletion while the archive is streamed.
	s.filesMu.Lock()
	defer s.filesMu.Unlock()
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	db, err := s.openRecords(ctx, id)
	if err != nil {
		return err
	}
	defer db.Close()
	temporary, err := os.MkdirTemp("", "kami-record-snapshot-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	snapshot := filepath.Join(temporary, "records.sqlite")
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", snapshot); err != nil {
		return err
	}
	assets := []Asset{}
	rows, err := s.db.QueryContext(ctx, "SELECT "+assetColumns+" FROM assets WHERE app_id=? ORDER BY id", id)
	if err != nil {
		return err
	}
	for rows.Next() {
		asset, err := scanAsset(rows)
		if err != nil {
			rows.Close()
			return err
		}
		assets = append(assets, asset)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	z := zip.NewWriter(out)
	finish := func(err error) error { return errors.Join(err, z.Close()) }
	if err := zipRecordFile(ctx, z, snapshot, "records.sqlite"); err != nil {
		return finish(err)
	}
	entry, err := z.Create("uploads.json")
	if err != nil {
		return finish(err)
	}
	if err := json.NewEncoder(entry).Encode(assets); err != nil {
		return finish(err)
	}
	for _, tree := range []struct{ root, prefix string }{
		{filepath.Join(s.projectsRoot, id), "source"}, {filepath.Join(s.assetRoot, id), "uploads"},
	} {
		err := filepath.WalkDir(tree.root, func(path string, d fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) && path == tree.root {
				return nil
			}
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			relative, err := filepath.Rel(tree.root, path)
			if err != nil {
				return err
			}
			return zipRecordFile(ctx, z, path, tree.prefix+"/"+filepath.ToSlash(relative))
		})
		if err != nil {
			return finish(err)
		}
	}
	return finish(ctx.Err())
}

func zipRecordFile(ctx context.Context, z *zip.Writer, path, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = name
	header.Method = zip.Deflate
	out, err := z.CreateHeader(header)
	if err != nil {
		return err
	}
	// Archive a source symlink itself, rather than following it outside the app.
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := os.Readlink(path)
		if err != nil {
			return err
		}
		_, err = io.WriteString(out, link)
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrInvalid
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = io.Copy(out, &recordExportReader{ctx: ctx, reader: in})
	return err
}

type recordExportReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *recordExportReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
