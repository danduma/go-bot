package connectors

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"kami/harness/clock"
)

// observed keeps only the metadata of the last complete listing. A failed or
// capped listing can update the search index without swallowing later news.
type observed struct {
	Change
	version string
	edited  time.Time
	series  string
}

func readObserved(tx *sql.Tx, table, connection, source string, run int64) (map[string]observed, error) {
	dateColumn := "at"
	if table == "docs" {
		dateColumn = "news_at"
	}
	query := "SELECT item,version,title,author," + dateColumn + ",edited,series FROM " + table + " WHERE connection=? AND source=?"
	args := []any{connection, source}
	if table == "docs" {
		query += " AND seen=?"
		args = append(args, run)
	}
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]observed{}
	for rows.Next() {
		var o observed
		var at, edited int64
		if err := rows.Scan(&o.ID, &o.version, &o.Title, &o.Sender, &at, &edited, &o.series); err != nil {
			return nil, err
		}
		o.Source = source
		if at != 0 {
			o.At = time.Unix(0, at).UTC()
		}
		if edited != 0 {
			o.edited = time.Unix(0, edited).UTC()
		}
		out[o.ID] = o
	}
	return out, rows.Err()
}

// complete records the start, rather than the finish, as the next change
// watermark. Pending rows and the complete snapshot advance in one transaction.
func (s *store) complete(connection, source string, run int64, started time.Time, complete bool, failure string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var previous int64
	err = tx.QueryRow("SELECT run FROM syncs WHERE connection=? AND source=?", connection, source).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if complete && failure == "" {
		before, err := readObserved(tx, "observed", connection, source, run)
		if err != nil {
			return err
		}
		after, err := readObserved(tx, "docs", connection, source, run)
		if err != nil {
			return err
		}
		if previous != 0 {
			since := time.Unix(0, previous)
			changes := map[string]Change{}
			for _, id := range observedIDs(after) {
				o := after[id]
				old, exists := before[id]
				if exists && old.version == o.version {
					continue
				}
				switch source {
				case "mail":
					if !o.At.IsZero() && !o.At.After(since) {
						continue
					}
				case "calendar":
					if !o.edited.After(since) {
						continue
					}
				}
				change := o.Change
				change.Kind = "added"
				if exists {
					change.Kind = "changed"
				}
				key := id
				if source == "calendar" && o.series != "" {
					key = o.series
					change.ID = o.series
				}
				// Prefer changed over added for a series containing both existing and new instances.
				if old, ok := changes[key]; !ok || old.Kind != "changed" && change.Kind == "changed" {
					changes[key] = change
				}
			}
			if source == "calendar" {
				end := started.AddDate(1, 0, 0)
				for _, id := range observedIDs(before) {
					o := before[id]
					if _, ok := after[id]; ok || !o.At.After(started) || !o.At.Before(end) {
						continue
					}
					change := o.Change
					change.Kind = "removed"
					key := id
					if o.series != "" {
						key = o.series
						change.ID = o.series
					}
					// An edited series is one change even if some instances disappeared.
					if _, ok := changes[key]; !ok {
						changes[key] = change
					}
				}
			}
			keys := make([]string, 0, len(changes))
			for key := range changes {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				data, err := json.Marshal(changes[key])
				if err != nil {
					return err
				}
				if _, err := tx.Exec("INSERT INTO pending(connection,data) VALUES(?,?)", connection, string(data)); err != nil {
					return err
				}
			}
		}
		if _, err = tx.Exec("DELETE FROM docs WHERE connection=? AND source=? AND seen<>?", connection, source, run); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM observed WHERE connection=? AND source=?", connection, source); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO observed(connection,source,item,version,title,author,at,edited,series)
   SELECT connection,source,item,version,title,author,news_at,edited,series FROM docs WHERE connection=? AND source=?`, connection, source); err != nil {
			return err
		}
		previous = started.UnixNano()
	}
	finished := int64(0)
	if complete && failure == "" {
		finished = clock.Now().Unix()
	}
	_, err = tx.Exec(`INSERT INTO syncs(connection,source,finished,run,error) VALUES(?,?,?,?,?)
 ON CONFLICT(connection,source) DO UPDATE SET finished=CASE WHEN excluded.finished<>0 THEN excluded.finished ELSE finished END,run=excluded.run,error=excluded.error`, connection, source, finished, previous, failure)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func observedIDs(items map[string]observed) []string {
	ids := make([]string, 0, len(items))
	for id := range items {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
