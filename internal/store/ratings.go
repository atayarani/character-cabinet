package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type CardRating struct {
	ID        string  `json:"id"`
	CardID    *string `json:"card_id"`
	CardTitle string  `json:"card_title"`
	Rating    string  `json:"rating"`
	RatedAt   int64   `json:"rated_at"`
}

func validateRating(rating string) error {
	if rating == "" || rating == "like" || rating == "dislike" {
		return nil
	}
	return fmt.Errorf("%w: rating must be like, dislike, or null", ErrInvalid)
}

func ratingKeys(doc, book json.RawMessage, assets []string, sources []json.RawMessage, metadata json.RawMessage) []string {
	seen := map[string]bool{}
	var keys []string
	add := func(key string) {
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	for _, asset := range assets {
		if asset = strings.TrimSpace(asset); asset != "" {
			add("asset:" + asset)
		}
	}
	if len(doc) > 0 {
		sum := sha256.Sum256([]byte(siteCardKey(doc, book)))
		add("content:" + hex.EncodeToString(sum[:]))
	}
	for _, raw := range sources {
		var src SiteSource
		if json.Unmarshal(raw, &src) != nil {
			continue
		}
		if site, remoteID := strings.TrimSpace(src.Site), strings.TrimSpace(src.RemoteID); site != "" && remoteID != "" {
			add("site:" + site + "\x00" + remoteID)
		}
		if pageURL := strings.TrimSpace(src.URL); pageURL != "" {
			add("url:" + pageURL)
		}
	}
	if len(metadata) > 0 {
		if fields, err := object(metadata); err == nil {
			var site, remoteID string
			_ = json.Unmarshal(fields["importSourceSite"], &site)
			_ = json.Unmarshal(fields["importSourceRemoteId"], &remoteID)
			if site, remoteID = strings.TrimSpace(site), strings.TrimSpace(remoteID); site != "" && remoteID != "" {
				add("site:" + site + "\x00" + remoteID)
			}
			var pageURL string
			if raw, ok := fields["importSourceUrl"]; ok && json.Unmarshal(raw, &pageURL) == nil {
				if pageURL = strings.TrimSpace(pageURL); pageURL != "" {
					add("url:" + pageURL)
				}
			}
		}
	}
	return keys
}

func cardRatingKeys(ctx context.Context, tx *sql.Tx, cardID string) (title string, keys []string, err error) {
	var doc, book string
	var metadata sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT c.title, d.document, COALESCE(r.document, ''), m.document
		FROM cards c
		JOIN card_documents d ON d.card_id = c.id
		LEFT JOIN card_lorebooks cl ON cl.card_id = c.id
		LEFT JOIN lorebook_revisions r ON r.lorebook_id = cl.lorebook_id
			AND r.revision = COALESCE(cl.pinned_revision, (SELECT MAX(revision) FROM lorebook_revisions WHERE lorebook_id = cl.lorebook_id))
		LEFT JOIN card_metadata m ON m.card_id = c.id
		WHERE c.id = ?
	`, cardID).Scan(&title, &doc, &book, &metadata)
	if err != nil {
		return "", nil, missing(err, "card")
	}
	rows, err := tx.QueryContext(ctx, `SELECT asset, source FROM imports WHERE kind = 'card' AND card_id = ?`, cardID)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var assets []string
	var sources []json.RawMessage
	for rows.Next() {
		var asset, source string
		if err := rows.Scan(&asset, &source); err != nil {
			return "", nil, err
		}
		assets = append(assets, asset)
		sources = append(sources, json.RawMessage(source))
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	var meta json.RawMessage
	if metadata.Valid {
		meta = json.RawMessage(metadata.String)
	}
	return title, ratingKeys(json.RawMessage(doc), json.RawMessage(book), assets, sources, meta), nil
}

func insertRatingKeys(ctx context.Context, tx *sql.Tx, ratingID string, keys []string) error {
	for _, key := range keys {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO card_rating_keys (key, rating_id) VALUES (?, ?)", key, ratingID); err != nil {
			return err
		}
	}
	return nil
}

func refreshCardRatingBeforeDelete(ctx context.Context, tx *sql.Tx, cardID string) error {
	var ratingID string
	err := tx.QueryRowContext(ctx, "SELECT id FROM card_ratings WHERE card_id = ?", cardID).Scan(&ratingID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	title, keys, err := cardRatingKeys(ctx, tx, cardID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE card_ratings SET card_title = ? WHERE id = ?", title, ratingID); err != nil {
		return err
	}
	return insertRatingKeys(ctx, tx, ratingID, keys)
}

func relinkCardRating(ctx context.Context, tx *sql.Tx, cardID string, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	placeholders := strings.TrimRight(strings.Repeat("?,", len(keys)), ",")
	args := make([]any, len(keys))
	for i, key := range keys {
		args[i] = key
	}
	var ratingID string
	err := tx.QueryRowContext(ctx, `
		SELECT r.id FROM card_ratings r
		JOIN card_rating_keys k ON k.rating_id = r.id
		WHERE r.card_id IS NULL AND k.key IN (`+placeholders+`)
		ORDER BY r.rated_at DESC, r.id DESC
		LIMIT 1
	`, args...).Scan(&ratingID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE card_ratings
		SET card_id = ?, card_title = (SELECT title FROM cards WHERE id = ?)
		WHERE id = ?
	`, cardID, cardID, ratingID); err != nil {
		return err
	}
	return insertRatingKeys(ctx, tx, ratingID, keys)
}

