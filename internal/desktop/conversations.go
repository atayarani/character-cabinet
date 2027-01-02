package desktop

import (
	"context"

	"github.com/atayarani/character-cabinet/internal/store"
)

func (l *Library) SupportsConversations() bool {
	return l.c().SupportsConversations()
}

// PreviewConversationText parses a draft without changing the archive.
func (l *Library) PreviewConversationText(text string) (store.Conversation, error) {
	return ParseConversation([]byte(text))
}

func (l *Library) ListConversations(ctx context.Context) ([]store.ConversationSummary, error) {
	return l.c().ListConversations(ctx)
}

func (l *Library) GetConversation(ctx context.Context, id string) (store.Conversation, error) {
	return l.c().GetConversation(ctx, id)
}

func (l *Library) SaveConversation(ctx context.Context, conversation store.Conversation) (store.Conversation, error) {
	return l.c().SaveConversation(ctx, conversation)
}

func (l *Library) RelinkConversation(ctx context.Context, id, cardID string) error {
	if cardID == "" {
		return l.c().RelinkConversation(ctx, id, nil)
	}
	return l.c().RelinkConversation(ctx, id, &cardID)
}

func (l *Library) DeleteConversation(ctx context.Context, id string) error {
	return l.c().DeleteConversation(ctx, id)
}
