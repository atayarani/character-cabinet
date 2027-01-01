package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

type ImportRequest struct {
	Kind          string          `json:"kind"`
	Asset         string          `json:"asset"`
	CardID        *string         `json:"card_id"`
	Source        json.RawMessage `json:"source"`
	Metadata      json.RawMessage `json:"metadata,omitempty"`
	Document      json.RawMessage `json:"document,omitempty"`
	siteFallback  json.RawMessage
	galleryAssets []string
}

type ImageLorebook struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Relation string `json:"relation"`
}

type Import struct {
	ID string `json:"id"`
	ImportRequest
	LorebookID       *string         `json:"lorebook_id"`
	LorebookRevision *int64          `json:"lorebook_revision"`
	ImportedAt       int64           `json:"imported_at"`
	ImageLorebooks   []ImageLorebook `json:"image_lorebooks,omitempty"`
	duplicate        bool
	saved            SiteImportResult
}

func (s *Store) Import(ctx context.Context, request ImportRequest) (Import, error) {
	return s.importAsset(ctx, request, nil)
}

func (s *Store) importAsset(ctx context.Context, request ImportRequest, site *SiteSource) (Import, error) {
	if request.Kind != "card" && request.Kind != "image" && request.Kind != "lorebook" {
		return Import{}, fmt.Errorf("%w: kind must be card, image or lorebook", ErrInvalid)
	}
	if request.CardID != nil && request.Kind != "card" {
		return Import{}, fmt.Errorf("%w: only a card import can be added to a card's history", ErrInvalid)
	}
	if (request.Metadata != nil || request.Document != nil) && (request.Kind != "card" || request.CardID != nil) {
		return Import{}, fmt.Errorf("%w: metadata and document require a new card import", ErrInvalid)
	}
	if request.Source == nil {
		request.Source = json.RawMessage("{}")
	}
	source, err := object(request.Source)
	if err != nil {
		return Import{}, err
	}
	request.Source, err = json.Marshal(source)
	if err != nil {
		return Import{}, err
	}
	asset, err := s.GetAsset(ctx, request.Asset)
	if err != nil {
		return Import{}, err
	}
	image := asset.MediaType == "image/png"
	if request.Document != nil && !image {
		return Import{}, fmt.Errorf("%w: a working document override requires PNG/APNG", ErrInvalid)
	}
	if (request.Kind == "image" && !image) || (request.Kind == "lorebook" && image) {
		return Import{}, fmt.Errorf("%w: image imports require PNG/APNG and standalone lorebook imports require JSON", ErrUnsupported)
	}
	f, err := s.OpenAsset(asset)
	if err != nil {
		return Import{}, err
	}
	defer f.Close()
	var doc, book json.RawMessage
	var title string
	var embedded bool
	if image {
		doc, err = pngDocument(f, true)
	} else {
		doc, err = io.ReadAll(io.LimitReader(f, MaxDocument+1))
	}
	if err != nil {
		return Import{}, err
	}
	switch request.Kind {
	case "card":
		if request.siteFallback != nil {
			request.Document, err = sitePNGDocument(site.Site, doc, request.siteFallback)
			if err != nil {
				return Import{}, err
			}
		}
		if doc == nil && request.Document == nil {
			return Import{}, fmt.Errorf("%w: no character card metadata in the image", ErrInvalid)
		}
		if doc != nil {
			doc, title, book, err = cardParts(doc)
			if err != nil {
				return Import{}, err
			}
			embedded = image && book != nil
		}
		if request.Document != nil {
			var workingBook json.RawMessage
			doc, title, workingBook, err = cardParts(request.Document)
			if err != nil {
				return Import{}, err
			}
			if !embedded {
				book = workingBook
			}
		}
	case "lorebook":
		book = doc
	case "image":
		if doc != nil {
			if fields, _, err := cardFields(doc); err == nil {
				book = fields["character_book"]
				if string(book) == "null" {
					book = nil
				}
				embedded = book != nil
			}
		}
	}

	i := Import{ID: id(), ImportRequest: request, ImportedAt: now()}
	i.Metadata = nil
	i.Document = nil
	i.siteFallback = nil
	i.galleryAssets = nil
	isNewCard := i.Kind == "card" && i.CardID == nil
	var save siteSave
	var contentHash string
	if isNewCard && site != nil {
		save = siteSave{source: *site, snapshot: cardSnapshot{document: doc, book: book}, asset: i.Asset, gallery: request.galleryAssets}
		if image {
			save.snapshot.cover = &i.Asset
			if save.snapshot.artwork, err = artworkHash(s.assetsDir, &i.Asset); err != nil {
				return Import{}, err
			}
		}
		if contentHash, err = save.snapshot.hash(); err != nil {
			return Import{}, err
		}
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		// Web saves are idempotent. Local imports still create separate books.
		if site != nil && i.Kind == "lorebook" {
			previous, err := readImport(tx.QueryRowContext(ctx, "SELECT "+importColumns+
				" FROM imports WHERE kind = 'lorebook' AND asset = ? LIMIT 1", i.Asset))
			if err == nil {
				i = previous
				i.duplicate = true
				return nil
			}
			if !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		if isNewCard {
			if site != nil {
				match, err := findSiteCard(ctx, tx, *site, contentHash)
				bySource := match != ""
				if err == nil && match == "" && request.Document == nil {
					match, err = findOriginalImport(ctx, tx, i.Asset)
				}
				if err == nil && match == "" {
					match, err = findSiteDuplicate(ctx, tx, title, doc, book)
				}
				if err != nil {
					return err
				}
				if match != "" {
					i.CardID = &match
					save.receipt = func(c cardSnapshot) error {
						i.LorebookID, i.LorebookRevision = c.bookID, c.bookRevision
						return insertReceipt(ctx, tx, &i, image, embedded)
					}
					i.saved, err = s.recordSiteSave(ctx, tx, match, bySource, save)
					return err
				}
			}
			var cover *string
			if image {
				cover = &i.Asset
			}
			cardID, err := insertCard(ctx, tx, doc, title, cover)
			if err != nil {
				return err
			}
			i.CardID = &cardID
			if _, err := addGalleryAssets(ctx, tx, cardID, request.galleryAssets); err != nil {
				return err
			}
			if err := setCardMetadata(ctx, tx, cardID, request.Metadata); err != nil {
				return err
			}
			if err := relinkCardRating(ctx, tx, cardID, ratingKeys(doc, book, []string{i.Asset}, []json.RawMessage{i.Source}, request.Metadata)); err != nil {
				return err
			}
		} else if i.CardID != nil {
			var exists int
			if err := tx.QueryRowContext(ctx, "SELECT 1 FROM cards WHERE id = ?", *i.CardID).Scan(&exists); err != nil {
				return missing(err, "card")
			}
		}
		if book != nil {
			l, err := newLorebook(ctx, tx, book)
			if err != nil {
				return err
			}
			i.LorebookID, i.LorebookRevision = &l.ID, &l.Revision
			if i.Kind == "card" && i.CardID != nil {
				if err := recordLorebookOrigin(ctx, tx, l.ID, *i.CardID, "imported"); err != nil {
					return err
				}
			}
		}
		if err := insertReceipt(ctx, tx, &i, image, embedded); err != nil {
			return err
		}
		if isNewCard && site != nil {
			save.snapshot.bookID, save.snapshot.bookRevision = i.LorebookID, i.LorebookRevision
			version, err := s.recordFirstVersion(ctx, tx, *i.CardID, save)
			if err != nil {
				return err
			}
			i.saved = SiteImportResult{CardID: *i.CardID, CardName: title, Result: SiteResultCreated, Version: version}
		}
		if isNewCard && i.LorebookID != nil {
			return setBookLink(ctx, tx, *i.CardID, &BookLink{ID: *i.LorebookID, PinnedRevision: i.LorebookRevision})
		}
		return nil
	})
	return i, err
}

