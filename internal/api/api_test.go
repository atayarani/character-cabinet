package api

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/store"
)

const (
	host   = "127.0.0.1:8765"
	origin = "chrome-extension://jkeelklilnekgjlbhkjdkcpegmnpajfm"
	token  = "fixture-pairing-token"
)

func testAPI(t *testing.T) http.Handler {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db, host, origin, token, nil)
}

func request(handler http.Handler, method, path, bearer, requestOrigin, mediaType, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	r.Header.Set("Content-Type", mediaType)
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	if requestOrigin != "" {
		r.Header.Set("Origin", requestOrigin)
	}
	got := httptest.NewRecorder()
	handler.ServeHTTP(got, r)
	return got
}

func TestPairingAndOrigin(t *testing.T) {
	h := testAPI(t)
	if got := request(h, "GET", "/v1/health", "", origin, "", ""); got.Code != 401 {
		t.Fatalf("expected token check, got %d", got.Code)
	}
	if got := request(h, "GET", "/v1/health", token, "https://example.org", "", ""); got.Code != 403 {
		t.Fatalf("expected origin rejection even with token, got %d", got.Code)
	}
	p := request(h, "OPTIONS", "/v1/assets", "", origin, "", "")
	if p.Code != 204 || p.Header().Get("Access-Control-Allow-Origin") != origin {
		t.Fatalf("unexpected extension preflight: %d %v", p.Code, p.Header())
	}
	if got := request(h, "GET", "/v1/health", token, "", "", ""); got.Code != 200 || !strings.Contains(got.Body.String(), `"duplicate_review":1`) || !strings.Contains(got.Body.String(), `"card_ratings":1`) {
		t.Fatalf("expected paired local command with duplicate_review and card_ratings capabilities, got %d %s", got.Code, got.Body)
	}
	r := httptest.NewRequest("GET", "http://unexpected.test/v1/health", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("expected unexpected Host rejection, got %d", w.Code)
	}
}

func TestDuplicateScanEndpoint(t *testing.T) {
	h := testAPI(t)
	if got := request(h, "GET", "/v1/duplicate-cards", "", "", "", ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated scan: got %d", got.Code)
	}
	for _, doc := range []string{
		`{"document":{"name":"Synthetic","description":"Same","tags":["a"]}}`,
		`{"document":{"name":"Synthetic","description":"Same","tags":["a","b"]}}`,
	} {
		if got := request(h, "POST", "/v1/cards", token, "", "application/json", doc); got.Code != http.StatusCreated {
			t.Fatalf("create card: %d %s", got.Code, got.Body)
		}
	}
	got := request(h, "GET", "/v1/duplicate-cards", token, "", "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("scan: %d %s", got.Code, got.Body)
	}
	var groups []store.DuplicateGroup
	if err := json.Unmarshal(got.Body.Bytes(), &groups); err != nil || len(groups) != 1 {
		t.Fatalf("expected one duplicate group, got %s: %v", got.Body, err)
	}
	if len(groups[0].Pairs) != 1 || groups[0].Pairs[0].Classification != "near" {
		t.Fatalf("expected a near duplicate pair: %+v", groups[0])
	}
	if strings.Contains(got.Body.String(), "Synthetic") || got.Header().Get("X-CCM-Library-ID") == "" {
		t.Fatal("scan must omit card text and report library identity")
	}
	if got := request(h, "GET", "/v1/duplicate-cards", token, "https://invalid.example", "", ""); got.Code != http.StatusForbidden {
		t.Fatalf("unexpected origin: got %d", got.Code)
	}
	if got := request(h, "GET", "/v1/cards/missing/ardia-receipt", "", "", "", ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated ardia receipt: got %d", got.Code)
	}
	if got := request(h, "GET", "/v1/cards/missing/ardia-receipt", token, "https://invalid.example", "", ""); got.Code != http.StatusForbidden {
		t.Fatalf("unexpected origin on ardia receipt: got %d", got.Code)
	}
	if got := request(h, "GET", "/v1/cards/missing/ardia-receipt", token, "", "", ""); got.Code != http.StatusNotFound {
		t.Fatalf("missing ardia receipt: got %d", got.Code)
	}
}

