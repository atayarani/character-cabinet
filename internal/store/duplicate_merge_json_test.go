package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestDuplicateMergePreservesJSONAndNormalizesTags(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, err := s.CreateCard(ctx, json.RawMessage(`{"name":"A","tags":[" Ａ ","x  y"]}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateCard(ctx, json.RawMessage(`{"name":"A","tags":["a","x y"]}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ id, doc string }{{a.ID, `{ "name":"A", "extra": {"n":1e100, "x": 1, "x":2}, "tags" : [" Ａ ","x  y"] }`}, {b.ID, `{"name":"A","extra":{"n":1e100,"x":1,"x":2},"tags":["a","x y"]}`}} {
		if _, err = s.db.ExecContext(ctx, `UPDATE card_documents SET document=? WHERE card_id=?`, c.doc, c.id); err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.PreviewDuplicateMerge(ctx, a.ID, b.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.BlockedReasons) != 0 || len(p.Tags) != 3 {
		t.Fatalf("preview %+v", p)
	}
	if _, err = s.MergeDuplicates(ctx, a.ID, b.ID, "", p.StateToken); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err = s.db.QueryRowContext(ctx, `SELECT document FROM card_documents WHERE card_id=?`, a.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, `"extra": {"n":1e100, "x": 1, "x":2}`) {
		t.Fatalf("unknown JSON changed: %s", raw)
	}
}

func TestDuplicateMergeRequiresExistingCover(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.db.ExecContext(ctx, `INSERT INTO assets VALUES ('cover','image/png',1,1)`); err != nil {
		t.Fatal(err)
	}
	a, err := s.CreateCard(ctx, json.RawMessage(`{"name":"A"}`), strptr("cover"), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateCard(ctx, json.RawMessage(`{"name":"A"}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.PreviewDuplicateMerge(ctx, a.ID, b.ID, ""); err == nil {
		t.Fatal("empty cover accepted")
	}
}
