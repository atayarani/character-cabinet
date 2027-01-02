package libraryclient

import (
	"context"
	"net/http"

	"github.com/atayarani/character-cabinet/internal/store"
)

func (c *Client) ListConversations(ctx context.Context) ([]store.ConversationSummary, error) {
	var conversations []store.ConversationSummary
	err := c.json(ctx, http.MethodGet, "/conversations", nil, &conversations)
	return conversations, err
}

func (c *Client) GetConversation(ctx context.Context, id string) (store.Conversation, error) {
	var conversation store.Conversation
	path, err := itemPath("/conversations", id)
	if err == nil {
		err = c.json(ctx, http.MethodGet, path, nil, &conversation)
	}
	return conversation, err
}

func (c *Client) SaveConversation(ctx context.Context, conversation store.Conversation) (store.Conversation, error) {
	var saved store.Conversation
	err := c.json(ctx, http.MethodPost, "/conversations", conversation, &saved)
	return saved, err
}

func (c *Client) RelinkConversation(ctx context.Context, id string, cardID *string) error {
	path, err := itemPath("/conversations", id)
	if err != nil {
		return err
	}
	return c.json(ctx, http.MethodPatch, path, struct {
		CardID *string `json:"card_id"`
	}{cardID}, nil)
}

func (c *Client) DeleteConversation(ctx context.Context, id string) error {
	path, err := itemPath("/conversations", id)
	if err != nil {
		return err
	}
	return c.json(ctx, http.MethodDelete, path, nil, nil)
}
