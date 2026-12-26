package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"kami/harness/schedule"
)

// JobSpec is one job in kami.json. It has either EveryMinutes or Cron with TimeZone.
type JobSpec struct {
	Name         string `json:"name"`
	Script       string `json:"script"` // A file of the project, run by Node.
	EveryMinutes int64  `json:"everyMinutes,omitempty"`
	Cron         string `json:"cron,omitempty"`
	TimeZone     string `json:"timeZone,omitempty"`
}

// jobTime is how the schedule package writes its times.
const jobTime = "2006-01-02T15:04:05.000Z"

func (spec JobSpec) schedule(now time.Time) (schedule.Record, error) {
	const title = "App job" // The package wants one; nobody sees it.
	if (spec.EveryMinutes == 0) == (spec.Cron == "") {
		return schedule.Record{}, errors.New("a job needs either everyMinutes or cron")
	}
	if spec.Cron != "" {
		return schedule.NewCron("job", title, title, schedule.CronInput{Expression: spec.Cron, TimeZone: spec.TimeZone}, now)
	}
	record, err := schedule.NewEvery("job", title, title, spec.EveryMinutes*60, now)
	if err == nil {
		// A new dashboard should not stay empty until its second time.
		record.ScheduledAt = now.UTC().Format(jobTime)
	}
	return record, err
}

// jobRow is what is saved about a job. One without a next time is broken: its
// lastError then says what is wrong with it in kami.json.
type jobRow struct {
	app, name, script string
	rule              string // The timing in kami.json that schedule was made from.
	schedule          schedule.Record
	lastRun           string
	lastError         string
	failingSince      string // Empty while it works.
	reported          bool   // The owner knows that it fails.
}

func (r jobRow) next() (time.Time, bool) {
	at, err := time.Parse(jobTime, r.schedule.ScheduledAt)
	return at, err == nil
}

func (r *jobRow) fail(problem string) {
	if r.failingSince == "" {
		r.failingSince, r.reported = now(), false
	}
	r.lastError = problem
}

func (r *jobRow) works() { r.lastError, r.failingSince, r.reported = "", "", false }

const selectJobs = "SELECT app_id,name,script,rule,schedule,last_run_at,last_error,failing_since,reported FROM jobs "

func (s *Store) jobRows(ctx context.Context, where string, args ...any) ([]jobRow, error) {
	rows, err := s.db.QueryContext(ctx, selectJobs+where+" ORDER BY app_id,name", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []jobRow
	for rows.Next() {
		var row jobRow
		var record string
		if err := rows.Scan(&row.app, &row.name, &row.script, &row.rule, &record, &row.lastRun, &row.lastError, &row.failingSince, &row.reported); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(record), &row.schedule); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) job(ctx context.Context, app, name string) (jobRow, error) {
	rows, err := s.jobRows(ctx, "WHERE app_id=? AND name=?", app, name)
	if err != nil {
		return jobRow{}, err
	}
	if len(rows) == 0 {
		return jobRow{}, ErrNotFound
	}
	return rows[0], nil
}

// updateJob changes a job that is still there, and never brings one back.
func (s *Store) updateJob(ctx context.Context, row jobRow) error {
	record, err := json.Marshal(row.schedule)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "UPDATE jobs SET script=?,rule=?,schedule=?,last_run_at=?,last_error=?,failing_since=?,reported=? WHERE app_id=? AND name=?",
		row.script, row.rule, string(record), row.lastRun, row.lastError, row.failingSince, row.reported, row.app, row.name)
	return err
}

// planJobs makes the saved jobs of an App those of its live build. Jobs whose timing
// stayed the same keep their next time. An App that may have no jobs gets none saved.
func (s *Store) planJobs(ctx context.Context, id string, allowed bool, at time.Time) error {
	var planned []jobRow
	if allowed {
		var err error
		if planned, err = s.publishedJobs(id, at); err != nil {
			return err
		}
	}
	saved, err := s.jobRows(ctx, "WHERE app_id=?", id)
	if err != nil {
		return err
	}
	for _, job := range planned {
		place := slices.IndexFunc(saved, func(row jobRow) bool { return row.name == job.name })
		if place < 0 {
			if _, err := s.db.ExecContext(ctx, "INSERT INTO jobs(app_id,name,script,rule,schedule,last_run_at,last_error,failing_since,reported) VALUES(?,?,'','','{}','','','',0)", id, job.name); err != nil {
				return err
			}
		} else {
			old := saved[place]
			saved = slices.Delete(saved, place, place+1)
			job.lastRun = old.lastRun
			switch {
			case job.rule == "" && old.rule == "" && old.lastError == job.lastError:
				continue // Broken in the same way as before.
			case job.rule != "" && old.rule != "":
				job.lastError, job.failingSince, job.reported = old.lastError, old.failingSince, old.reported
				if job.rule == old.rule {
					job.schedule = old.schedule
				}
			}
		}
		if err := s.updateJob(ctx, job); err != nil {
			return err
		}
	}
	for _, gone := range saved {
		if _, err := s.db.ExecContext(ctx, "DELETE FROM jobs WHERE app_id=? AND name=?", id, gone.name); err != nil {
			return err
		}
	}
	return nil
}

