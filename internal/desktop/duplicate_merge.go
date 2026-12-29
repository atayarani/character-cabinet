package desktop

import (
	"context"

	"github.com/atayarani/character-cabinet/internal/store"
)

func (l *Library) PreviewDuplicateMerge(ctx context.Context, survivorID, otherID, coverAsset string) (store.DuplicateMergePreview, error) {
	return l.client.PreviewDuplicateMerge(ctx, survivorID, otherID, coverAsset)
}

func (l *Library) MergeDuplicateCards(ctx context.Context, survivorID, otherID, coverAsset, stateToken string) (store.DuplicateMergePreview, error) {
	return l.client.MergeDuplicateCards(ctx, survivorID, otherID, coverAsset, stateToken)
}
