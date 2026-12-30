package store

import (
	"encoding/json"
	"sync"
	"testing"
	"time"
)

func TestRatingOrderingAndConcurrentResponses(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	doc := json.RawMessage(`{"name":"Same"}`)
	a, err := s.CreateCard(ctx, doc, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateCard(ctx, doc, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCardRating(ctx, a.ID, "like"); err != nil {
		t.Fatal(err)
	}
	future := time.Now().UnixMilli() + 10000
	if _, err := s.db.Exec(`UPDATE card_ratings SET rated_at=? WHERE card_id=?`, future, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCardRating(ctx, b.ID, "dislike"); err != nil {
		t.Fatal(err)
	}
	var bTime int64
	if err := s.db.QueryRow(`SELECT rated_at FROM card_ratings WHERE card_id=?`, b.ID).Scan(&bTime); err != nil || bTime <= future {
		t.Fatalf("rating time did not advance: %d, %v", bTime, err)
	}
	if err := s.DeleteCard(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCard(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateCard(ctx, doc, nil, nil)
	if err != nil || c.Rating != "dislike" {
		t.Fatalf("newest rating: %+v, %v", c, err)
	}
	var wg sync.WaitGroup
	for _, value := range []string{"like", "dislike"} {
		wg.Go(func() {
			for range 30 {
				card, err := s.SetCardRating(ctx, c.ID, value)
				if err != nil || card.Rating != value {
					t.Errorf("write %s returned %s: %v", value, card.Rating, err)
				}
			}
		})
	}
	wg.Wait()
}
