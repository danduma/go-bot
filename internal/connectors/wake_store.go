package connectors

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"kami/harness/clock"
)

// observed keeps only the metadata of the last listing that was compared for
// news. Any other can update the search index without swallowing later news.
type observed struct {
	Change
	version string
	edited  time.Time
	series  string
	// since is the watermark for the news of an item that could not be fetched.
	// By the time it can be, the watermark of its source has moved on.
	since int64
}

func readObserved(tx *sql.Tx, table, connection, source string, run int64) (map[string]observed, error) {
	dateColumn, sinceColumn := "at", "since"
	if table == "docs" {
		dateColumn, sinceColumn = "news_at", "0"
	}
	query := "SELECT item,version,title,author," + dateColumn + ",edited,series," + sinceColumn + " FROM " + table + " WHERE connection=? AND source=?"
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
		if err := rows.Scan(&o.ID, &o.version, &o.Title, &o.Sender, &at, &edited, &o.series, &o.since); err != nil {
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

// complete ends a sync. Without a failure, an incomplete listing is one that
// stopped at the item limit. What it lists is then the whole copy, so the rest
// leaves the index as after a complete one.
//
// News is collected from complete listings, and from mail at the limit: it is
// listed newest first, and its date tells new mail from old mail that moved
// up. In other sources an item missing at the limit may still exist.
//
// An item without a version could not be fetched, and may lack its title and
// date. Its news waits until it is read. What the first copy could not read is
// no news later either, like the rest of that copy.
//
// The start, rather than the finish, is the next change watermark. Pending rows
// and the snapshot advance in one transaction.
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
	if failure == "" {
		if _, err = tx.Exec("DELETE FROM docs WHERE connection=? AND source=? AND seen<>?", connection, source, run); err != nil {
			return err
		}
	}
	if failure == "" && (complete || source == "mail") {
		before, err := readObserved(tx, "observed", connection, source, run)
		if err != nil {
			return err
		}
		after, err := readObserved(tx, "docs", connection, source, run)
		if err != nil {
			return err
		}
		unread := []observed{}
		if previous != 0 {
			changes := map[string]Change{}
			for _, id := range observedIDs(after) {
				o := after[id]
				old, exists := before[id]
				if exists && old.version == "" && old.since == 0 {
					continue // The first copy could not read it.
				}
				watermark := previous
				if old.since != 0 {
					watermark = old.since
				}
				if o.version == "" {
					unread = append(unread, observed{Change: Change{ID: id}, version: old.version, since: watermark})
					continue
				}
				if exists && old.version == o.version {
					continue
				}
				since := time.Unix(0, watermark)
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
				if old.version != "" {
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
		if _, err = tx.Exec("DELETE FROM observed WHERE connection=? AND source=?", connection, source); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO observed(connection,source,item,version,title,author,at,edited,series)
   SELECT connection,source,item,version,title,author,news_at,edited,series FROM docs WHERE connection=? AND source=?`, connection, source); err != nil {
			return err
		}
		for _, o := range unread {
			if _, err = tx.Exec("UPDATE observed SET version=?,since=? WHERE connection=? AND source=? AND item=?", o.version, o.since, connection, source, o.ID); err != nil {
				return err
			}
		}
		previous = started.UnixNano()
	}
	finished := int64(0)
	if failure == "" {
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
