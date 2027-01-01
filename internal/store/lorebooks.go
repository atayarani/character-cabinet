package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type LorebookSummary struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Title    string `json:"title"`
	SavedAt  int64  `json:"saved_at"`
}

type Lorebook struct {
	LorebookSummary
	Document json.RawMessage `json:"document"`
	Origin   *LorebookOrigin `json:"origin,omitempty"`
}

type LorebookOrigin struct {
	CardID    *string `json:"card_id,omitempty"`
	CardTitle string  `json:"card_title"`
	Kind      string  `json:"kind"`
}

func recordLorebookOrigin(ctx context.Context, tx *sql.Tx, bookID, cardID, kind string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO lorebook_origins (lorebook_id, card_id, card_title, kind)
		SELECT ?, id, title, ? FROM cards WHERE id = ?`, bookID, kind, cardID)
	return err
}

func getLorebookOrigin(ctx context.Context, q querier, bookID string) (*LorebookOrigin, error) {
	var origin LorebookOrigin
	err := q.QueryRowContext(ctx, `
		SELECT o.card_id, COALESCE(c.title, o.card_title), o.kind
		FROM lorebook_origins o LEFT JOIN cards c ON c.id = o.card_id
		WHERE o.lorebook_id = ?`, bookID).Scan(&origin.CardID, &origin.CardTitle, &origin.Kind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &origin, err
}

func text(raw json.RawMessage) string {
	var value string
	_ = json.Unmarshal(raw, &value)
	return strings.TrimSpace(value)
}

func label(fields map[string]json.RawMessage, fallback string, keys ...string) string {
	for _, key := range keys {
		if value := text(fields[key]); value != "" {
			chars := []rune(value)
			if len(chars) > 512 {
				value = string(chars[:512])
			}
			return value
		}
	}
	return fallback
}

func enterRevision(ctx context.Context, tx *sql.Tx, bookID string, revision int64, doc json.RawMessage) (Lorebook, error) {
	fields, err := object(doc)
	if err != nil {
		return Lorebook{}, err
	}
	// Character Card lorebooks use an array; SillyTavern world info can be an
	// object keyed by entry ID. Preserve both; do not convert one into the other.
	entries := bytes.TrimSpace(fields["entries"])
	if len(entries) == 0 || (entries[0] != '[' && entries[0] != '{') {
		return Lorebook{}, fmt.Errorf("%w: lorebook entries must be an array or object", ErrInvalid)
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return Lorebook{}, err
	}
	l := Lorebook{
		LorebookSummary: LorebookSummary{bookID, revision, label(fields, "Untitled lorebook", "name", "title"), now()},
		Document:        raw,
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO lorebook_revisions VALUES (?, ?, ?, ?, ?)",
		l.ID, l.Revision, l.Title, string(l.Document), l.SavedAt)
	return l, err
}

func newLorebook(ctx context.Context, tx *sql.Tx, doc json.RawMessage) (Lorebook, error) {
	bookID := id()
	if _, err := tx.ExecContext(ctx, "INSERT INTO lorebooks VALUES (?, ?)", bookID, now()); err != nil {
		return Lorebook{}, err
	}
	return enterRevision(ctx, tx, bookID, 1, doc)
}

func (s *Store) CreateLorebook(ctx context.Context, doc json.RawMessage) (l Lorebook, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		l, err = newLorebook(ctx, tx, doc)
		return err
	})
	return
}

func (s *Store) ReviseLorebook(ctx context.Context, bookID string, doc json.RawMessage) (Lorebook, error) {
	return s.ReviseLorebookIf(ctx, bookID, doc, nil)
}

// ReviseLorebookIf refuses the revision if the latest one is not ifRevision.
// A nil ifRevision skips the check.
func (s *Store) ReviseLorebookIf(ctx context.Context, bookID string, doc json.RawMessage, ifRevision *int64) (l Lorebook, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		n, e := bookRevision(ctx, tx, bookID, nil)
		if e != nil {
			return e
		}
		if ifRevision != nil && *ifRevision != n {
			return fmt.Errorf("%w: the lorebook changed", ErrConflict)
		}
		l, err = enterRevision(ctx, tx, bookID, n+1, doc)
		if err == nil {
			l.Origin, err = getLorebookOrigin(ctx, tx, bookID)
		}
		return err
	})
	return
}

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func bookRevision(ctx context.Context, q querier, id string, pin *int64) (int64, error) {
	query, args := "SELECT revision FROM lorebook_revisions WHERE lorebook_id = ?", []any{id}
	if pin != nil {
		if *pin <= 0 {
			return 0, fmt.Errorf("%w: revision must be positive", ErrInvalid)
		}
		query += " AND revision = ?"
		args = append(args, *pin)
	}
	query += " ORDER BY revision DESC LIMIT 1"
	var n int64
	err := q.QueryRowContext(ctx, query, args...).Scan(&n)
	return n, missing(err, "lorebook or revision")
}

func (s *Store) GetLorebook(ctx context.Context, bookID string, pin *int64) (Lorebook, error) {
	n, err := bookRevision(ctx, s.db, bookID, pin)
	if err != nil {
		return Lorebook{}, err
	}
	l := Lorebook{LorebookSummary: LorebookSummary{ID: bookID, Revision: n}}
	var doc string
	err = s.db.QueryRowContext(ctx, `
		SELECT title, created_at, document FROM lorebook_revisions WHERE lorebook_id = ? AND revision = ?
	`, bookID, n).Scan(&l.Title, &l.SavedAt, &doc)
	l.Document = json.RawMessage(doc)
	if err == nil {
		l.Origin, err = getLorebookOrigin(ctx, s.db, bookID)
	}
	return l, err
}

func (s *Store) ListLorebooks(ctx context.Context, limit, offset int) ([]LorebookSummary, error) {
	if err := page(limit, offset); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT l.id, r.revision, r.title, r.created_at
		FROM lorebooks l JOIN lorebook_revisions r ON r.lorebook_id = l.id AND r.revision = (
			SELECT MAX(revision) FROM lorebook_revisions WHERE lorebook_id = l.id
		) WHERE l.id NOT IN (SELECT lorebook_id FROM version_only_lorebooks)
		ORDER BY r.created_at DESC, l.id LIMIT ? OFFSET ?
	`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []LorebookSummary{}
	for rows.Next() {
		var l LorebookSummary
		if err := rows.Scan(&l.ID, &l.Revision, &l.Title, &l.SavedAt); err != nil {
			return nil, err
		}
		result = append(result, l)
	}
	return result, rows.Err()
}
