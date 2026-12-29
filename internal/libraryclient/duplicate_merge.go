package libraryclient

import (
	"context"
	"errors"
	"net/http"

	"github.com/atayarani/character-cabinet/internal/store"
)

type duplicateMergeRequest struct {
	SurvivorID string `json:"survivor_id"`
	OtherID    string `json:"other_id"`
	CoverAsset string `json:"cover_asset"`
	StateToken string `json:"state_token,omitempty"`
}

func (c *Client) PreviewDuplicateMerge(ctx context.Context, survivorID, otherID, coverAsset string) (store.DuplicateMergePreview, error) {
	return c.duplicateMergeRequest(ctx, "/duplicate-cards/preview", duplicateMergeRequest{SurvivorID: survivorID, OtherID: otherID, CoverAsset: coverAsset})
}

func (c *Client) MergeDuplicateCards(ctx context.Context, survivorID, otherID, coverAsset, stateToken string) (store.DuplicateMergePreview, error) {
	return c.duplicateMergeRequest(ctx, "/duplicate-cards/merge", duplicateMergeRequest{SurvivorID: survivorID, OtherID: otherID, CoverAsset: coverAsset, StateToken: stateToken})
}

func (c *Client) duplicateMergeRequest(ctx context.Context, path string, request duplicateMergeRequest) (store.DuplicateMergePreview, error) {
	var result store.DuplicateMergePreview
	if !c.SupportsDuplicateMerge() {
		return result, errors.New("This companion does not support duplicate merges. Restart the companion with the current build.")
	}
	err := c.json(ctx, http.MethodPost, path, request, &result)
	return result, err
}
