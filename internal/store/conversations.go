package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Conversation is a private, explicitly imported conversation. IDs are assigned by the store.
type Conversation struct {
	ID        string                `json:"id"`
	Title     string                `json:"title,omitempty"`
	CardID    *string               `json:"card_id"`
	Source    string                `json:"source"`
	SourceRef string                `json:"source_ref"`
	Metadata  json.RawMessage       `json:"metadata,omitempty"`
	Messages  []ConversationMessage `json:"messages"`
}

type ConversationMessage struct {
	ID        string                 `json:"id"`
	Speaker   string                 `json:"speaker"`
	Timestamp string                 `json:"timestamp,omitempty"`
	Selected  *int                   `json:"selected,omitempty"`
	Metadata  json.RawMessage        `json:"metadata,omitempty"`
	Revisions []ConversationRevision `json:"revisions"`
}

type ConversationRevision struct {
	ID        string          `json:"id"`
	Text      string          `json:"text"`
	Timestamp string          `json:"timestamp,omitempty"`
	Metadata  json.RawMessage `json:"metadata,omitempty"`
}

type ConversationSummary struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	CardID       *string  `json:"card_id"`
	Source       string   `json:"source,omitempty"`
	MessageCount int      `json:"message_count"`
	LastActivity string   `json:"last_activity,omitempty"`
	Models       []string `json:"models,omitempty"`
}

