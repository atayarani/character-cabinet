BEGIN IMMEDIATE;

CREATE TABLE presets (
    asset TEXT PRIMARY KEY NOT NULL REFERENCES assets(sha256),
    title TEXT NOT NULL,
    source TEXT NOT NULL,
    saved_at INTEGER NOT NULL
);
CREATE INDEX presets_recent ON presets (saved_at DESC, asset);
CREATE INDEX standalone_book_assets ON imports (asset) WHERE kind = 'lorebook';

PRAGMA user_version = 6;
COMMIT;
