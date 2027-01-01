package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

type CardSummary struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	CoverAsset      *string  `json:"cover_asset"`
	CreatedAt       int64    `json:"created_at"`
	UpdatedAt       int64    `json:"updated_at"`
	Tags            []string `json:"tags"`
	Rating          string   `json:"rating,omitempty"`
	UpdateAvailable bool     `json:"update_available,omitempty"`
}

type BookLink struct {
	ID             string `json:"id"`
	PinnedRevision *int64 `json:"pinned_revision"`
}

type ResolvedBookLink struct {
	BookLink
	Revision int64 `json:"revision"`
}

type Card struct {
	CardSummary
	Document      json.RawMessage   `json:"document"`
	Lorebook      *ResolvedBookLink `json:"lorebook"`
	Metadata      json.RawMessage   `json:"metadata,omitempty"`
	EditVersion   string            `json:"edit_version"`
	GalleryAssets []string          `json:"gallery_assets,omitempty"`
}

// Each optional member is a RawMessage to distinguish an absent property
// (don't touch it) from explicit null (clear a cover or lorebook link).
type CardPatch struct {
	Document        json.RawMessage `json:"document,omitempty"`
	CoverAsset      json.RawMessage `json:"cover_asset,omitempty"`
	Lorebook        json.RawMessage `json:"lorebook,omitempty"`
	LorebookContent json.RawMessage `json:"lorebook_document,omitempty"`
	Metadata        json.RawMessage `json:"metadata,omitempty"`
	TouchUpdatedAt  *bool           `json:"touch_updated_at,omitempty"`
	IfEditVersion   string          `json:"if_edit_version,omitempty"`
	// IfLorebook is the link that the caller saw, or null for no link.
	IfLorebook json.RawMessage `json:"if_lorebook,omitempty"`
}

func cardFields(doc json.RawMessage) (fields, top map[string]json.RawMessage, err error) {
	top, err = object(doc)
	if err != nil {
		return nil, nil, err
	}
	if data, ok := top["data"]; ok {
		fields, err = object(data)
		return fields, top, err
	}
	return top, nil, nil
}

func cardParts(doc json.RawMessage) (json.RawMessage, string, json.RawMessage, error) {
	fields, top, err := cardFields(doc)
	if err != nil {
		return nil, "", nil, err
	}
	var hasCardField bool
	for _, key := range []string{"name", "char_name", "description", "char_persona"} {
		var value *string
		if raw, ok := fields[key]; ok && json.Unmarshal(raw, &value) == nil && value != nil {
			hasCardField = true
			break
		}
	}
	if !hasCardField {
		return nil, "", nil, fmt.Errorf("%w: expected a character name or description", ErrInvalid)
	}
	title := label(fields, "Untitled card", "name", "char_name")
	book := fields["character_book"]
	if string(book) == "null" {
		book = nil
	}
	delete(fields, "character_book")
	clean, err := json.Marshal(fields)
	if err == nil && top != nil {
		top["data"] = clean
		clean, err = json.Marshal(top)
	}
	return clean, title, book, err
}

func coverExists(ctx context.Context, q querier, cover *string) error {
	if cover == nil {
		return nil
	}
	var mediaType string
	if err := q.QueryRowContext(ctx, "SELECT media_type FROM assets WHERE sha256 = ?", *cover).Scan(&mediaType); err != nil {
		return missing(err, "cover asset")
	}
	if mediaType != "image/png" {
		return fmt.Errorf("%w: a cover must be a PNG or APNG", ErrInvalid)
	}
	return nil
}