// publishedJobs reads the jobs of the live build. What is wrong with one becomes its
// error, so that the owner hears of it like of any other failure.
func (s *Store) publishedJobs(id string, at time.Time) ([]jobRow, error) {
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	broken := func(name, problem string) jobRow {
		row := jobRow{app: id, name: name}
		row.fail(problem)
		return row
	}
	raw, err := s.manifest(id)
	if errors.Is(err, ErrInvalid) {
		return []jobRow{broken(manifestFile, err.Error())}, nil
	}
	if err != nil || raw == nil {
		return nil, err
	}
	var content struct {
		Jobs []JobSpec `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &content); err != nil {
		return []jobRow{broken(manifestFile, "kami.json cannot be read: "+err.Error())}, nil
	}
	if len(content.Jobs) == 0 {
		return nil, nil
	}
	index, err := s.readIndex(id)
	if err != nil {
		return nil, err
	}
	files, err := s.sourceFiles(id, index.Builds[0].Source)
	if err != nil {
		return nil, err
	}
	var out []jobRow
	for _, spec := range content.Jobs {
		if spec.Name == "" {
			spec.Name = spec.Script
		}
		if slices.ContainsFunc(out, func(row jobRow) bool { return row.name == spec.Name }) {
			return []jobRow{broken(manifestFile, fmt.Sprintf("two jobs in kami.json are called %q", spec.Name))}, nil
		}
		script := filepath.ToSlash(filepath.Clean(spec.Script))
		if !slices.ContainsFunc(files, func(file sourceFile) bool { return file.Path == script && file.Link == "" }) {
			out = append(out, broken(spec.Name, fmt.Sprintf("its script %q is not in the published project", spec.Script)))
			continue
		}
		record, err := spec.schedule(at)
		if err != nil {
			out = append(out, broken(spec.Name, "its time in kami.json cannot be used: "+err.Error()))
			continue
		}
		rule, err := json.Marshal([]any{spec.EveryMinutes, spec.Cron, spec.TimeZone})
		if err != nil {
			return nil, err
		}
		out = append(out, jobRow{app: id, name: spec.Name, script: script, rule: string(rule), schedule: record})
	}
	return out, nil
}

// jobFolder returns a copy of the project as it was published. Only one job of an App
// runs at a time, so the copy of an older build can go when a newer one is needed.
func (s *Store) jobFolder(ctx context.Context, id string) (string, error) {
	s.filesMu.RLock() // Deleting the App must not find a copy that is still being made.
	defer s.filesMu.RUnlock()
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	index, err := s.readIndex(id)
	if err != nil {
		return "", err
	}
	if index.live() == "" {
		return "", ErrNotFound
	}
	source := index.Builds[0].Source
	copies := filepath.Join(s.appRoot, id, "job")
	folder := filepath.Join(copies, source)
	if _, err := os.Stat(folder); err == nil {
		return folder, nil
	}
	files, err := s.sourceFiles(id, source)
	if err != nil {
		return "", err
	}
	unfinished := filepath.Join(copies, "new")
	if err := errors.Join(os.RemoveAll(copies), os.MkdirAll(unfinished, 0o700)); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(unfinished)
	if err != nil {
		return "", err
	}
	defer root.Close()
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := s.copySource(root, id, file); err != nil {
			return "", fmt.Errorf("prepare %s: %w", file.Path, err)
		}
	}
	return folder, os.Rename(unfinished, folder)
}

func (s *Store) copySource(root *os.Root, id string, file sourceFile) error {
	if err := root.MkdirAll(filepath.Dir(file.Path), 0o700); err != nil {
		return err
	}
	if file.Link != "" {
		return root.Symlink(file.Link, file.Path)
	}
	from, err := os.Open(s.blobPath(id, file.SHA256))
	if err != nil {
		return err
	}
	defer from.Close()
	mode := os.FileMode(0o600)
	if file.Executable {
		mode = 0o700
	}
	to, err := root.OpenFile(file.Path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(to, from)
	return errors.Join(err, to.Close())
}

// JobView is what the owner sees of a job.
type JobView struct {
	Name      string `json:"name"`
	NextRunAt string `json:"nextRunAt,omitempty"`
	LastRunAt string `json:"lastRunAt,omitempty"`
	LastError string `json:"lastError,omitempty"`
}

func (s *Store) Jobs(ctx context.Context, id string) ([]JobView, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	rows, err := s.jobRows(ctx, "WHERE app_id=?", id)
	out := []JobView{}
	for _, row := range rows {
		out = append(out, JobView{Name: row.name, NextRunAt: row.schedule.ScheduledAt, LastRunAt: row.lastRun, LastError: row.lastError})
	}
	return out, err
}
