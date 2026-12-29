package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestDuplicateMergeOversizedDocumentIsBlocked(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	makeCard := func(ch string) Card {
		t.Helper()
		doc, err := json.Marshal(map[string]any{"name": "Same", "tags": []string{strings.Repeat(ch, MaxDocument/2)}})
		if err != nil {
			t.Fatal(err)
		}
		c, err := s.CreateCard(ctx, doc, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a, b := makeCard("a"), makeCard("b")
	preview, err := s.PreviewDuplicateMerge(ctx, a.ID, b.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if preview.StateToken == "" || preview.PairStateToken == "" || len(preview.BlockedReasons) != 1 || preview.BlockedReasons[0] != "Merged document exceeds the size limit" {
		t.Fatalf("preview: tokens %q %q, reasons %v", preview.StateToken, preview.PairStateToken, preview.BlockedReasons)
	}
	if _, err = s.MergeDuplicates(ctx, a.ID, b.ID, "", preview.StateToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected blocked merge: %v", err)
	}
	for _, original := range []Card{a, b} {
		current, err := s.GetCard(ctx, original.ID)
		if err != nil {
			t.Fatal(err)
		}
		if string(current.Document) != string(original.Document) {
			t.Fatal("document changed after blocked merge")
		}
	}
}