func insertCard(ctx context.Context, tx *sql.Tx, doc json.RawMessage, title string, cover *string) (string, error) {
	if err := coverExists(ctx, tx, cover); err != nil {
		return "", err
	}
	cardID, time := id(), now()
	if _, err := tx.ExecContext(ctx, "INSERT INTO cards VALUES (?, ?, ?, ?, ?)", cardID, title, cover, time, time); err != nil {
		return "", err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO card_documents VALUES (?, ?)", cardID, string(doc))
	return cardID, err
}

func setBookLink(ctx context.Context, tx *sql.Tx, cardID string, link *BookLink) error {
	if link == nil {
		_, err := tx.ExecContext(ctx, "DELETE FROM card_lorebooks WHERE card_id = ?", cardID)
		return err
	}
	if _, err := bookRevision(ctx, tx, link.ID, link.PinnedRevision); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM version_only_lorebooks WHERE lorebook_id = ?", link.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO card_lorebooks VALUES (?, ?, ?)
		ON CONFLICT(card_id) DO UPDATE SET lorebook_id=excluded.lorebook_id, pinned_revision=excluded.pinned_revision
	`, cardID, link.ID, link.PinnedRevision)
	return err
}

func requireBookLink(ctx context.Context, tx *sql.Tx, cardID string, expected json.RawMessage) error {
	var want, current *BookLink
	if err := json.Unmarshal(expected, &want); err != nil {
		return fmt.Errorf("%w: if_lorebook must be a lorebook link or null", ErrInvalid)
	}
	var link BookLink
	err := tx.QueryRowContext(ctx, "SELECT lorebook_id, pinned_revision FROM card_lorebooks WHERE card_id = ?", cardID).
		Scan(&link.ID, &link.PinnedRevision)
	switch {
	case err == nil:
		current = &link
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if !reflect.DeepEqual(want, current) {
		return fmt.Errorf("%w: the lorebook link changed, reopen the card before saving", ErrConflict)
	}
	return nil
}

func setCardMetadata(ctx context.Context, tx *sql.Tx, cardID string, metadata json.RawMessage) error {
	if metadata == nil {
		return nil
	}
	if _, err := object(metadata); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO card_metadata VALUES (?, ?)
		ON CONFLICT(card_id) DO UPDATE SET document=excluded.document
	`, cardID, string(metadata))
	return err
}

func (s *Store) CreateCard(ctx context.Context, doc json.RawMessage, cover *string, metadata json.RawMessage) (Card, error) {
	saved, err := s.createCard(ctx, doc, cover, metadata, nil)
	if err != nil {
		return Card{}, err
	}
	return s.GetCard(ctx, saved.CardID)
}

// createCard makes a card. A site save can match an existing card instead.
func (s *Store) createCard(ctx context.Context, doc json.RawMessage, cover *string, metadata json.RawMessage, site *siteSave) (SiteImportResult, error) {
	clean, title, book, err := cardParts(doc)
	if err != nil {
		return SiteImportResult{}, err
	}
	var gallery []string
	var contentHash string
	if site != nil {
		if err := coverExists(ctx, s.db, cover); err != nil {
			return SiteImportResult{}, err
		}
		gallery = site.gallery
		site.snapshot = cardSnapshot{document: clean, book: book, cover: cover}
		if site.snapshot.artwork, err = artworkHash(s.assetsDir, cover); err != nil {
			return SiteImportResult{}, err
		}
		if contentHash, err = site.snapshot.hash(); err != nil {
			return SiteImportResult{}, err
		}
	}
	result := SiteImportResult{CardName: title}
	err = s.write(ctx, func(tx *sql.Tx) error {
		var sources []json.RawMessage
		if site != nil {
			match, err := findSiteCard(ctx, tx, site.source, contentHash)
			bySource := match != ""
			if err == nil && match == "" {
				match, err = findSiteDuplicate(ctx, tx, title, clean, book)
			}
			if err != nil {
				return err
			}
			if match != "" {
				result, err = s.recordSiteSave(ctx, tx, match, bySource, *site)
				return err
			}
			raw, err := json.Marshal(site.source)
			if err != nil {
				return err
			}
			sources = []json.RawMessage{raw}
		}
		cardID, err := insertCard(ctx, tx, clean, title, cover)
		if err != nil {
			return err
		}
		result.CardID = cardID
		if _, err := addGalleryAssets(ctx, tx, cardID, gallery); err != nil {
			return err
		}
		if err := setCardMetadata(ctx, tx, cardID, metadata); err != nil {
			return err
		}
		if err := relinkCardRating(ctx, tx, cardID, ratingKeys(clean, book, nil, sources, metadata)); err != nil {
			return err
		}
		if book != nil {
			l, err := newLorebook(ctx, tx, book)
			if err != nil {
				return err
			}
			kind := "included"
			if site != nil {
				kind = "imported"
				site.snapshot.bookID, site.snapshot.bookRevision = &l.ID, &l.Revision
			}
			if err := recordLorebookOrigin(ctx, tx, l.ID, cardID, kind); err != nil {
				return err
			}
			if err := setBookLink(ctx, tx, cardID, &BookLink{ID: l.ID, PinnedRevision: &l.Revision}); err != nil {
				return err
			}
		}
		if site != nil {
			result.Result = SiteResultCreated
			result.Version, err = s.recordFirstVersion(ctx, tx, cardID, *site)
		}
		return err
	})
	return result, err
}