func insertReceipt(ctx context.Context, tx *sql.Tx, i *Import, image, embedded bool) error {
	if _, err := tx.ExecContext(ctx, "INSERT INTO imports VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		i.ID, i.Kind, i.Asset, i.CardID, i.LorebookID, i.LorebookRevision, string(i.Source), i.ImportedAt); err != nil {
		return err
	}
	if !image || i.LorebookID == nil {
		return nil
	}
	relation := "attached"
	if embedded {
		relation = "embedded"
	}
	rel := ImageLorebook{*i.LorebookID, *i.LorebookRevision, relation}
	i.ImageLorebooks = []ImageLorebook{rel}
	_, err := tx.ExecContext(ctx, "INSERT INTO image_lorebooks VALUES (?, ?, ?, ?)", i.ID, rel.ID, rel.Revision, rel.Relation)
	return err
}

const importColumns = "id, kind, asset, card_id, lorebook_id, lorebook_revision, source, imported_at"

func readImport(scanner interface{ Scan(...any) error }) (Import, error) {
	var i Import
	var source string
	err := scanner.Scan(&i.ID, &i.Kind, &i.Asset, &i.CardID, &i.LorebookID, &i.LorebookRevision, &source, &i.ImportedAt)
	i.Source = json.RawMessage(source)
	return i, missing(err, "import")
}

func (s *Store) ListImports(ctx context.Context, cardID string, limit, offset int) ([]Import, error) {
	if err := page(limit, offset); err != nil {
		return nil, err
	}
	query := "SELECT " + importColumns + " FROM imports"
	var args []any
	if cardID != "" {
		query += " WHERE card_id = ?"
		args = append(args, cardID)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY imported_at DESC, id LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Import{}
	for rows.Next() {
		i, err := readImport(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, i)
	}
	return result, rows.Err()
}

func (s *Store) GetImport(ctx context.Context, importID string) (Import, error) {
	result, err := readImport(s.db.QueryRowContext(ctx, "SELECT "+importColumns+" FROM imports WHERE id = ?", importID))
	if err != nil {
		return Import{}, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT lorebook_id, revision, relation FROM image_lorebooks
		WHERE import_id = ? ORDER BY relation, lorebook_id, revision
	`, importID)
	if err != nil {
		return Import{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var link ImageLorebook
		if err := rows.Scan(&link.ID, &link.Revision, &link.Relation); err != nil {
			return Import{}, err
		}
		result.ImageLorebooks = append(result.ImageLorebooks, link)
	}
	return result, rows.Err()
}

func (s *Store) AttachLorebook(ctx context.Context, importID string, l BookLink) (ImageLorebook, error) {
	var link ImageLorebook
	err := s.write(ctx, func(tx *sql.Tx) error {
		var mediaType string
		if err := tx.QueryRowContext(ctx, `
			SELECT a.media_type FROM imports i JOIN assets a ON a.sha256 = i.asset WHERE i.id = ?
		`, importID).Scan(&mediaType); err != nil {
			return missing(err, "import")
		}
		if mediaType != "image/png" {
			return fmt.Errorf("%w: attachments require a PNG/APNG import", ErrInvalid)
		}
		rev, err := bookRevision(ctx, tx, l.ID, l.PinnedRevision)
		if err != nil {
			return err
		}
		link = ImageLorebook{l.ID, rev, "attached"}
		_, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO image_lorebooks VALUES (?, ?, ?, ?)",
			importID, link.ID, link.Revision, link.Relation)
		return err
	})
	return link, err
}
