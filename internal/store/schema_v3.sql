BEGIN IMMEDIATE;

CREATE TABLE IF NOT EXISTS card_metadata (
    card_id TEXT PRIMARY KEY NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
    document TEXT NOT NULL
);
INSERT OR IGNORE INTO card_metadata
    SELECT card_id, metadata FROM ardia_copies WHERE card_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS library_identity (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    id TEXT NOT NULL
);
INSERT OR IGNORE INTO library_identity VALUES (1, lower(hex(randomblob(16))));

PRAGMA user_version = 3;
COMMIT;
