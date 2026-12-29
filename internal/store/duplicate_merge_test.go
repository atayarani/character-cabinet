package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestDuplicateMerge(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, asset := range []string{"a", "b", "g"} {
		exec(`INSERT INTO assets VALUES (?, 'image/png', 1, 1)`, asset)
	}
	a, err := s.CreateCard(ctx, json.RawMessage(`{"name":"Tammy","tags":["One"]}`), strptr("a"), json.RawMessage(`{"notes":"same"}`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateCard(ctx, json.RawMessage(`{"name":"Tammy","tags":["one","Two"]}`), strptr("b"), json.RawMessage(`{"notes":"same"}`))
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO card_gallery(card_id,asset) VALUES (?, 'g'), (?, 'g')`, a.ID, b.ID)
	exec(`INSERT INTO imports VALUES ('receipt','image','b',?,NULL,NULL,'{}',1)`, b.ID)
	exec(`INSERT INTO lorebooks VALUES ('book',1)`)
	exec(`INSERT INTO lorebook_revisions VALUES ('book',1,'book','{}',1)`)
	exec(`INSERT INTO lorebook_origins VALUES ('book',?,'Original','imported')`, b.ID)
	exec(`INSERT INTO card_lorebooks VALUES (?,'book',1)`, b.ID)
	p, err := s.PreviewDuplicateMerge(ctx, a.ID, b.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.BlockedReasons) != 0 || !reflect.DeepEqual(p.Tags, []string{"One", "Two"}) || !reflect.DeepEqual(p.GalleryAssets, []string{"g", "b"}) || p.ImportCount != 1 {
		t.Fatalf("preview: %+v", p)
	}
	if p.StateToken == "" || p.PairStateToken == "" || p.StateToken == p.PairStateToken {
		t.Fatalf("invalid preview tokens: %+v", p)
	}
	if _, err := s.MergeDuplicates(ctx, a.ID, b.ID, "a", p.PairStateToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected pair token rejection: %v", err)
	}
	for _, selection := range []struct{ survivor, other, cover string }{
		{a.ID, b.ID, "b"}, {b.ID, a.ID, "a"}, {b.ID, a.ID, "b"},
	} {
		other, err := s.PreviewDuplicateMerge(ctx, selection.survivor, selection.other, selection.cover)
		if err != nil {
			t.Fatal(err)
		}
		if other.PairStateToken != p.PairStateToken || other.StateToken == p.StateToken {
			t.Fatalf("selection tokens: %+v, original: %+v", other, p)
		}
		if _, err := s.MergeDuplicates(ctx, selection.survivor, selection.other, selection.cover, p.StateToken); !errors.Is(err, ErrConflict) {
			t.Fatalf("expected selection conflict: %v", err)
		}
		for _, id := range []string{a.ID, b.ID} {
			if _, err := s.GetCard(ctx, id); err != nil {
				t.Fatalf("card changed after rejected merge: %v", err)
			}
		}
	}
	exec(`UPDATE lorebook_origins SET card_title='Changed' WHERE lorebook_id='book'`)
	if _, err = s.MergeDuplicates(ctx, a.ID, b.ID, "a", p.StateToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected stale conflict: %v", err)
	}
	previousPairToken := p.PairStateToken
	p, err = s.PreviewDuplicateMerge(ctx, a.ID, b.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	if p.PairStateToken == previousPairToken {
		t.Fatal("pair token did not change with lorebook origin")
	}
	exec(`UPDATE lorebook_revisions SET document='{"changed":true}' WHERE lorebook_id='book' AND revision=1`)
	if _, err = s.MergeDuplicates(ctx, a.ID, b.ID, "a", p.StateToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected stale revision conflict: %v", err)
	}
	p, err = s.PreviewDuplicateMerge(ctx, a.ID, b.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = s.MergeDuplicates(cancelled, a.ID, b.ID, "a", p.StateToken); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	if _, err = s.GetCard(ctx, b.ID); err != nil {
		t.Fatalf("cancelled merge removed card: %v", err)
	}
	exec(`CREATE TRIGGER fail_merge BEFORE DELETE ON cards BEGIN SELECT RAISE(ABORT,'test failure'); END`)
	if _, err = s.MergeDuplicates(ctx, a.ID, b.ID, "a", p.StateToken); err == nil {
		t.Fatal("expected rollback")
	}
	exec(`DROP TRIGGER fail_merge`)
	if _, err = s.GetCard(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	var owner string
	if err = s.db.QueryRowContext(ctx, `SELECT card_id FROM imports WHERE id='receipt'`).Scan(&owner); err != nil || owner != b.ID {
		t.Fatalf("rollback owner %s %v", owner, err)
	}
	if _, err = s.MergeDuplicates(ctx, a.ID, b.ID, "a", p.StateToken); err != nil {
		t.Fatal(err)
	}
	c, err := s.GetCard(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.Tags, []string{"One", "Two"}) || !reflect.DeepEqual(c.GalleryAssets, []string{"g", "b"}) || c.Lorebook == nil {
		t.Fatalf("card: %+v", c)
	}
	if _, err = s.GetCard(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed card: %v", err)
	}
	for _, q := range []string{`SELECT card_id FROM imports WHERE id='receipt'`, `SELECT card_id FROM lorebook_origins WHERE lorebook_id='book'`} {
		if err = s.db.QueryRowContext(ctx, q).Scan(&owner); err != nil || owner != a.ID {
			t.Fatalf("owner %s %v", owner, err)
		}
	}
}

func TestDuplicateMergeConflictsAndArdiaReceipt(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	copy := ArdiaCardCopy{Document: json.RawMessage(`{"name":"Same","tags":["tag"]}`), ImportedAt: 1, UpdatedAt: 1, Metadata: json.RawMessage(`{"notes":"same"}`)}
	if _, err = s.CopyArdiaCard(ctx, "first", copy); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CopyArdiaCard(ctx, "second", copy); err != nil {
		t.Fatal(err)
	}
	p, err := s.PreviewDuplicateMerge(ctx, "first", "second", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.BlockedReasons) == 0 {
		t.Fatal("expected receipt conflict")
	}
	if _, err = s.MergeDuplicates(ctx, "first", "second", "", p.StateToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected conflict: %v", err)
	}
	if _, err = s.db.ExecContext(ctx, `DELETE FROM ardia_copies WHERE source_id='first'`); err != nil {
		t.Fatal(err)
	}
	p, err = s.PreviewDuplicateMerge(ctx, "first", "second", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.MergeDuplicates(ctx, "first", "second", "", p.StateToken); err != nil {
		t.Fatal(err)
	}
	result, err := s.CopyArdiaCard(ctx, "second", copy)
	if err != nil || result.CardID != "first" || result.Status != "already_copied" {
		t.Fatalf("receipt: %+v %v", result, err)
	}
}

func strptr(s string) *string { return &s }
