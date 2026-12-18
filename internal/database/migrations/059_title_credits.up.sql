CREATE TABLE IF NOT EXISTS title_credits (
    title_id INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    name_norm TEXT NOT NULL,
    role TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_title_credits_norm_role ON title_credits(name_norm, role);
CREATE INDEX IF NOT EXISTS idx_title_credits_title ON title_credits(title_id);
