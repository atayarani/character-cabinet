BEGIN;
CREATE TABLE conversations (
    id TEXT PRIMARY KEY NOT NULL,
    document TEXT NOT NULL
);
PRAGMA user_version = 9;
COMMIT;
