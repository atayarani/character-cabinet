package store

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
)

type SiteDocumentImport struct {
	Kind   string     `json:"kind"`
	Source SiteSource `json:"source"`
	Asset  string     `json:"asset"`
}

type SiteDocumentResult struct {
	ID        string `json:"id"`
	Duplicate bool   `json:"duplicate"`
}

type PresetSummary struct {
	ID      string          `json:"id"`
	Title   string          `json:"title"`
	Source  json.RawMessage `json:"source"`
	SavedAt int64           `json:"saved_at"`
}

// ImportSiteDocument records a browser download. The source URL is never fetched.
func (s *Store) ImportSiteDocument(ctx context.Context, in SiteDocumentImport) (SiteDocumentResult, error) {
	var result SiteDocumentResult
	u, err := url.Parse(in.Source.URL)
	host := map[string]string{"chub": "chub.ai", "characterhub": "characterhub.org", "botbooru": "botbooru.com"}[in.Source.Site]
	if err != nil || host == "" || u.Scheme != "https" || u.User != nil || strings.TrimPrefix(u.Host, "www.") != host ||
		u.RawQuery != "" || u.Fragment != "" || len(in.Source.URL) > 4096 || len(in.Source.RemoteID) > 128 {
		return result, fmt.Errorf("%w: invalid document source", ErrInvalid)
	}
	prefix := "/" + in.Kind + "s/"
	if in.Source.Site == "botbooru" {
		prefix = "/lorebook/"
	}
	if !strings.HasPrefix(u.Path, prefix) || len(u.Path) == len(prefix) {
		return result, fmt.Errorf("%w: unexpected document path", ErrInvalid)
	}
	source, err := json.Marshal(in.Source)
	if err != nil {
		return result, err
	}
	if in.Kind == "lorebook" {
		i, err := s.importAsset(ctx, ImportRequest{Kind: in.Kind, Asset: in.Asset, Source: source}, &in.Source)
		if err != nil {
			return result, err
		}
		return SiteDocumentResult{ID: *i.LorebookID, Duplicate: i.duplicate}, nil
	}
	if in.Kind != "preset" || in.Source.Site == "botbooru" {
		return result, fmt.Errorf("%w: unsupported site document", ErrInvalid)
	}

	// A preset is an immutable JSON download, not a character or a card link.
	a, err := s.GetAsset(ctx, in.Asset)
	if err != nil {
		return result, err
	}
	if a.MediaType != "application/json" {
		return result, fmt.Errorf("%w: presets require JSON", ErrUnsupported)
	}
	f, err := s.OpenAsset(a)
	if err != nil {
		return result, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxDocument+1))
	if err != nil {
		return result, err
	}
	fields, err := object(raw)
	if err != nil {
		return result, err
	}
	definition, err := object(fields["definition"])
	if err != nil {
		return result, fmt.Errorf("%w: missing preset definition", ErrInvalid)
	}
	if config, err := object(definition["config"]); err != nil || len(config) == 0 {
		return result, fmt.Errorf("%w: expected a preset configuration", ErrInvalid)
	}
	title := label(fields, "Untitled preset", "name", "title")
	insert, err := s.db.ExecContext(ctx, `
		INSERT INTO presets(asset, title, source, saved_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(asset) DO NOTHING`, in.Asset, title, string(source), now())
	if err != nil {
		return result, err
	}
	n, err := insert.RowsAffected()
	return SiteDocumentResult{ID: in.Asset, Duplicate: n == 0}, err
}

func (s *Store) ListPresets(ctx context.Context, limit, offset int) ([]PresetSummary, error) {
	if err := page(limit, offset); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT asset, title, source, saved_at FROM presets ORDER BY saved_at DESC, asset LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	presets := []PresetSummary{}
	for rows.Next() {
		var p PresetSummary
		var source string
		if err := rows.Scan(&p.ID, &p.Title, &source, &p.SavedAt); err != nil {
			return nil, err
		}
		p.Source = json.RawMessage(source)
		presets = append(presets, p)
	}
	return presets, rows.Err()
}
