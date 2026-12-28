ALTER TABLE events ADD COLUMN reminder TEXT NOT NULL DEFAULT 'none'
  CHECK(reminder IN ('none','at_start','15m','30m','1h','6h','1d','3d'));

CREATE TABLE notification_deliveries (
  key TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK(kind IN ('task_due','task_reminder','event_reminder')),
  fire_at INTEGER NOT NULL,
  sent_at INTEGER,
  gave_up_at INTEGER,
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at INTEGER NOT NULL,
  last_error TEXT NOT NULL DEFAULT ''
);
CREATE INDEX events_reminder_start ON events(deleted_at, reminder, start_at);

CREATE TABLE notification_settings (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  smtp_host TEXT NOT NULL DEFAULT '',
  smtp_port INTEGER NOT NULL DEFAULT 465,
  smtp_security TEXT NOT NULL DEFAULT 'auto' CHECK (smtp_security IN ('auto', 'tls', 'starttls')),
  smtp_username TEXT NOT NULL DEFAULT '',
  smtp_password TEXT NOT NULL DEFAULT '',
  smtp_from TEXT NOT NULL DEFAULT '',
  notify_to TEXT NOT NULL DEFAULT '',
  public_url TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL DEFAULT 0
);
