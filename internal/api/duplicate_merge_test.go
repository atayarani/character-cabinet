package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/atayarani/character-cabinet/internal/store"
)

func TestDuplicateMergeEndpoints(t *testing.T) {
	h := testAPI(t)
	for _, doc := range []string{
		`{"document":{"name":"Synthetic","tags":["a"]}}`,
		`{"document":{"name":"Synthetic","tags":["a","b"]}}`,
	} {
		if r := request(h, "POST", "/v1/cards", token, "", "application/json", doc); r.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", r.Code, r.Body)
		}
	}
	r := request(h, "GET", "/v1/duplicate-cards", token, "", "", "")
	var groups []store.DuplicateGroup
	if err := json.Unmarshal(r.Body.Bytes(), &groups); err != nil || len(groups) != 1 {
		t.Fatalf("scan: %s %v", r.Body, err)
	}
	ids := groups[0].CardIDs
	input := map[string]string{"survivor_id": ids[0], "other_id": ids[1], "cover_asset": ""}
	payload, _ := json.Marshal(input)
	for _, path := range []string{"/v1/duplicate-cards/preview", "/v1/duplicate-cards/merge"} {
		if r := request(h, "POST", path, "", "", "application/json", string(payload)); r.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s: %d", path, r.Code)
		}
		if r := request(h, "POST", path, token, "https://invalid.example", "application/json", string(payload)); r.Code != http.StatusForbidden {
			t.Fatalf("origin %s: %d", path, r.Code)
		}
	}
	r = request(h, "POST", "/v1/duplicate-cards/preview", token, "", "application/json", string(payload))
	var preview store.DuplicateMergePreview
	if err := json.Unmarshal(r.Body.Bytes(), &preview); r.Code != http.StatusOK || err != nil || preview.StateToken == "" || len(preview.BlockedReasons) != 0 {
		t.Fatalf("preview: %d %s %v", r.Code, r.Body, err)
	}
	input["state_token"] = "stale"
	payload, _ = json.Marshal(input)
	if r := request(h, "POST", "/v1/duplicate-cards/merge", token, "", "application/json", string(payload)); r.Code != http.StatusConflict {
		t.Fatalf("stale: %d %s", r.Code, r.Body)
	}
	input["state_token"] = preview.StateToken
	payload, _ = json.Marshal(input)
	if r := request(h, "POST", "/v1/duplicate-cards/merge", token, "", "application/json", string(payload)); r.Code != http.StatusOK {
		t.Fatalf("merge: %d %s", r.Code, r.Body)
	}
	if r := request(h, "GET", "/v1/cards/"+ids[1], token, "", "", ""); r.Code != http.StatusNotFound {
		t.Fatalf("removed card: %d %s", r.Code, r.Body)
	}
}
