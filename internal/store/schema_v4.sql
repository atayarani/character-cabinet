BEGIN IMMEDIATE;

CREATE TABLE lorebook_origins (
    lorebook_id TEXT PRIMARY KEY NOT NULL REFERENCES lorebooks(id),
    card_id TEXT REFERENCES cards(id) ON DELETE SET NULL,
    card_title TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('imported', 'included', 'inferred'))
);

-- Only the receipt's original lorebook is evidence of import provenance.
INSERT OR IGNORE INTO lorebook_origins (lorebook_id, card_id, card_title, kind)
    SELECT i.lorebook_id, i.card_id, c.title, 'imported'
    FROM imports i JOIN cards c ON c.id = i.card_id
    WHERE i.kind = 'card' AND i.lorebook_id IS NOT NULL
    ORDER BY i.imported_at, i.id;

-- An existing receipt, including a standalone import or one with a deleted
-- card, takes precedence over assumptions from the current links.
INSERT INTO lorebook_origins (lorebook_id, card_id, card_title, kind)
    SELECT l.lorebook_id, MIN(l.card_id), MIN(c.title), 'inferred'
    FROM card_lorebooks l JOIN cards c ON c.id = l.card_id
    LEFT JOIN (SELECT DISTINCT lorebook_id FROM imports WHERE lorebook_id IS NOT NULL) i
        ON i.lorebook_id = l.lorebook_id
    WHERE i.lorebook_id IS NULL
    GROUP BY l.lorebook_id
    HAVING COUNT(*) = 1;

PRAGMA user_version = 4;
COMMIT;
