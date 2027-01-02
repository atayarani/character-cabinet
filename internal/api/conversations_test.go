package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/store"
)

func TestConversationArchive(t *testing.T) {
	const marker = "private-conversation-marker"
	const archiveToken = "separate-archive-token"
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := NewWithArchiveToken(db, host, origin, token, archiveToken, nil)
	var logs bytes.Buffer
	oldOutput := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(oldOutput)

	body := `{"source":"test","source_ref":"source-1","title":"Archive","metadata":{"character_name":"Mara","chat_metadata":{}},"messages":[{"speaker":"user","timestamp":"time","selected":1,"metadata":{"key":12345678901234567890,"extra":{"model":"model-1"}},"revisions":[{"text":"` + marker + `"},{"text":"second","timestamp":"time","metadata":{"nested":true}}]}]}`
	for _, handler := range []http.Handler{New(db, host, origin, token, nil), NewWithArchiveToken(db, host, origin, token, token, nil)} {
		if health := request(handler, "GET", "/v1/health", token, "", "", ""); health.Code != http.StatusOK || strings.Contains(health.Body.String(), `"conversations"`) {
			t.Fatalf("health advertised unavailable archive: %d %s", health.Code, health.Body)
		}
		if result := request(handler, "POST", "/v1/conversations", token, "", "application/json", body); result.Code != http.StatusUnauthorized {
			t.Fatalf("archive accepted missing or shared credential: %d", result.Code)
		}
	}
	if health := request(h, "GET", "/v1/health", token, "", "", ""); health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"conversations":1`) {
		t.Fatalf("health missing conversations capability: %d %s", health.Code, health.Body)
	}
	if result := request(h, "GET", "/v1/cards", archiveToken, "", "", ""); result.Code != http.StatusUnauthorized {
		t.Fatalf("archive token granted card access: %d", result.Code)
	}
	for _, tc := range []struct{ method, path string }{
		{"POST", "/v1/conversations"}, {"GET", "/v1/conversations"}, {"GET", "/v1/conversations/id"}, {"PATCH", "/v1/conversations/id"}, {"DELETE", "/v1/conversations/id"},
	} {
		if got := request(h, tc.method, tc.path, "", "", "application/json", body); got.Code != http.StatusUnauthorized {
			t.Fatalf("%s without token: %d", tc.method, got.Code)
		}
		if got := request(h, tc.method, tc.path, token, "", "application/json", body); got.Code != http.StatusUnauthorized {
			t.Fatalf("%s with general token: %d", tc.method, got.Code)
		}
		for _, browserOrigin := range []string{origin, "https://example.org", "null"} {
			got := request(h, tc.method, tc.path, archiveToken, browserOrigin, "application/json", body)
			if got.Code != http.StatusForbidden || got.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("%s with Origin: %d %v", tc.method, got.Code, got.Header())
			}
		}
	}
	preflight := request(h, "OPTIONS", "/v1/conversations", "", origin, "", "")
	if preflight.Code != http.StatusForbidden || preflight.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("archive preflight: %d %v", preflight.Code, preflight.Header())
	}
	r := httptest.NewRequest("GET", "http://"+host+"/v1/conversations/id", nil)
	r.Header["Origin"] = []string{""}
	r.Header.Set("Authorization", "Bearer "+archiveToken)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("empty Origin header: %d", w.Code)
	}

	created := request(h, "POST", "/v1/conversations", archiveToken, "", "application/json", body)
	if created.Code != http.StatusCreated {
		t.Fatalf("save: %d %s", created.Code, created.Body)
	}
	var saved store.Conversation
	if err := json.Unmarshal(created.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.ID == "" || len(saved.Messages) != 1 || saved.Messages[0].ID == "" || len(saved.Messages[0].Revisions) != 2 || saved.Messages[0].Revisions[0].ID == "" || saved.Messages[0].Revisions[1].ID == "" {
		t.Fatalf("missing assigned IDs: %+v", saved)
	}
	path := "/v1/conversations/" + saved.ID
	got := request(h, "GET", path, archiveToken, "", "", "")
	var retrieved store.Conversation
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &retrieved) != nil {
		t.Fatalf("get: %d %s", got.Code, got.Body)
	}
	if !reflect.DeepEqual(retrieved, saved) || retrieved.Source != "test" || retrieved.SourceRef != "source-1" || retrieved.Messages[0].Speaker != "user" || retrieved.Messages[0].Revisions[0].Text != marker {
		t.Fatalf("archive changed: %+v", retrieved)
	}
	for _, invalid := range []string{
		`{"id":"chosen","source":"test","source_ref":"source-2","messages":[]}`,
		`{"source":"test","source_ref":"source-2","messages":[{"id":"chosen","speaker":"user","revisions":[{"text":"x"}]}]}`,
		`{"source":"test","source_ref":"source-2","messages":[{"speaker":"user","revisions":[{"id":"chosen","text":"x"}]}]}`,
	} {
		if result := request(h, "POST", "/v1/conversations", archiveToken, "", "application/json", invalid); result.Code != http.StatusBadRequest {
			t.Fatalf("client ID accepted: %d %s", result.Code, result.Body)
		}
	}
	if result := request(h, "POST", "/v1/conversations", archiveToken, "", "application/json", `{"source":"`+strings.Repeat("x", store.MaxDocument+(64<<10))+`"}`); result.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized archive: %d", result.Code)
	}

	card := request(h, "POST", "/v1/cards", token, "", "application/json", `{"document":{"name":"Public"}}`)
	var createdCard struct {
		ID string `json:"id"`
	}
	if card.Code != http.StatusCreated || json.Unmarshal(card.Body.Bytes(), &createdCard) != nil || createdCard.ID == "" {
		t.Fatalf("create card: %d %s", card.Code, card.Body)
	}
	for _, body := range []string{`{}`, `{"card_id":1}`, `{"card_id":{}}`, `{"card_id":"missing"}`, `{"card_id":null,"extra":1}`} {
		result := request(h, "PATCH", path, archiveToken, "", "application/json", body)
		if result.Code != http.StatusBadRequest && !(body == `{"card_id":"missing"}` && result.Code == http.StatusNotFound) {
			t.Fatalf("bad patch %s: %d", body, result.Code)
		}
	}
	if result := request(h, "PATCH", "/v1/conversations/missing", archiveToken, "", "application/json", `{"card_id":null}`); result.Code != http.StatusNotFound {
		t.Fatalf("missing conversation: %d", result.Code)
	}
	if result := request(h, "PATCH", path, archiveToken, "", "application/json", `{"card_id":"`+createdCard.ID+`"}`); result.Code != http.StatusNoContent {
		t.Fatalf("link: %d %s", result.Code, result.Body)
	}
	list := request(h, "GET", "/v1/conversations", archiveToken, "", "", "")
	var summaries []store.ConversationSummary
	if list.Code != http.StatusOK || json.Unmarshal(list.Body.Bytes(), &summaries) != nil || len(summaries) != 1 || summaries[0].ID != saved.ID || summaries[0].Source != "test" || summaries[0].CardID == nil || *summaries[0].CardID != createdCard.ID || summaries[0].MessageCount != 1 || summaries[0].LastActivity != "time" || !reflect.DeepEqual(summaries[0].Models, []string{"model-1"}) || strings.Contains(list.Body.String(), marker) {
		t.Fatalf("list: %d %s", list.Code, list.Body)
	}
	if result := request(h, "PATCH", path, archiveToken, "", "application/json", `{"card_id":null}`); result.Code != http.StatusNoContent {
		t.Fatalf("unlink: %d", result.Code)
	}
	unlinked := request(h, "GET", path, archiveToken, "", "", "")
	if json.Unmarshal(unlinked.Body.Bytes(), &retrieved) != nil || !reflect.DeepEqual(retrieved, saved) {
		t.Fatalf("unlink changed archive: %s", unlinked.Body)
	}
	for _, result := range []*httptest.ResponseRecorder{
		request(h, "GET", "/v1/cards/"+createdCard.ID, token, "", "", ""),
		request(h, "POST", "/v1/cards/"+createdCard.ID+"/png", token, "", "application/json", `{}`),
	} {
		if result.Code != http.StatusOK || bytes.Contains(result.Body.Bytes(), []byte(marker)) {
			t.Fatalf("card response or export contains archive data: %d", result.Code)
		}
	}
	ro, err := store.OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	readOnly := NewWithArchiveToken(ro, host, origin, token, archiveToken, nil)
	if result := request(readOnly, "GET", path, archiveToken, "", "", ""); result.Code != http.StatusOK {
		t.Fatalf("read-only get: %d", result.Code)
	}
	for _, tc := range []struct{ method, path string }{{"POST", "/v1/conversations"}, {"PATCH", path}, {"DELETE", path}} {
		if result := request(readOnly, tc.method, tc.path, archiveToken, "", "application/json", body); result.Code != http.StatusForbidden {
			t.Fatalf("read-only %s: %d", tc.method, result.Code)
		}
	}
	if result := request(h, "DELETE", path, archiveToken, "", "", ""); result.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", result.Code, result.Body)
	}
	if result := request(h, "GET", path, archiveToken, "", "", ""); result.Code != http.StatusNotFound {
		t.Fatalf("get deleted archive: %d", result.Code)
	}
	// Store errors can contain user data, including errors not classified by the store.
	for _, err := range []error{fmt.Errorf("%w: %s", store.ErrInvalid, marker), fmt.Errorf("failure: %s", marker)} {
		result := httptest.NewRecorder()
		conversationReply(result, 0, nil, err)
		if strings.Contains(result.Body.String(), marker) {
			t.Fatal("private store error returned to client")
		}
	}
	if strings.Contains(logs.String(), marker) {
		t.Fatal("private archive data appeared in logs")
	}
}