// Use the same wrapped or flat document shape as cardFields.
const workingTagsSQL = `d.document -> CASE WHEN json_type(d.document, '$.data') IS NULL
	THEN '$.tags' ELSE '$.data.tags' END`

func cardTags(raw []byte) []string {
	tags := []string{}
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) == nil {
		for _, entry := range entries {
			var tag string
			if json.Unmarshal(entry, &tag) == nil && strings.TrimSpace(tag) != "" {
				tags = append(tags, tag)
			}
		}
	}
	return tags
}

const updateAvailableSQL = `COALESCE((SELECT MAX(v.version) FROM card_versions v WHERE v.card_id = c.id AND v.kind = 'upstream') > COALESCE(vs.applied_version, 0), 0)`

func (s *Store) ListCards(ctx context.Context, limit, offset int) ([]CardSummary, error) {
	if err := page(limit, offset); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.title, c.cover_asset, c.created_at, c.updated_at, `+workingTagsSQL+`, COALESCE(cr.rating, ''), `+updateAvailableSQL+`
		FROM cards c JOIN card_documents d ON d.card_id = c.id
		LEFT JOIN card_ratings cr ON cr.card_id = c.id
		LEFT JOIN card_version_state vs ON vs.card_id = c.id
		ORDER BY c.updated_at DESC, c.id LIMIT ? OFFSET ?
	`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []CardSummary{}
	for rows.Next() {
		var c CardSummary
		var tags []byte
		if err := rows.Scan(&c.ID, &c.Title, &c.CoverAsset, &c.CreatedAt, &c.UpdatedAt, &tags, &c.Rating, &c.UpdateAvailable); err != nil {
			return nil, err
		}
		c.Tags = cardTags(tags)
		result = append(result, c)
	}
	return result, rows.Err()
}

// The editor changes documents and private metadata independently of covers and lore.
func cardEditVersion(doc string, metadata *string) string {
	hash := sha256.New()
	hash.Write([]byte(doc))
	hash.Write([]byte{0})
	if metadata != nil {
		hash.Write([]byte(*metadata))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func (s *Store) GetCard(ctx context.Context, cardID string) (Card, error) {
	return getCard(ctx, s.db, cardID)
}

func getCard(ctx context.Context, q querier, cardID string) (Card, error) {
	var c Card
	var bookID *string
	var pin, revision *int64
	var doc string
	var metadata *string
	var gallery string
	var tags []byte
	err := q.QueryRowContext(ctx, `
		SELECT c.id, c.title, c.cover_asset, c.created_at, c.updated_at, d.document, `+workingTagsSQL+`, COALESCE(cr.rating, ''), `+updateAvailableSQL+`,
			cl.lorebook_id, cl.pinned_revision, COALESCE(cl.pinned_revision,
			(SELECT MAX(r.revision) FROM lorebook_revisions r WHERE r.lorebook_id = cl.lorebook_id)),
			m.document, (SELECT json_group_array(asset ORDER BY position) FROM card_gallery WHERE card_id = c.id)
		FROM cards c JOIN card_documents d ON d.card_id = c.id
		LEFT JOIN card_ratings cr ON cr.card_id = c.id
		LEFT JOIN card_version_state vs ON vs.card_id = c.id
		LEFT JOIN card_lorebooks cl ON cl.card_id = c.id
		LEFT JOIN card_metadata m ON m.card_id = c.id
		WHERE c.id = ?
	`, cardID).Scan(&c.ID, &c.Title, &c.CoverAsset, &c.CreatedAt, &c.UpdatedAt, &doc, &tags, &c.Rating, &c.UpdateAvailable, &bookID, &pin, &revision, &metadata, &gallery)
	if err != nil {
		return Card{}, missing(err, "card")
	}
	if err := json.Unmarshal([]byte(gallery), &c.GalleryAssets); err != nil {
		return Card{}, err
	}
	c.Tags = cardTags(tags)
	c.Document = json.RawMessage(doc)
	c.EditVersion = cardEditVersion(doc, metadata)
	if metadata != nil {
		c.Metadata = json.RawMessage(*metadata)
	}
	if bookID != nil && revision != nil {
		c.Lorebook = &ResolvedBookLink{BookLink: BookLink{ID: *bookID, PinnedRevision: pin}, Revision: *revision}
	}
	return c, nil
}

func (s *Store) PatchCard(ctx context.Context, cardID string, patch CardPatch) (Card, error) {
	if patch.Document == nil && patch.CoverAsset == nil && patch.Lorebook == nil && patch.LorebookContent == nil && patch.Metadata == nil {
		return Card{}, fmt.Errorf("%w: no card changes", ErrInvalid)
	}
	if patch.Lorebook != nil && patch.LorebookContent != nil {
		return Card{}, fmt.Errorf("%w: set the lorebook link or its document, not both", ErrInvalid)
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		var title string
		var cover *string
		if err := tx.QueryRowContext(ctx, "SELECT title, cover_asset FROM cards WHERE id = ?", cardID).
			Scan(&title, &cover); err != nil {
			return missing(err, "card")
		}
		if patch.IfEditVersion != "" {
			var doc string
			var metadata *string
			if err := tx.QueryRowContext(ctx, `
				SELECT d.document, m.document FROM card_documents d
				LEFT JOIN card_metadata m ON m.card_id = d.card_id WHERE d.card_id = ?
			`, cardID).Scan(&doc, &metadata); err != nil {
				return missing(err, "card")
			}
			if cardEditVersion(doc, metadata) != patch.IfEditVersion {
				return fmt.Errorf("%w: card text or private metadata changed, reopen the card before saving", ErrConflict)
			}
		}
		if patch.IfLorebook != nil {
			if err := requireBookLink(ctx, tx, cardID, patch.IfLorebook); err != nil {
				return err
			}
		}
		if patch.Document != nil {
			doc, newTitle, book, err := cardParts(patch.Document)
			if err != nil {
				return err
			}
			if book != nil {
				return fmt.Errorf("%w: edit lorebook revisions separately from the card document", ErrInvalid)
			}
			title = newTitle
			if _, err := tx.ExecContext(ctx, "UPDATE card_documents SET document = ? WHERE card_id = ?", string(doc), cardID); err != nil {
				return err
			}
		}
		if patch.CoverAsset != nil {
			cover = nil
			if err := json.Unmarshal(patch.CoverAsset, &cover); err != nil {
				return fmt.Errorf("%w: cover_asset must be an asset SHA-256 or null", ErrInvalid)
			}
			if err := coverExists(ctx, tx, cover); err != nil {
				return err
			}
		}
		if patch.Lorebook != nil {
			var link *BookLink
			if err := json.Unmarshal(patch.Lorebook, &link); err != nil {
				return fmt.Errorf("%w: expected a lorebook link or null", ErrInvalid)
			}
			if err := setBookLink(ctx, tx, cardID, link); err != nil {
				return err
			}
		}
		if patch.LorebookContent != nil {
			if err := applyCardLorebook(ctx, tx, cardID, patch.LorebookContent); err != nil {
				return err
			}
		}
		if err := setCardMetadata(ctx, tx, cardID, patch.Metadata); err != nil {
			return err
		}
		touch := patch.TouchUpdatedAt == nil || *patch.TouchUpdatedAt
		_, err := tx.ExecContext(ctx, "UPDATE cards SET title = ?, cover_asset = ?, updated_at = CASE WHEN ? THEN ? ELSE updated_at END WHERE id = ?",
			title, cover, touch, now(), cardID)
		return err
	})
	if err != nil {
		return Card{}, err
	}
	return s.GetCard(ctx, cardID)
}

// An edit through the card form must not change a lorebook shared by other cards.
func applyCardLorebook(ctx context.Context, tx *sql.Tx, cardID string, content json.RawMessage) error {
	if string(content) == "null" {
		return setBookLink(ctx, tx, cardID, nil)
	}
	fields, err := object(content)
	if err != nil {
		return err
	}
	doc, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	var current string
	err = tx.QueryRowContext(ctx, `
		SELECT r.document FROM card_lorebooks cl JOIN lorebook_revisions r ON r.lorebook_id = cl.lorebook_id AND r.revision =
			COALESCE(cl.pinned_revision, (SELECT MAX(revision) FROM lorebook_revisions WHERE lorebook_id = cl.lorebook_id))
		WHERE cl.card_id = ?
	`, cardID).Scan(&current)
	if err == nil && bytes.Equal([]byte(current), doc) {
		return nil
	}
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	l, err := newLorebook(ctx, tx, doc)
	if err != nil {
		return err
	}
	return setBookLink(ctx, tx, cardID, &BookLink{ID: l.ID, PinnedRevision: &l.Revision})
}

func (s *Store) DeleteCard(ctx context.Context, cardID string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if err := refreshCardRatingBeforeDelete(ctx, tx, cardID); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM cards WHERE id = ?", cardID)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n == 0 {
			return fmt.Errorf("%w: card", ErrNotFound)
		}
		return err
	})
}
