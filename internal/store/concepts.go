package store

import (
	"context"
	"encoding/json"
)

// ConceptSource is an internal snapshot input. It does not include private metadata.
type ConceptSource struct {
	CardSummary
	Document json.RawMessage
}

func (s *Store) ConceptSources(ctx context.Context) ([]ConceptSource, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.title, c.cover_asset, c.created_at, c.updated_at, `+workingTagsSQL+`, COALESCE(cr.rating, ''), d.document
		FROM cards c JOIN card_documents d ON d.card_id = c.id
		LEFT JOIN card_ratings cr ON cr.card_id = c.id ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cards []ConceptSource
	for rows.Next() {
		var card ConceptSource
		var tags []byte
		var doc string
		if err := rows.Scan(&card.ID, &card.Title, &card.CoverAsset, &card.CreatedAt, &card.UpdatedAt, &tags, &card.Rating, &doc); err != nil {
			return nil, err
		}
		card.Tags = cardTags(tags)
		card.Document = json.RawMessage(doc)
		cards = append(cards, card)
	}
	return cards, rows.Err()
}