func (s *Store) SetCardRating(ctx context.Context, cardID, rating string) (Card, error) {
	return s.SetCardRatingIf(ctx, cardID, rating, nil)
}

// SetCardRatingIf refuses the change if the rating is not the expected one.
// Empty means unrated. A nil expected skips the check.
func (s *Store) SetCardRatingIf(ctx context.Context, cardID, rating string, expected *string) (Card, error) {
	if err := validateRating(rating); err != nil {
		return Card{}, err
	}
	var result Card
	err := s.write(ctx, func(tx *sql.Tx) error {
		if expected != nil {
			var current string
			err := tx.QueryRowContext(ctx, "SELECT rating FROM card_ratings WHERE card_id = ?", cardID).Scan(&current)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if current != *expected {
				return fmt.Errorf("%w: the rating changed", ErrConflict)
			}
		}
		if err := setCardRating(ctx, tx, cardID, rating); err != nil {
			return err
		}
		var err error
		result, err = getCard(ctx, tx, cardID)
		return err
	})
	return result, err
}

func setCardRating(ctx context.Context, tx *sql.Tx, cardID, rating string) error {
	title, keys, err := cardRatingKeys(ctx, tx, cardID)
	if err != nil {
		return err
	}
	if rating == "" {
		var existingID string
		err := tx.QueryRowContext(ctx, "SELECT id FROM card_ratings WHERE card_id = ?", cardID).Scan(&existingID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if existingID != "" {
			rows, err := tx.QueryContext(ctx, "SELECT key FROM card_rating_keys WHERE rating_id = ?", existingID)
			if err != nil {
				return err
			}
			seen := make(map[string]bool, len(keys))
			for _, key := range keys {
				seen[key] = true
			}
			for rows.Next() {
				var key string
				if err := rows.Scan(&key); err != nil {
					rows.Close()
					return err
				}
				if !seen[key] {
					seen[key] = true
					keys = append(keys, key)
				}
			}
			if err := rows.Close(); err != nil {
				return err
			}
			if err := rows.Err(); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM card_ratings WHERE id = ?", existingID); err != nil {
				return err
			}
		}
		if len(keys) == 0 {
			return nil
		}
		placeholders := strings.TrimRight(strings.Repeat("?,", len(keys)), ",")
		args := make([]any, len(keys))
		for i, key := range keys {
			args[i] = key
		}
		_, err = tx.ExecContext(ctx, `
				DELETE FROM card_ratings
				WHERE card_id IS NULL AND id IN (
					SELECT rating_id FROM card_rating_keys WHERE key IN (`+placeholders+`)
				)
			`, args...)
		return err
	}
	var ratingID string
	var ts int64
	if err := tx.QueryRowContext(ctx, "SELECT MAX(?, COALESCE(MAX(rated_at), 0) + 1) FROM card_ratings", now()).Scan(&ts); err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, "SELECT id FROM card_ratings WHERE card_id = ?", cardID).Scan(&ratingID)
	if errors.Is(err, sql.ErrNoRows) {
		ratingID = id()
		if _, err := tx.ExecContext(ctx, "INSERT INTO card_ratings (id, card_id, card_title, rating, rated_at) VALUES (?, ?, ?, ?, ?)",
			ratingID, cardID, title, rating, ts); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if _, err := tx.ExecContext(ctx, "UPDATE card_ratings SET card_title = ?, rating = ?, rated_at = ? WHERE id = ?",
		title, rating, ts, ratingID); err != nil {
		return err
	}
	return insertRatingKeys(ctx, tx, ratingID, keys)
}

func (s *Store) ListRatings(ctx context.Context, rating string, limit, offset int) ([]CardRating, error) {
	if err := page(limit, offset); err != nil {
		return nil, err
	}
	if err := validateRating(rating); err != nil {
		return nil, err
	}
	query := "SELECT id, card_id, card_title, rating, rated_at FROM card_ratings"
	var args []any
	if rating != "" {
		query += " WHERE rating = ?"
		args = append(args, rating)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY rated_at DESC, id DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []CardRating{}
	for rows.Next() {
		var item CardRating
		if err := rows.Scan(&item.ID, &item.CardID, &item.CardTitle, &item.Rating, &item.RatedAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
