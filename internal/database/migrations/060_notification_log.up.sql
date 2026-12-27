CREATE TABLE IF NOT EXISTS notification_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    event TEXT NOT NULL DEFAULT 'notification',
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    url TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'sent',
    deferred INTEGER NOT NULL DEFAULT 0 CHECK (deferred IN (0, 1)),
    read_at DATETIME,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_notification_log_created_at ON notification_log(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_notification_log_unread ON notification_log(read_at) WHERE read_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_notification_log_deferred ON notification_log(deferred) WHERE deferred = 1;
