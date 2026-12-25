BEGIN IMMEDIATE;

CREATE TABLE IF NOT EXISTS assets (
    sha256 TEXT PRIMARY KEY NOT NULL,
    media_type TEXT NOT NULL CHECK (media_type IN ('image/png', 'application/json')),
    byte_count INTEGER NOT NULL CHECK (byte_count > 0),
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS cards (
    id TEXT PRIMARY KEY NOT NULL,
    title TEXT NOT NULL,
    cover_asset TEXT REFERENCES assets(sha256),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS cards_recent ON cards (updated_at DESC, id);

CREATE TABLE IF NOT EXISTS card_documents (
    card_id TEXT PRIMARY KEY NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
    document TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS lorebooks (
    id TEXT PRIMARY KEY NOT NULL,
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS lorebook_revisions (
    lorebook_id TEXT NOT NULL REFERENCES lorebooks(id),
    revision INTEGER NOT NULL CHECK (revision > 0),
    title TEXT NOT NULL,
    document TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (lorebook_id, revision)
);

CREATE TABLE IF NOT EXISTS card_lorebooks (
    card_id TEXT PRIMARY KEY NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
    lorebook_id TEXT NOT NULL REFERENCES lorebooks(id),
    pinned_revision INTEGER,
    FOREIGN KEY (lorebook_id, pinned_revision) REFERENCES lorebook_revisions(lorebook_id, revision)
);

CREATE TABLE IF NOT EXISTS imports (
    id TEXT PRIMARY KEY NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('card', 'image', 'lorebook')),
    asset TEXT NOT NULL REFERENCES assets(sha256),
    card_id TEXT REFERENCES cards(id) ON DELETE SET NULL,
    lorebook_id TEXT,
    lorebook_revision INTEGER,
    source TEXT NOT NULL,
    imported_at INTEGER NOT NULL,
    FOREIGN KEY (lorebook_id, lorebook_revision) REFERENCES lorebook_revisions(lorebook_id, revision)
);
CREATE INDEX IF NOT EXISTS imports_card ON imports (card_id, imported_at DESC, id);
CREATE INDEX IF NOT EXISTS imports_recent ON imports (imported_at DESC, id);

CREATE TABLE IF NOT EXISTS image_lorebooks (
    import_id TEXT NOT NULL REFERENCES imports(id),
    lorebook_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    relation TEXT NOT NULL CHECK (relation IN ('embedded', 'attached')),
    PRIMARY KEY (import_id, lorebook_id, revision, relation),
    FOREIGN KEY (lorebook_id, revision) REFERENCES lorebook_revisions(lorebook_id, revision)
);

PRAGMA user_version = 1;
COMMIT;
