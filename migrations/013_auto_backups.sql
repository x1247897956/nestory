CREATE TABLE auto_backup_settings (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  keep_count INTEGER NOT NULL DEFAULT 7 CHECK (keep_count BETWEEN 1 AND 30),
  last_run_at INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0
);
