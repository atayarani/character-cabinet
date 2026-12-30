package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

type SiteSource struct {
	Site     string `json:"site"`
	URL      string `json:"url"`
	RemoteID string `json:"remote_id,omitempty"`
}

type SiteImport struct {
	Source        SiteSource      `json:"source"`
	Asset         string          `json:"asset,omitempty"`
	Document      json.RawMessage `json:"document,omitempty"`
	SiteData      json.RawMessage `json:"site_data,omitempty"`
	CoverAsset    *string         `json:"cover_asset,omitempty"`
	Filename      string          `json:"source_file_name,omitempty"`
	GalleryAssets []string        `json:"gallery_assets,omitempty"`
}

type SiteImportResult struct {
	CardID    string `json:"card_id"`
	CardName  string `json:"card_name"`
	Duplicate bool   `json:"duplicate"`
}

// ImportSiteCard accepts browser-fetched data. It never fetches a URL itself.
func (s *Store) ImportSiteCard(ctx context.Context, in SiteImport) (SiteImportResult, error) {
	page, err := url.Parse(in.Source.URL)
	if err != nil || page.Hostname() == "" || page.User != nil || (page.Scheme != "https" && page.Scheme != "http") || strings.TrimSpace(in.Source.Site) == "" {
		return SiteImportResult{}, fmt.Errorf("%w: expected a site and a page URL", ErrInvalid)
	}
	if in.Asset != "" && in.CoverAsset != nil {
		return SiteImportResult{}, fmt.Errorf("%w: an original asset supplies its own cover", ErrInvalid)
	}
	if len(in.GalleryAssets) > 240 {
		return SiteImportResult{}, fmt.Errorf("%w: a site import can include at most 240 gallery images", ErrInvalid)
	}
	var fallback json.RawMessage
	if in.SiteData != nil {
		canMerge := in.Source.Site == "character_tavern" || in.Source.Site == "chub" || in.Source.Site == "characterhub"
		if in.Document != nil || (in.Asset != "" && !canMerge) {
			return SiteImportResult{}, fmt.Errorf("%w: site data conflicts with the card document", ErrInvalid)
		}
		fallback, err = mapSiteDocument(in.Source.Site, in.SiteData)
		if err != nil {
			return SiteImportResult{}, err
		}
		if in.Asset == "" {
			in.Document = fallback
			if in.Source.Site == "character_tavern" {
				if _, err := sitePNGDocument(in.Source.Site, nil, fallback); err != nil {
					return SiteImportResult{}, err
				}
			}
		}
	}
	metadata, err := json.Marshal(map[string]string{
		"importSource": "url", "importSourceUrl": in.Source.URL, "sourceFileName": in.Filename,
		"importSourceSite": in.Source.Site, "importSourceRemoteId": in.Source.RemoteID,
	})
	if err != nil {
		return SiteImportResult{}, err
	}
	if in.Asset != "" {
		source, err := json.Marshal(in.Source)
		if err != nil {
			return SiteImportResult{}, err
		}
		i, err := s.importAsset(ctx, ImportRequest{
			Kind: "card", Asset: in.Asset, Source: source, Metadata: metadata, Document: in.Document, siteFallback: fallback, galleryAssets: in.GalleryAssets,
		}, &in.Source)
		if err != nil {
			return SiteImportResult{}, err
		}
		return SiteImportResult{*i.CardID, i.cardName, i.duplicate}, nil
	}
	if in.CoverAsset == nil && in.Document != nil {
		var blank bytes.Buffer
		if err := WriteDefaultCover(&blank); err != nil {
			return SiteImportResult{}, err
		}
		asset, err := s.PutAsset(ctx, "image/png", &blank)
		if err != nil {
			return SiteImportResult{}, err
		}
		in.CoverAsset = &asset.SHA256
	}
	cardID, name, duplicate, err := s.createCard(ctx, in.Document, in.CoverAsset, metadata, &in.Source, in.GalleryAssets)
	return SiteImportResult{cardID, name, duplicate}, err
}