func TestCardArdiaReceiptEndpoint(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h := New(db, host, origin, token, nil)
	res, err := db.CopyArdiaCard(t.Context(), "src-1", store.ArdiaCardCopy{
		Document:   json.RawMessage(`{"name":"Legacy"}`),
		ImportedAt: 1700000000000,
		UpdatedAt:  1700000000000,
		Metadata:   json.RawMessage(`{"privateNote":"kept"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	got := request(h, "GET", "/v1/cards/"+res.CardID+"/ardia-receipt", token, "", "", "")
	if got.Code != http.StatusOK || strings.Contains(got.Body.String(), "payload_sha256") || !strings.Contains(got.Body.String(), `"source_id":"src-1"`) {
		t.Fatalf("unexpected ardia receipt response: %d %s", got.Code, got.Body)
	}
}

func TestSiteDocuments(t *testing.T) {
	h := testAPI(t)
	do := func(method, path, body string, status int) string {
		t.Helper()
		w := request(h, method, "/v1/"+path, token, origin, "application/json", body)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w.Body.String()
	}
	if !strings.Contains(do("GET", "health", "", 200), `"site_documents":1`) {
		t.Fatal("missing site document capability")
	}
	book := "{\n  \"name\":\"Atlas\", \"entries\":{\"0\":{\"id\":9007199254740993}}\n}\n"
	preset := `{"name":"Night","definition":{"config":{"temperature":0.75,"seed":9007199254740993}}}`
	for _, tc := range []struct{ kind, data, source string }{
		{"lorebook", book, `{"site":"botbooru","url":"https://botbooru.com/lorebook/7","remote_id":"7"}`},
		{"preset", preset, `{"site":"chub","url":"https://chub.ai/presets/me/night","remote_id":"8"}`},
	} {
		var asset store.Asset
		if err := json.Unmarshal([]byte(do("POST", "assets", tc.data, 201)), &asset); err != nil {
			t.Fatal(err)
		}
		payload := `{"kind":"` + tc.kind + `","asset":"` + asset.SHA256 + `","source":` + tc.source + `}`
		var first, second store.SiteDocumentResult
		if json.Unmarshal([]byte(do("POST", "site-documents", payload, 201)), &first) != nil ||
			json.Unmarshal([]byte(do("POST", "site-documents", payload, 200)), &second) != nil ||
			first.Duplicate || !second.Duplicate || first.ID == "" || first.ID != second.ID {
			t.Fatalf("bad %s receipts: %+v %+v", tc.kind, first, second)
		}
		if got := do("GET", "assets/"+asset.SHA256, "", 200); got != tc.data {
			t.Fatal("original JSON changed")
		}
		if tc.kind == "lorebook" {
			if got := do("GET", "lorebooks/"+first.ID, "", 200); !strings.Contains(got, "9007199254740993") {
				t.Fatal("lost large entry ID")
			}
			do("POST", "site-documents", strings.Replace(payload, `"lorebook"`, `"preset"`, 1), 400)
		} else {
			if first.ID != asset.SHA256 {
				t.Fatal("preset must reference its JSON asset")
			}
			do("POST", "site-documents", strings.Replace(payload, "chub.ai", "chub.ai.invalid", 1), 400)
			do("POST", "site-documents", strings.Replace(payload, `"preset"`, `"lorebook"`, 1), 400)
		}
	}
	if got := do("GET", "presets?limit=1", "", 200); !strings.Contains(got, "Night") ||
		!strings.Contains(got, "https://chub.ai/presets/me/night") || strings.Contains(got, "temperature") {
		t.Fatalf("wrong summary: %s", got)
	}
	for _, path := range []string{"cards", "presets?offset=1", "lorebooks?offset=1", "imports?offset=1"} {
		if got := do("GET", path, "", 200); strings.TrimSpace(got) != "[]" {
			t.Fatalf("unexpected %s: %s", path, got)
		}
	}
	do("GET", "presets?limit=201", "", 400)
	if got := do("GET", "imports", "", 200); !strings.Contains(got, "https://botbooru.com/lorebook/7") {
		t.Fatal("missing book source")
	}
}

func TestAssetImportAndLightweightCardLists(t *testing.T) {
	h := testAPI(t)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		return request(h, method, path, token, origin, "application/json", body)
	}
	original := "{\n  \"name\": \"Guide\", \"description\": \"Detailed document\"\n}\n"
	upload := do("POST", "/v1/assets", original)
	var a store.Asset
	if upload.Code != 201 || json.Unmarshal(upload.Body.Bytes(), &a) != nil || a.Size != int64(len(original)) {
		t.Fatalf("unexpected asset upload: %d %s", upload.Code, upload.Body)
	}
	download := do("GET", "/v1/assets/"+a.SHA256, "")
	if download.Code != 200 || download.Body.String() != original {
		t.Fatalf("raw original was not available: %d %s", download.Code, download.Body)
	}
	result := do("POST", "/v1/imports", `{"kind":"card","asset":"`+a.SHA256+`","source":{"filename":"guide.json"}}`)
	var i store.Import
	if result.Code != 201 || json.Unmarshal(result.Body.Bytes(), &i) != nil || i.CardID == nil {
		t.Fatalf("unexpected import: %d %s", result.Code, result.Body)
	}
	list := do("GET", "/v1/cards?limit=1", "")
	if list.Code != 200 || !strings.Contains(list.Body.String(), "Guide") ||
		strings.Contains(list.Body.String(), "Detailed document") || strings.Contains(list.Body.String(), "\"document\"") {
		t.Fatalf("expected a metadata-only list: %d %s", list.Code, list.Body)
	}
	card := do("GET", "/v1/cards/"+*i.CardID, "")
	if card.Code != 200 || !strings.Contains(card.Body.String(), "Detailed document") {
		t.Fatalf("expected card details: %d %s", card.Code, card.Body)
	}
	remove := "/v1/cards/" + *i.CardID + "/gallery/remove"
	if got := do("POST", remove, `{"assets":[]}`); got.Code != 400 {
		t.Fatalf("expected an empty selection to fail: %d %s", got.Code, got.Body)
	}
	body := `{"assets":["` + a.SHA256 + `"]}`
	if got := request(h, "POST", remove, "", "", "application/json", body); got.Code != 401 {
		t.Fatalf("expected gallery removal to require pairing: %d %s", got.Code, got.Body)
	}
	if got := do("POST", remove, body); got.Code != 200 || strings.TrimSpace(got.Body.String()) != "[]" {
		t.Fatalf("expected an already absent link to return the empty gallery: %d %s", got.Code, got.Body)
	}
}

func TestCardListTags(t *testing.T) {
	for _, fixture := range []struct {
		name string
		doc  string
		tags []string
	}{
		{"wrapped", `{"spec":"chara_card_v3","tags":["outside"],"data":{"name":"Guide","tags":["Dark Fantasy",null,4,"",true,{},"  ","Élf"]}}`, []string{"Dark Fantasy", "Élf"}},
		{"flat", `{"name":"Guide","tags":["Wizard","slow burn"]}`, []string{"Wizard", "slow burn"}},
		{"missing", `{"name":"Guide"}`, nil},
		{"null", `{"name":"Guide","tags":null}`, nil},
		{"not an array", `{"name":"Guide","tags":"Wizard"}`, nil},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			h := testAPI(t)
			do := func(method, path, body string) *httptest.ResponseRecorder {
				return request(h, method, path, token, origin, "application/json", body)
			}
			created := do("POST", "/v1/cards", `{"document":`+fixture.doc+`,"metadata":{"privateNote":"private"}}`)
			var card store.Card
			if created.Code != 201 || json.Unmarshal(created.Body.Bytes(), &card) != nil {
				t.Fatalf("create card: %d %s", created.Code, created.Body)
			}
			checkList := func(want []string) {
				t.Helper()
				got := do("GET", "/v1/cards?limit=1&offset=0", "")
				var summaries []store.CardSummary
				if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &summaries) != nil ||
					len(summaries) != 1 || summaries[0].ID != card.ID || summaries[0].Tags == nil ||
					!slices.Equal(summaries[0].Tags, want) ||
					strings.Contains(got.Body.String(), `"document"`) || strings.Contains(got.Body.String(), `"metadata"`) {
					t.Fatalf("want summary tags %q without a document or metadata, got %d %s", want, got.Code, got.Body)
				}
			}
			checkList(fixture.tags)
			if fixture.name == "wrapped" {
				got := do("PATCH", "/v1/cards/"+card.ID, `{"document":{"data":{"name":"Guide","tags":["Updated"]}}}`)
				if got.Code != 200 {
					t.Fatalf("edit card: %d %s", got.Code, got.Body)
				}
				checkList([]string{"Updated"})
			}
		})
	}
}

func TestSiteImportLogOmitsPrivateData(t *testing.T) {
	h := testAPI(t)
	var logged bytes.Buffer
	writer := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(writer) })

	const path = "/v1/site-imports"
	const input = `{"source":{"site":"fixture","url":"https://private.example/source"},"document":{"name":"Private card"}}`
	for _, tc := range []struct {
		origin, body, line string
		code               int
	}{
		{origin, input, "client=extension result=saved", 201},
		{origin, input, "client=extension result=duplicate", 200},
		{"", "{}", "client=local result=rejected", 400},
	} {
		if got := request(h, "POST", path, token, tc.origin, "application/json", tc.body); got.Code != tc.code {
			t.Fatalf("expected status %d, got %d: %s", tc.code, got.Code, got.Body)
		}
		if !strings.Contains(logged.String(), "POST "+path+" "+tc.line) {
			t.Fatalf("expected site import outcome: %s", tc.line)
		}
	}
	for _, private := range []string{token, origin, "private.example", "Private card"} {
		if strings.Contains(logged.String(), private) {
			t.Fatal("site import log contains private data")
		}
	}
}

func TestArdiaMigrationAPI(t *testing.T) {
	h := testAPI(t)
	const path = "/v1/migration/ardia/cards/browser-1"
	const snapshot = `{"document":{"name":"Migrated guide"},"imported_at":123,"updated_at":456,"metadata":{"sourceFileName":"guide.png"}}`
	if got := request(h, "PUT", path, "", origin, "application/json", snapshot); got.Code != 401 {
		t.Fatalf("unauthenticated migration: %d %s", got.Code, got.Body)
	}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		return request(h, method, path, token, origin, "application/json", body)
	}
	if got := do("GET", "/v1/health", ""); got.Code != 200 || !strings.Contains(got.Body.String(), `"ardia_migration":1`) {
		t.Fatalf("health did not advertise migration: %d %s", got.Code, got.Body)
	}
	if got := do("PUT", path, snapshot); got.Code != 201 || !strings.Contains(got.Body.String(), `"status":"copied"`) {
		t.Fatalf("unexpected first copy: %d %s", got.Code, got.Body)
	}
	if got := do("PUT", path, snapshot); got.Code != 200 || !strings.Contains(got.Body.String(), `"status":"already_copied"`) {
		t.Fatalf("unexpected copy retry: %d %s", got.Code, got.Body)
	}
	if got := do("PUT", path, strings.Replace(snapshot, "Migrated guide", "Different", 1)); got.Code != 409 {
		t.Fatalf("modified retry should conflict: %d %s", got.Code, got.Body)
	}
	if got := do("GET", path, ""); got.Code != 200 || !strings.Contains(got.Body.String(), `"sourceFileName":"guide.png"`) {
		t.Fatalf("receipt did not contain saved metadata: %d %s", got.Code, got.Body)
	}
}

func TestCardRatingsEndpoints(t *testing.T) {
	h := testAPI(t)
	if got := request(h, "GET", "/v1/ratings", "", "", "", ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated ratings list: %d", got.Code)
	}
	if got := request(h, "PUT", "/v1/cards/missing/rating", "", "", "application/json", `{"rating":"like"}`); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated rating put: %d", got.Code)
	}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		return request(h, method, path, token, origin, "application/json", body)
	}
	if got := do("GET", "/v1/ratings", ""); got.Code != http.StatusOK || strings.TrimSpace(got.Body.String()) != "[]" {
		t.Fatalf("empty ratings list: %d %s", got.Code, got.Body)
	}
	created := do("POST", "/v1/cards", `{"document":{"name":"Rated API card"}}`)
	var card store.Card
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &card) != nil {
		t.Fatalf("create card: %d %s", created.Code, created.Body)
	}
	for _, bad := range []string{`{}`, `{"rating":""}`, `{"rating":"stars"}`, `{"rating":5}`} {
		if got := do("PUT", "/v1/cards/"+card.ID+"/rating", bad); got.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d %s", bad, got.Code, got.Body)
		}
	}
	if got := do("PUT", "/v1/cards/missing/rating", `{"rating":"like"}`); got.Code != http.StatusNotFound {
		t.Fatalf("missing card rating: %d %s", got.Code, got.Body)
	}
	liked := do("PUT", "/v1/cards/"+card.ID+"/rating", `{"rating":"like"}`)
	var updated store.Card
	if liked.Code != http.StatusOK || json.Unmarshal(liked.Body.Bytes(), &updated) != nil || updated.Rating != "like" || updated.UpdatedAt != card.UpdatedAt || updated.EditVersion != card.EditVersion {
		t.Fatalf("set rating: %d %s", liked.Code, liked.Body)
	}
	for _, value := range []string{`"dislike"`, `null`, `"like"`} {
		got := do("PUT", "/v1/cards/"+card.ID+"/rating", `{"rating":`+value+`}`)
		var result store.Card
		if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &result) != nil {
			t.Fatalf("set rating %s: %d %s", value, got.Code, got.Body)
		}
		want := strings.Trim(value, `"`)
		if value == "null" {
			want = ""
		}
		if result.Rating != want {
			t.Fatalf("rating %s returned %q", value, result.Rating)
		}
	}
	if got := do("GET", "/v1/ratings?rating=invalid", ""); got.Code != http.StatusBadRequest {
		t.Fatalf("invalid rating filter: %d %s", got.Code, got.Body)
	}
	if got := do("DELETE", "/v1/cards/"+card.ID, ""); got.Code != http.StatusNoContent {
		t.Fatalf("delete card: %d %s", got.Code, got.Body)
	}
	var ratings []store.CardRating
	listed := do("GET", "/v1/ratings?rating=like&limit=10&offset=0", "")
	if listed.Code != http.StatusOK || json.Unmarshal(listed.Body.Bytes(), &ratings) != nil || len(ratings) != 1 || ratings[0].CardID != nil || ratings[0].CardTitle != "Rated API card" {
		t.Fatalf("detached rating missing: %d %s", listed.Code, listed.Body)
	}
}
