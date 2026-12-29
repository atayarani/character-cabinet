package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestDuplicateMergePreviewLorebook(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name, survivorBook, otherBook string
		survivorPin, otherPin         *int64
		wantBook                      string
		wantPin                       *int64
		wantRevision                  int64
		blocked                       bool
	}{
		{name: "none"},
		{name: "other pinned", otherBook: "book", otherPin: revisionPtr(1), wantBook: "book", wantPin: revisionPtr(1), wantRevision: 1},
		{name: "survivor latest", survivorBook: "book", wantBook: "book", wantRevision: 2},
		{name: "compatible links", survivorBook: "book", otherBook: "book", wantBook: "book", wantRevision: 2},
		{name: "conflicting links", survivorBook: "book", otherBook: "other", wantBook: "book", wantRevision: 2, blocked: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			a, err := s.CreateCard(ctx, json.RawMessage(`{"name":"A"}`), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			b, err := s.CreateCard(ctx, json.RawMessage(`{"name":"A"}`), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			exec := func(q string, args ...any) {
				t.Helper()
				if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO lorebooks VALUES ('book',1),('other',1)`)
			exec(`INSERT INTO lorebook_revisions VALUES ('book',1,'one','{}',1),('book',2,'two','{}',2),('other',1,'other','{}',1)`)
			if tc.survivorBook != "" {
				exec(`INSERT INTO card_lorebooks VALUES (?,?,?)`, a.ID, tc.survivorBook, tc.survivorPin)
			}
			if tc.otherBook != "" {
				exec(`INSERT INTO card_lorebooks VALUES (?,?,?)`, b.ID, tc.otherBook, tc.otherPin)
			}
			p, err := s.PreviewDuplicateMerge(ctx, a.ID, b.ID, "")
			if err != nil {
				t.Fatal(err)
			}
			var want *ResolvedBookLink
			if tc.wantBook != "" {
				want = &ResolvedBookLink{BookLink: BookLink{ID: tc.wantBook, PinnedRevision: tc.wantPin}, Revision: tc.wantRevision}
			}
			if !reflect.DeepEqual(p.Lorebook, want) {
				t.Fatalf("lorebook: got %+v, want %+v", p.Lorebook, want)
			}
			if (len(p.BlockedReasons) > 0) != tc.blocked {
				t.Fatalf("blocked reasons: %v", p.BlockedReasons)
			}
			encoded, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantBook == "" && !strings.Contains(string(encoded), `"lorebook":null`) {
				t.Fatalf("missing null lorebook: %s", encoded)
			}
			if tc.blocked {
				return
			}
			if tc.name == "survivor latest" {
				exec(`INSERT INTO lorebook_revisions VALUES ('book',3,'three','{}',3)`)
				if _, err = s.MergeDuplicates(ctx, a.ID, b.ID, "", p.StateToken); !errors.Is(err, ErrConflict) {
					t.Fatalf("expected stale revision conflict: %v", err)
				}
				p, err = s.PreviewDuplicateMerge(ctx, a.ID, b.ID, "")
				if err != nil {
					t.Fatal(err)
				}
				if p.Lorebook.Revision != 3 {
					t.Fatalf("latest revision: %+v", p.Lorebook)
				}
			}
			result, err := s.MergeDuplicates(ctx, a.ID, b.ID, "", p.StateToken)
			if err != nil {
				t.Fatal(err)
			}
			card, err := s.GetCard(ctx, a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(result.Lorebook, card.Lorebook) {
				t.Fatalf("result %+v differs from card %+v", result.Lorebook, card.Lorebook)
			}
		})
	}
}

func revisionPtr(n int64) *int64 { return &n }
