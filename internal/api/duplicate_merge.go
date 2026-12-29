package api

import "net/http"

type duplicateMergeRequest struct {
	SurvivorID string `json:"survivor_id"`
	OtherID    string `json:"other_id"`
	CoverAsset string `json:"cover_asset"`
	StateToken string `json:"state_token,omitempty"`
}

func (s server) previewDuplicateMerge(w http.ResponseWriter, r *http.Request) {
	input, err := decode[duplicateMergeRequest](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	result, err := s.store.PreviewDuplicateMerge(r.Context(), input.SurvivorID, input.OtherID, input.CoverAsset)
	reply(w, http.StatusOK, result, err)
}

func (s server) mergeDuplicateCards(w http.ResponseWriter, r *http.Request) {
	input, err := decode[duplicateMergeRequest](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	result, err := s.store.MergeDuplicates(r.Context(), input.SurvivorID, input.OtherID, input.CoverAsset, input.StateToken)
	reply(w, http.StatusOK, result, err)
}
