BEGIN IMMEDIATE;

CREATE TABLE card_gallery (
    position INTEGER PRIMARY KEY,
    card_id TEXT NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
    asset TEXT NOT NULL REFERENCES assets(sha256),
    UNIQUE (card_id, asset)
);

PRAGMA user_version = 5;
COMMIT;
