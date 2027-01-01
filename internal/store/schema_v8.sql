-- migrateToV8 runs this script, recovers baselines, and sets user_version in one transaction.
CREATE TABLE card_versions (
    id TEXT PRIMARY KEY NOT NULL,
    card_id TEXT NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
    version INTEGER NOT NULL CHECK (version > 0),
    kind TEXT NOT NULL CHECK (kind IN ('upstream', 'checkpoint')),
    document TEXT NOT NULL,
    cover_asset TEXT REFERENCES assets(sha256),
    -- Covers the image chunks only. The cover file also holds the card text.
    artwork_hash TEXT NOT NULL,
    lorebook_id TEXT,
    lorebook_revision INTEGER,
    source TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (card_id, version),
    FOREIGN KEY (lorebook_id, lorebook_revision) REFERENCES lorebook_revisions(lorebook_id, revision)
);
CREATE UNIQUE INDEX card_versions_upstream_hash ON card_versions (card_id, content_hash) WHERE kind = 'upstream';

CREATE TABLE card_version_state (
    card_id TEXT PRIMARY KEY NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
    applied_version INTEGER,
    baseline_state TEXT NOT NULL CHECK (baseline_state IN ('known', 'unknown')),
    FOREIGN KEY (card_id, applied_version) REFERENCES card_versions(card_id, version)
);

-- Lorebooks that only an unapplied version uses. Library lists omit them until a card links one.
CREATE TABLE version_only_lorebooks (
    lorebook_id TEXT PRIMARY KEY NOT NULL REFERENCES lorebooks(id)
);
