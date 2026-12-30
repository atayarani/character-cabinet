BEGIN IMMEDIATE;

CREATE TABLE card_ratings (
    id TEXT PRIMARY KEY NOT NULL,
    card_id TEXT UNIQUE REFERENCES cards(id) ON DELETE SET NULL,
    card_title TEXT NOT NULL,
    rating TEXT NOT NULL CHECK (rating IN ('like', 'dislike')),
    rated_at INTEGER NOT NULL
);
CREATE INDEX card_ratings_recent ON card_ratings (rated_at DESC, id);

CREATE TABLE card_rating_keys (
    key TEXT NOT NULL,
    rating_id TEXT NOT NULL REFERENCES card_ratings(id) ON DELETE CASCADE,
    PRIMARY KEY (key, rating_id)
);
CREATE INDEX card_rating_keys_rating ON card_rating_keys (rating_id);

PRAGMA user_version = 7;
COMMIT;
