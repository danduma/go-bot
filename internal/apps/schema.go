package apps

func (s *Store) initialize() error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec(`
 CREATE TABLE IF NOT EXISTS assets(id TEXT NOT NULL,app_id TEXT NOT NULL REFERENCES apps(id),name TEXT NOT NULL,mime TEXT NOT NULL,bytes INTEGER NOT NULL,sha256 TEXT NOT NULL,width INTEGER NOT NULL DEFAULT 0,height INTEGER NOT NULL DEFAULT 0,duration_ms INTEGER NOT NULL DEFAULT 0,status TEXT NOT NULL,error TEXT NOT NULL DEFAULT '',has_thumbnail INTEGER NOT NULL DEFAULT 0,has_playback INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL,PRIMARY KEY(app_id,id),UNIQUE(app_id,sha256));
 DROP TABLE IF EXISTS visibility;`)
	if e != nil {
		return e
	}
	return tx.Commit()
}