func conversationModel(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var obj struct {
		Model string `json:"model"`
		Extra struct {
			Model string `json:"model"`
		} `json:"extra"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	if model := strings.TrimSpace(obj.Extra.Model); model != "" {
		return model
	}
	return strings.TrimSpace(obj.Model)
}

func conversationSummary(c Conversation) ConversationSummary {
	summary := ConversationSummary{
		ID:           c.ID,
		Title:        c.Title,
		CardID:       c.CardID,
		Source:       c.Source,
		MessageCount: len(c.Messages),
	}
	for i := len(c.Messages) - 1; i >= 0 && summary.LastActivity == ""; i-- {
		m := c.Messages[i]
		if m.Timestamp != "" {
			summary.LastActivity = m.Timestamp
			break
		}
		if m.Selected != nil && *m.Selected >= 0 && *m.Selected < len(m.Revisions) && m.Revisions[*m.Selected].Timestamp != "" {
			summary.LastActivity = m.Revisions[*m.Selected].Timestamp
			break
		}
		for j := len(m.Revisions) - 1; j >= 0; j-- {
			if m.Revisions[j].Timestamp != "" {
				summary.LastActivity = m.Revisions[j].Timestamp
				break
			}
		}
	}
	seen := map[string]bool{}
	addModel := func(raw json.RawMessage) {
		if model := conversationModel(raw); model != "" && !seen[model] {
			seen[model] = true
			summary.Models = append(summary.Models, model)
		}
	}
	for _, m := range c.Messages {
		addModel(m.Metadata)
		for _, r := range m.Revisions {
			addModel(r.Metadata)
		}
	}
	return summary
}

func validConversationMetadata(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	trimmed := bytes.TrimSpace(raw)
	return utf8.Valid(raw) && len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(raw)
}

func validateConversationCard(ctx context.Context, tx *sql.Tx, cardID *string) error {
	if cardID == nil {
		return nil
	}
	var exists int
	if err := tx.QueryRowContext(ctx, "SELECT 1 FROM cards WHERE id = ?", *cardID).Scan(&exists); err != nil {
		return missing(err, "card")
	}
	return nil
}

func conversationID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// SaveConversation creates an archive record. It never overwrites an existing conversation.
func (s *Store) SaveConversation(ctx context.Context, c Conversation) (Conversation, error) {
	if s.readOnly {
		return Conversation{}, fmt.Errorf("%w: library is read-only", ErrConflict)
	}
	if c.ID != "" || strings.TrimSpace(c.Source) == "" || !utf8.ValidString(c.Source) || !utf8.ValidString(c.SourceRef) || !utf8.ValidString(c.Title) || !validConversationMetadata(c.Metadata) || c.Messages == nil {
		return Conversation{}, fmt.Errorf("%w: invalid conversation", ErrInvalid)
	}
	for _, m := range c.Messages {
		if m.ID != "" || !utf8.ValidString(m.Speaker) || !utf8.ValidString(m.Timestamp) || !validConversationMetadata(m.Metadata) || m.Revisions == nil || len(m.Revisions) == 0 || (m.Selected != nil && (*m.Selected < 0 || *m.Selected >= len(m.Revisions))) {
			return Conversation{}, fmt.Errorf("%w: invalid conversation message", ErrInvalid)
		}
		for _, revision := range m.Revisions {
			if revision.ID != "" || !utf8.ValidString(revision.Text) || !utf8.ValidString(revision.Timestamp) || !validConversationMetadata(revision.Metadata) {
				return Conversation{}, fmt.Errorf("%w: invalid conversation revision", ErrInvalid)
			}
		}
	}
	// Check the size before assigning IDs or writing any data.
	raw, err := json.Marshal(c)
	if err != nil {
		return Conversation{}, fmt.Errorf("%w: invalid conversation", ErrInvalid)
	}
	if len(raw) > MaxDocument {
		return Conversation{}, ErrTooLarge
	}
	// Copy slices so assigning IDs never mutates the caller's data.
	c.Messages = append([]ConversationMessage{}, c.Messages...)
	if c.ID, err = conversationID(); err != nil {
		return Conversation{}, err
	}
	for i := range c.Messages {
		c.Messages[i].Revisions = append([]ConversationRevision{}, c.Messages[i].Revisions...)
		if c.Messages[i].ID, err = conversationID(); err != nil {
			return Conversation{}, err
		}
		for j := range c.Messages[i].Revisions {
			if c.Messages[i].Revisions[j].ID, err = conversationID(); err != nil {
				return Conversation{}, err
			}
		}
	}
	raw, err = json.Marshal(c)
	if err != nil {
		return Conversation{}, err
	}
	if len(raw) > MaxDocument {
		return Conversation{}, ErrTooLarge
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Conversation{}, err
	}
	defer tx.Rollback()
	if err := validateConversationCard(ctx, tx, c.CardID); err != nil {
		return Conversation{}, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO conversations (id, document) VALUES (?, ?)", c.ID, string(raw))
	if err != nil {
		return Conversation{}, err
	}
	if err := tx.Commit(); err != nil {
		return Conversation{}, err
	}
	return c, nil
}

func (s *Store) ListConversations(ctx context.Context) ([]ConversationSummary, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT document FROM conversations ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	summaries := []ConversationSummary{}
	for rows.Next() {
		var raw string
		var c Conversation
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return nil, fmt.Errorf("invalid archived conversation")
		}
		summaries = append(summaries, conversationSummary(c))
	}
	return summaries, rows.Err()
}

func (s *Store) RelinkConversation(ctx context.Context, id string, cardID *string) error {
	if s.readOnly {
		return fmt.Errorf("%w: library is read-only", ErrConflict)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err := tx.QueryRowContext(ctx, "SELECT document FROM conversations WHERE id = ?", id).Scan(&raw); err != nil {
		return missing(err, "conversation")
	}
	if err := validateConversationCard(ctx, tx, cardID); err != nil {
		return err
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &document); err != nil || document == nil {
		return fmt.Errorf("invalid archived conversation")
	}
	document["card_id"], err = json.Marshal(cardID)
	if err != nil {
		return err
	}
	updated, err := json.Marshal(document)
	if err != nil {
		return err
	}
	if len(updated) > MaxDocument {
		return ErrTooLarge
	}
	if _, err := tx.ExecContext(ctx, "UPDATE conversations SET document = ? WHERE id = ?", string(updated), id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetConversation(ctx context.Context, conversationID string) (Conversation, error) {
	var raw string
	if err := s.db.QueryRowContext(ctx, "SELECT document FROM conversations WHERE id = ?", conversationID).Scan(&raw); err != nil {
		return Conversation{}, missing(err, "conversation")
	}
	var c Conversation
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return Conversation{}, fmt.Errorf("invalid archived conversation")
	}
	return c, nil
}

func (s *Store) DeleteConversation(ctx context.Context, conversationID string) error {
	if s.readOnly {
		return fmt.Errorf("%w: library is read-only", ErrConflict)
	}
	result, err := s.db.ExecContext(ctx, "DELETE FROM conversations WHERE id = ?", conversationID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("%w: conversation", ErrNotFound)
	}
	return nil
}
