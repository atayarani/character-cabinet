package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// ArdiaCardCopy is an exact working-card snapshot, not a fresh site import.
// Metadata includes private legacy fields and is kept out of card documents.
type ArdiaCardCopy struct {
	Document   json.RawMessage `json:"document"`
	CoverAsset *string         `json:"cover_asset"`
	ImportedAt int64           `json:"imported_at"`
	UpdatedAt  int64           `json:"updated_at"`
	Metadata   json.RawMessage `json:"metadata"`
}

type ArdiaCopyResult struct {
	CardID     string  `json:"card_id"`
	Status     string  `json:"status"`
	CoverAsset *string `json:"cover_asset"`
}

type ArdiaReceipt struct {
	SourceID string          `json:"source_id"`
	CardID   *string         `json:"card_id"`
	Metadata json.RawMessage `json:"metadata"`
	CopiedAt int64           `json:"copied_at"`
}

var ardiaCardID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (s *Store) CopyArdiaCard(ctx context.Context, sourceID string, copy ArdiaCardCopy) (ArdiaCopyResult, error) {
	if !ardiaCardID.MatchString(sourceID) || copy.ImportedAt <= 0 || copy.UpdatedAt <= 0 {
		return ArdiaCopyResult{}, fmt.Errorf("%w: expected an Ardia card ID and positive timestamps", ErrInvalid)
	}
	doc, title, book, err := cardParts(copy.Document)
	if err != nil {
		return ArdiaCopyResult{}, err
	}
	metadata, err := object(copy.Metadata)
	if err != nil {
		return ArdiaCopyResult{}, err
	}
	copy.Metadata, err = json.Marshal(metadata)
	if err != nil {
		return ArdiaCopyResult{}, err
	}
	payload, err := json.Marshal(copy)
	if err != nil {
		return ArdiaCopyResult{}, err
	}
	sum := sha256.Sum256(payload)
	fingerprint := hex.EncodeToString(sum[:])
	result := ArdiaCopyResult{CardID: sourceID, Status: "copied", CoverAsset: copy.CoverAsset}
	err = s.write(ctx, func(tx *sql.Tx) error {
		var previous string
		var destination *string
		err := tx.QueryRowContext(ctx, "SELECT payload_sha256, card_id FROM ardia_copies WHERE source_id = ?", sourceID).
			Scan(&previous, &destination)
		if err == nil {
			if destination == nil || previous != fingerprint {
				return fmt.Errorf("%w: this source card was already copied with different data or was deleted in the app", ErrConflict)
			}
			result.CardID = *destination
			result.Status = "already_copied"
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM cards WHERE id = ?)", sourceID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return fmt.Errorf("%w: a card with this ID already exists in the app", ErrConflict)
		}
		if err := coverExists(ctx, tx, copy.CoverAsset); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO cards VALUES (?, ?, ?, ?, ?)",
			sourceID, title, copy.CoverAsset, copy.ImportedAt, copy.UpdatedAt); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO card_documents VALUES (?, ?)", sourceID, string(doc)); err != nil {
			return err
		}
		if book != nil {
			lorebook, err := newLorebook(ctx, tx, book)
			if err != nil {
				return err
			}
			if err := recordLorebookOrigin(ctx, tx, lorebook.ID, sourceID, "inferred"); err != nil {
				return err
			}
			if err := setBookLink(ctx, tx, sourceID, &BookLink{ID: lorebook.ID, PinnedRevision: &lorebook.Revision}); err != nil {
				return err
			}
		}
		if err := setCardMetadata(ctx, tx, sourceID, copy.Metadata); err != nil {
			return err
		}
		if err := relinkCardRating(ctx, tx, sourceID, ratingKeys(doc, book, nil, nil, copy.Metadata)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO ardia_copies VALUES (?, ?, ?, ?, ?)",
			sourceID, sourceID, fingerprint, string(copy.Metadata), now())
		return err
	})
	return result, err
}

func (s *Store) GetArdiaReceipt(ctx context.Context, sourceID string) (ArdiaReceipt, error) {
	var receipt ArdiaReceipt
	var metadata string
	err := s.db.QueryRowContext(ctx, `
		SELECT source_id, card_id, metadata, copied_at FROM ardia_copies WHERE source_id = ?
	`, sourceID).Scan(&receipt.SourceID, &receipt.CardID, &metadata, &receipt.CopiedAt)
	receipt.Metadata = json.RawMessage(metadata)
	return receipt, missing(err, "Ardia copy receipt")
}

func (s *Store) GetArdiaReceiptByCard(ctx context.Context, cardID string) (ArdiaReceipt, error) {
	var receipt ArdiaReceipt
	var metadata string
	err := s.db.QueryRowContext(ctx, `
		SELECT source_id, card_id, metadata, copied_at FROM ardia_copies WHERE card_id = ?
	`, cardID).Scan(&receipt.SourceID, &receipt.CardID, &metadata, &receipt.CopiedAt)
	receipt.Metadata = json.RawMessage(metadata)
	return receipt, missing(err, "Ardia copy receipt")
}
