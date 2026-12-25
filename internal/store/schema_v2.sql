BEGIN IMMEDIATE;

-- Receipt and private legacy metadata. Keep a receipt if the app card is
-- deleted: rerunning a browser copy must not resurrect a deliberate deletion.
CREATE TABLE IF NOT EXISTS ardia_copies (
    source_id TEXT PRIMARY KEY NOT NULL,
    card_id TEXT UNIQUE REFERENCES cards(id) ON DELETE SET NULL,
    payload_sha256 TEXT NOT NULL,
    metadata TEXT NOT NULL,
    copied_at INTEGER NOT NULL
);

PRAGMA user_version = 2;
COMMIT;
