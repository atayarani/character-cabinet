package store

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

func TestLinkAndRatingPreconditions(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	card, err := s.CreateCard(ctx, []byte(`{"name":"Card"}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	book, err := s.CreateLorebook(ctx, []byte(`{"name":"Book","entries":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	follow := json.RawMessage(`{"id":"` + book.ID + `"}`)
	pin := json.RawMessage(`{"id":"` + book.ID + `","pinned_revision":1}`)
	link := func(value, expected json.RawMessage) error {
		_, err := s.PatchCard(ctx, card.ID, CardPatch{Lorebook: value, IfLorebook: expected})
		return err
	}
	none := json.RawMessage(`null`)
	if err := link(follow, none); err != nil {
		t.Fatal(err)
	}
	// Both clients saw no link. The second one is stale.
	for name, stale := range map[string]json.RawMessage{"no link": none, "other mode": pin} {
		if err := link(pin, stale); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale %s = %v", name, err)
		}
	}
	current, err := s.GetCard(ctx, card.ID)
	if err != nil || current.Lorebook == nil || current.Lorebook.PinnedRevision != nil {
		t.Fatalf("a stale request changed the link: %+v, %v", current.Lorebook, err)
	}
	if err := link(none, follow); err != nil {
		t.Fatal(err)
	}

	unrated, liked := "", "like"
	if _, err := s.SetCardRatingIf(ctx, card.ID, "like", &unrated); err != nil {
		t.Fatal(err)
	}
	for _, next := range []string{"dislike", ""} {
		if _, err := s.SetCardRatingIf(ctx, card.ID, next, &unrated); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale rating %q = %v", next, err)
		}
	}
	if current, err = s.GetCard(ctx, card.ID); err != nil || current.Rating != "like" {
		t.Fatalf("a stale request changed the rating: %q, %v", current.Rating, err)
	}
	if _, err := s.SetCardRatingIf(ctx, card.ID, "", &liked); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentRevisionsFromOneBaseSaveOnce(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	book, err := s.CreateLorebook(ctx, []byte(`{"name":"Book","entries":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	results := make([]error, 8)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, results[i] = s.ReviseLorebookIf(ctx, book.ID, []byte(`{"name":"Next","entries":[]}`), &book.Revision)
		}()
	}
	wg.Wait()
	saved := 0
	for _, err := range results {
		if err == nil {
			saved++
		} else if !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	}
	latest, err := s.GetLorebook(ctx, book.ID, nil)
	if err != nil || saved != 1 || latest.Revision != 2 {
		t.Fatalf("saved = %d, latest = %d, %v", saved, latest.Revision, err)
	}
}
