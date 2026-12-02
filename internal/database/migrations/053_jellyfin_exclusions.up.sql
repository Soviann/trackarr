CREATE TABLE IF NOT EXISTS jellyfin_exclusions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    external_source_id TEXT NOT NULL UNIQUE,
    title_name TEXT NOT NULL DEFAULT '',
    title_type TEXT NOT NULL DEFAULT 'movie',
    tmdb_id INTEGER,
    imdb_id TEXT,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