// Match gallery resaves by their upstream source even when the working card has local edits.
func findSiteGalleryCard(ctx context.Context, tx *sql.Tx, source SiteSource) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `
		SELECT c.id FROM cards c
		LEFT JOIN card_metadata m ON m.card_id = c.id
		WHERE (json_extract(m.document, '$.importSource') = 'url' AND json_extract(m.document, '$.importSourceUrl') = ?)
		OR EXISTS (
			SELECT 1 FROM imports i WHERE i.card_id = c.id AND i.kind = 'card'
			  AND json_extract(i.source, '$.site') = ?
			  AND (json_extract(i.source, '$.url') = ? OR (? <> '' AND json_extract(i.source, '$.remote_id') = ?))
		)
		ORDER BY c.created_at, c.id LIMIT 1
	`, source.URL, source.Site, source.URL, source.RemoteID, source.RemoteID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (s *Store) RemoveGalleryImages(ctx context.Context, cardID string, assets []string) ([]string, error) {
	if len(assets) == 0 {
		return nil, fmt.Errorf("%w: select at least one gallery image", ErrInvalid)
	}
	for _, digest := range assets {
		if _, err := hex.DecodeString(digest); len(digest) != 64 || err != nil || digest != strings.ToLower(digest) {
			return nil, fmt.Errorf("%w: expected a gallery asset SHA-256", ErrInvalid)
		}
	}
	encoded, err := json.Marshal(assets)
	if err != nil {
		return nil, err
	}
	var remaining []string
	err = s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM card_gallery WHERE card_id = ? AND asset IN (SELECT value FROM json_each(?))", cardID, string(encoded)); err != nil {
			return err
		}
		var gallery string
		if err := tx.QueryRowContext(ctx, `
			SELECT (SELECT json_group_array(asset ORDER BY position) FROM card_gallery WHERE card_id = c.id)
			FROM cards c WHERE c.id = ?
		`, cardID).Scan(&gallery); err != nil {
			return missing(err, "card")
		}
		return json.Unmarshal([]byte(gallery), &remaining)
	})
	return remaining, err
}

func addGalleryAssets(ctx context.Context, tx *sql.Tx, cardID string, assets []string) error {
	for _, asset := range assets {
		var mediaType string
		err := tx.QueryRowContext(ctx, "SELECT media_type FROM assets WHERE sha256 = ?", asset).Scan(&mediaType)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && mediaType != "image/png") {
			return fmt.Errorf("%w: gallery assets must be uploaded images", ErrInvalid)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO card_gallery (card_id, asset) VALUES (?, ?) ON CONFLICT (card_id, asset) DO NOTHING", cardID, asset); err != nil {
			return err
		}
	}
	return nil
}

// The working-content projection follows Ardia's site duplicate check. Sort tags
// and lore entries so order, card version wrappers, and artwork do not affect it.
func siteCardKey(doc, book json.RawMessage) string {
	fields, _, _ := cardFields(doc)
	name := func(key, legacy string) string {
		if value, ok := fields[key]; ok {
			return text(value)
		}
		return text(fields[legacy])
	}
	list := func(raw json.RawMessage, lower bool) []string {
		var values []string
		_ = json.Unmarshal(raw, &values)
		out := make([]string, 0, len(values))
		for _, value := range values {
			value = strings.TrimSpace(value)
			if lower {
				value = strings.ToLower(value)
			}
			if value != "" {
				out = append(out, value)
			}
		}
		slices.Sort(out)
		return out
	}
	values := []string{name("name", "char_name"), name("description", "char_persona"),
		name("scenario", "world_scenario"), name("first_mes", "char_greeting"), name("mes_example", "example_dialogue")}
	for _, key := range []string{"personality", "creator_notes", "system_prompt", "post_history_instructions", "creator", "character_version"} {
		values = append(values, text(fields[key]))
	}
	parts, _ := object(book)
	var entries []map[string]json.RawMessage
	if json.Unmarshal(parts["entries"], &entries) != nil {
		var indexed map[string]map[string]json.RawMessage
		_ = json.Unmarshal(parts["entries"], &indexed)
		for _, entry := range indexed {
			entries = append(entries, entry)
		}
	}
	lore := make([]string, 0, len(entries))
	for _, entry := range entries {
		keys := entry["keys"]
		if keys == nil {
			keys = entry["key"]
		}
		data, _ := json.Marshal([3]any{text(entry["name"]), list(keys, true), text(entry["content"])})
		lore = append(lore, string(data))
	}
	slices.Sort(lore)
	key, _ := json.Marshal([3][]string{values, list(fields["tags"], false), lore})
	return string(key)
}

func findSiteDuplicate(ctx context.Context, tx *sql.Tx, title string, doc, book json.RawMessage) (string, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT c.id, d.document, r.document FROM cards c
		JOIN card_documents d ON d.card_id = c.id
		LEFT JOIN card_lorebooks l ON l.card_id = c.id
		LEFT JOIN lorebook_revisions r ON r.lorebook_id = l.lorebook_id AND r.revision = COALESCE(l.pinned_revision,
			(SELECT MAX(revision) FROM lorebook_revisions WHERE lorebook_id = l.lorebook_id))
		WHERE c.title = ? ORDER BY c.id`, title)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	key := siteCardKey(doc, book)
	for rows.Next() {
		var id, document string
		var lore sql.NullString
		if err := rows.Scan(&id, &document, &lore); err != nil {
			return "", err
		}
		if key == siteCardKey(json.RawMessage(document), json.RawMessage(lore.String)) {
			return id, nil
		}
	}
	return "", rows.Err()
}

func findOriginalImport(ctx context.Context, tx *sql.Tx, asset string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT card_id FROM imports WHERE asset = ? AND kind = 'card' AND card_id IS NOT NULL
		ORDER BY imported_at DESC, id LIMIT 1`, asset).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}
