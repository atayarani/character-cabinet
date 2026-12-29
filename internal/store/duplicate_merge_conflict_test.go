package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestDuplicateMergeBlocksUnsafeContent(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	create := func(doc, metadata string) Card {
		t.Helper()
		c, err := s.CreateCard(ctx, json.RawMessage(doc), nil, json.RawMessage(metadata))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a := create(`{"name":"A","tags":["x"]}`, `{"notes":"a"}`)
	b := create(`{"name":"A","tags":["y"]}`, `{"notes":"b"}`)
	p, err := s.PreviewDuplicateMerge(ctx, a.ID, b.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.BlockedReasons) == 0 {
		t.Fatal("metadata conflict not blocked")
	}
	if _, err = s.MergeDuplicates(ctx, a.ID, b.ID, "", p.StateToken); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE card_metadata SET document='{"notes":"a"}' WHERE card_id=?`, b.ID); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO lorebooks VALUES ('a',1),('b',1)`, `INSERT INTO lorebook_revisions VALUES ('a',1,'a','{}',1),('b',1,'b','{}',1)`} {
		if _, err = s.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.db.ExecContext(ctx, `INSERT INTO card_lorebooks VALUES (?,'a',1),(?,'b',1)`, a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	p, err = s.PreviewDuplicateMerge(ctx, a.ID, b.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.BlockedReasons) == 0 {
		t.Fatal("lorebook conflict not blocked")
	}
	if _, err = s.MergeDuplicates(ctx, a.ID, b.ID, "", p.StateToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("lorebook merge: %v", err)
	}
	if _, err = s.db.ExecContext(ctx, `DELETE FROM card_lorebooks`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE card_documents SET document='{"name":"A","tags":[1]}' WHERE card_id=?`, b.ID); err != nil {
		t.Fatal(err)
	}
	p, err = s.PreviewDuplicateMerge(ctx, a.ID, b.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.BlockedReasons) == 0 {
		t.Fatal("invalid tags not blocked")
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE card_documents SET document='{"name":"A","first_mes":"different"}' WHERE card_id=?`, b.ID); err != nil {
		t.Fatal(err)
	}
	p, err = s.PreviewDuplicateMerge(ctx, a.ID, b.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.BlockedReasons) == 0 {
		t.Fatal("different content not blocked")
	}
	if _, err = s.MergeDuplicates(ctx, a.ID, b.ID, "", p.StateToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("different content merge: %v", err)
	}
	for _, id := range []string{a.ID, b.ID} {
		if _, err := s.GetCard(ctx, id); err != nil {
			t.Fatalf("rejected merge removed card: %v", err)
		}
	}
}
