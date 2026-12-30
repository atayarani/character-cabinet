package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/api"
	"github.com/atayarani/character-cabinet/internal/store"
)

// The browser extension sends no precondition fields. They stay optional.
func TestPreconditionFieldsAreOptionalAndRejectStaleRequests(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	card, err := db.CreateCard(t.Context(), []byte(`{"name":"Card"}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	book, err := db.CreateLorebook(t.Context(), []byte(`{"name":"Book","entries":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	handler := api.New(db, "127.0.0.1:1", "", "secret", nil)
	cardPath, revisions := "/v1/cards/"+card.ID, "/v1/lorebooks/"+book.ID+"/revisions"
	document := `"document":{"name":"Book","entries":[]}`
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{"PUT", cardPath + "/rating", `{"rating":"like"}`, http.StatusOK},
		{"PUT", cardPath + "/rating", `{"rating":"dislike","if_rating":null}`, http.StatusConflict},
		{"PUT", cardPath + "/rating", `{"rating":"dislike","if_rating":"like"}`, http.StatusOK},
		{"PUT", cardPath + "/rating", `{"rating":"like","if_rating":"stars"}`, http.StatusBadRequest},
		{"PATCH", cardPath, `{"lorebook":{"id":"` + book.ID + `"}}`, http.StatusOK},
		{"PATCH", cardPath, `{"lorebook":null,"if_lorebook":null}`, http.StatusConflict},
		{"PATCH", cardPath, `{"lorebook":null,"if_lorebook":{"id":"` + book.ID + `","pinned_revision":null}}`, http.StatusOK},
		{"POST", revisions, `{` + document + `}`, http.StatusCreated},
		{"POST", revisions, `{` + document + `,"if_revision":1}`, http.StatusConflict},
		{"POST", revisions, `{` + document + `,"if_revision":2}`, http.StatusCreated},
	} {
		request := httptest.NewRequest(tc.method, "http://127.0.0.1:1"+tc.path, strings.NewReader(tc.body))
		request.Header.Set("Authorization", "Bearer secret")
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != tc.want {
			t.Errorf("%s %s %s = %d, want %d: %s", tc.method, tc.path, tc.body, response.Code, tc.want, response.Body)
		}
	}
}
