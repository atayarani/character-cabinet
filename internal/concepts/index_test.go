package concepts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atayarani/character-cabinet/internal/api"
	"github.com/atayarani/character-cabinet/internal/store"
)

func TestIndexRefresh(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	makeCard := func(doc string) store.Card {
		t.Helper()
		card, err := db.CreateCard(ctx, json.RawMessage(doc), nil, json.RawMessage(`{"privateNote":"secret note"}`))
		if err != nil {
			t.Fatal(err)
		}
		return card
	}
	a := makeCard(`{"data":{"name":"Aster","description":"<b>Aster</b> repairs clocks with {{user}}.<script>secret script</script>","tags":["secret tag"],"creator_notes":"secret creator note","personality":"Patient"}}`)
	b := makeCard(`{"name":"Beryl","char_persona":"An apprentice restores pocket watches."}`)
	c := makeCard(`{"name":"Cedar","description":"A sailor explores the ocean."}`)
	makeCard(`{"name":"Aster","description":"A copy with different text.","tags":["SECRET TAG"]}`)
	makeCard(`{"name":"Dune","description":"An apprentice restores pocket watches."}`)
	makeCard(`{"name":"Empty","creator_notes":"secret creator note"}`)

	i := New(db, dir, "", "")
	vectors := make(map[string][]float32)
	calls := 0
	embed := func(_ context.Context, text string) ([]float32, error) {
		calls++
		if strings.Contains(text, "secret") || !strings.HasPrefix(text, prefix) {
			t.Fatalf("unexpected model input: %q", text)
		}
		if strings.Contains(text, "repairs") && text != prefix+"the character repairs clocks with the other person. Patient" {
			t.Fatalf("wrong cleanup: %q", text)
		}
		v := make([]float32, dimensions)
		if strings.Contains(text, "ocean") {
			v[1] = 1
		} else {
			v[0] = 1
		}
		return v, nil
	}
	refresh := func() {
		t.Helper()
		if more, _, err := i.refresh(ctx, vectors, embed); err != nil || more {
			t.Fatalf("refresh: more=%t err=%v", more, err)
		}
	}
	refresh()
	if calls != 4 {
		t.Fatalf("embedded %d unique texts, want 4", calls)
	}
	if results := i.Similar(a.ID); len(results) != 3 || results[0].ID != b.ID || results[2].ID != c.ID {
		t.Fatalf("unexpected rank: %#v", results)
	}
	for _, r := range i.Similar(b.ID) {
		if r.Title == "Dune" {
			t.Fatal("rank included identical input")
		}
	}

	path := filepath.Join(dir, "test-cache.json")
	if err := saveCache(path, cache{"recipe", vectors}); err != nil {
		t.Fatal(err)
	}
	vectors = loadCache(path, "recipe").Vectors
	if got := len(loadCache(path, "new recipe").Vectors); got != 0 {
		t.Fatalf("retained %d vectors after version change", got)
	}
	refresh()
	if calls != 4 {
		t.Fatal("valid cached embeddings were not reused")
	}
	update := json.RawMessage(`{"name":"Beryl","description":"A diver surveys the ocean floor."}`)
	if _, err := db.PatchCard(ctx, b.ID, store.CardPatch{Document: update}); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteCard(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	refresh()
	results := i.Similar(a.ID)
	if len(results) != 2 || results[0].Title != "Dune" || results[1].ID != b.ID || calls != 5 || len(vectors) != 4 {
		t.Fatalf("edit or deletion did not refresh: %#v, calls=%d vectors=%d", results, calls, len(vectors))
	}

	h := api.New(db, "127.0.0.1:8765", "chrome-extension://fixture", "token", i.Similar)
	request := func(token, origin, pin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/v1/cards/"+a.ID+"/concepts", nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CCM-Library-ID", pin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if got := request("", "", "").Code; got != 401 {
		t.Fatalf("unpaired status %d", got)
	}
	if got := request("token", "https://example.invalid", "").Code; got != 403 {
		t.Fatalf("wrong Origin status %d", got)
	}
	if got := request("token", "", "wrong").Code; got != 409 {
		t.Fatalf("wrong library status %d", got)
	}
	w := request("token", "chrome-extension://fixture", db.LibraryID())
	if w.Code != 200 || !strings.Contains(w.Body.String(), b.ID) || strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "description") {
		t.Fatalf("unexpected response %d: %s", w.Code, w.Body)
	}
}

func TestLocalEmbeddingGemma(t *testing.T) {
	model := os.Getenv("CCM_TEST_EMBEDDING_MODEL")
	if model == "" {
		t.Skip("set CCM_TEST_EMBEDDING_MODEL to exercise the optional local runner")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	r, err := startRunner(ctx, "llama-server", model)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	a, err := r.embed(ctx, prefix+"A clockmaker restores antique watches.")
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.embed(ctx, prefix+"An artisan repairs old timepieces.")
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.embed(ctx, prefix+"A diver studies fish and explores coral reefs.")
	if err != nil {
		t.Fatal(err)
	}
	var related, unrelated float64
	for j, x := range a {
		related += float64(x) * float64(b[j])
		unrelated += float64(x) * float64(c[j])
	}
	if related <= unrelated {
		t.Fatalf("paraphrase %.3f did not outrank decoy %.3f", related, unrelated)
	}
}

func TestSimilarUsesCurrentSourcesBeforeRefresh(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	create := func(doc string) store.Card {
		t.Helper()
		card, err := db.CreateCard(ctx, json.RawMessage(doc), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return card
	}
	patch := func(id, doc string) store.Card {
		t.Helper()
		card, err := db.PatchCard(ctx, id, store.CardPatch{Document: json.RawMessage(doc)})
		if err != nil {
			t.Fatal(err)
		}
		return card
	}
	source := create(`{"name":"Source","description":"Repairs clocks.","tags":["one"]}`)
	candidate := create(`{"name":"Candidate","description":"Repairs watches."}`)
	deleted := create(`{"name":"Deleted","description":"Explores oceans."}`)
	stale := create(`{"name":"Stale","description":"Explores forests."}`)
	i := New(db, t.TempDir(), "", "")
	_, _, err = i.refresh(ctx, make(map[string][]float32), func(context.Context, string) ([]float32, error) {
		v := make([]float32, dimensions)
		v[0] = 1
		return v, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	updated := patch(candidate.ID, `{"name":"Renamed","description":"Repairs watches.","tags":["new"]}`)
	patch(stale.ID, `{"name":"Stale","description":"Explores mountains."}`)
	if err := db.DeleteCard(ctx, deleted.ID); err != nil {
		t.Fatal(err)
	}
	results := i.Similar(source.ID)
	if len(results) != 1 || results[0].ID != candidate.ID || results[0].Title != updated.Title || len(results[0].Tags) != 0 {
		t.Fatalf("expected current candidate only: %#v", results)
	}
	patch(candidate.ID, `{"name":"Source","description":"Repairs watches.","tags":["one"]}`)
	if results := i.Similar(source.ID); len(results) != 0 {
		t.Fatalf("current duplicate was not excluded: %#v", results)
	}
	patch(source.ID, `{"name":"Source","description":"Builds airplanes.","tags":["one"]}`)
	if results := i.Similar(source.ID); len(results) != 0 {
		t.Fatalf("stale source returned results: %#v", results)
	}
	if err := db.DeleteCard(ctx, source.ID); err != nil {
		t.Fatal(err)
	}
	if results := i.Similar(source.ID); len(results) != 0 {
		t.Fatalf("deleted source returned results: %#v", results)
	}
}
