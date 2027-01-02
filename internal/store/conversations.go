package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Conversation is a private, explicitly imported conversation. IDs are assigned by the store.
type Conversation struct {
	ID        string                `json:"id"`
	Source    string                `json:"source"`
	SourceRef string                `json:"source_ref"`
	Messages  []ConversationMessage `json:"messages"`
}

type ConversationMessage struct {
	ID        string                 `json:"id"`
	Speaker   string                 `json:"speaker"`
	Revisions []ConversationRevision `json:"revisions"`
}

type ConversationRevision struct {
	ID   string `json:"id"`
	Text string `json:"text"`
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
	if c.ID != "" || strings.TrimSpace(c.Source) == "" || !utf8.ValidString(c.Source) || !utf8.ValidString(c.SourceRef) || c.Messages == nil {
		return Conversation{}, fmt.Errorf("%w: invalid conversation", ErrInvalid)
	}
	for _, m := range c.Messages {
		if m.ID != "" || !utf8.ValidString(m.Speaker) || m.Revisions == nil || len(m.Revisions) == 0 {
			return Conversation{}, fmt.Errorf("%w: invalid conversation message", ErrInvalid)
		}
		for _, revision := range m.Revisions {
			if revision.ID != "" || !utf8.ValidString(revision.Text) {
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
	_, err = s.db.ExecContext(ctx, "INSERT INTO conversations (id, document) VALUES (?, ?)", c.ID, string(raw))
	if err != nil {
		return Conversation{}, err
	}
	return c, nil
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
