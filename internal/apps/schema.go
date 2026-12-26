package apps

func (s *Store) initialize() error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec(`
 CREATE TABLE IF NOT EXISTS assets(id TEXT NOT NULL,app_id TEXT NOT NULL REFERENCES apps(id),name TEXT NOT NULL,mime TEXT NOT NULL,bytes INTEGER NOT NULL,sha256 TEXT NOT NULL,width INTEGER NOT NULL DEFAULT 0,height INTEGER NOT NULL DEFAULT 0,duration_ms INTEGER NOT NULL DEFAULT 0,status TEXT NOT NULL,error TEXT NOT NULL DEFAULT '',has_thumbnail INTEGER NOT NULL DEFAULT 0,has_playback INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL,PRIMARY KEY(app_id,id),UNIQUE(app_id,sha256));
 CREATE TABLE IF NOT EXISTS market_apps(app_id TEXT PRIMARY KEY REFERENCES apps(id) ON DELETE CASCADE);
 CREATE TABLE IF NOT EXISTS app_grants(app_id TEXT PRIMARY KEY REFERENCES apps(id) ON DELETE CASCADE,allow_ask INTEGER NOT NULL DEFAULT 0,allow_jobs INTEGER NOT NULL DEFAULT 0,network_origins TEXT NOT NULL DEFAULT '[]',connections TEXT NOT NULL DEFAULT '[]',allow_connection_writes INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE IF NOT EXISTS fetch_keys(app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,name TEXT NOT NULL,address TEXT NOT NULL,header TEXT NOT NULL,credential TEXT NOT NULL,PRIMARY KEY(app_id,name));
 CREATE TABLE IF NOT EXISTS fetch_permissions(app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,address TEXT NOT NULL,PRIMARY KEY(app_id,address));
 CREATE TABLE IF NOT EXISTS ask_usage(app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,day TEXT NOT NULL,calls INTEGER NOT NULL,input_tokens INTEGER NOT NULL,output_tokens INTEGER NOT NULL,total_tokens INTEGER NOT NULL,PRIMARY KEY(app_id,day));
 CREATE TABLE IF NOT EXISTS jobs(app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,name TEXT NOT NULL,script TEXT NOT NULL,rule TEXT NOT NULL,schedule TEXT NOT NULL,last_run_at TEXT NOT NULL,last_error TEXT NOT NULL,failing_since TEXT NOT NULL,reported INTEGER NOT NULL,PRIMARY KEY(app_id,name));
 CREATE TABLE IF NOT EXISTS app_errors(app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,build TEXT NOT NULL,message TEXT NOT NULL,detail TEXT NOT NULL,count INTEGER NOT NULL,first_at TEXT NOT NULL,last_at TEXT NOT NULL,PRIMARY KEY(app_id,build,message));
 CREATE TABLE IF NOT EXISTS app_places(app_id TEXT PRIMARY KEY REFERENCES apps(id) ON DELETE CASCADE,topic TEXT NOT NULL DEFAULT '',tile TEXT NOT NULL DEFAULT '');
 DROP TABLE IF EXISTS visibility;`)
	if e != nil {
		return e
	}
	return tx.Commit()
}
