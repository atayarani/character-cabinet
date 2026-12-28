package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestScanDuplicates(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	create := func(doc, metadata string) Card {
		t.Helper()
		var m json.RawMessage
		if metadata != "" {
			m = json.RawMessage(metadata)
		}
		c, err := s.CreateCard(ctx, json.RawMessage(doc), nil, m)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a := create(`{"data":{"name":"Tammy","tags":["a"],"extensions":{"n":9007199254740993}}}`, `{"notes":"same"}`)
	b := create(`{"data":{"extensions":{"n":9007199254740993},"tags":["a"],"name":"Tammy"}}`, `{"notes":"same"}`)
	c := create(`{"data":{"name":"Tammy","tags":["a","b"],"extensions":{"n":9007199254740993}}}`, `{"notes":"different"}`)
	create(`{"data":{"name":"Tammy","tags":["a"],"extensions":{"n":9007199254740992}}}`, "")
	create(`{"data":{"name":"Tammy","tags":["a"],"extensions":{"n":9007199254740993},"first_mes":"different"}}`, "")
	create(`{"data":{"name":"Tammy","tags":["a"],"extensions":{"n":9007199254740993}},"tags":["not ignored"]}`, "")
	for _, stmt := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO assets VALUES ('cover', 'image/png', 1, 1)`, nil},
		{`UPDATE cards SET cover_asset='cover' WHERE id=?`, []any{c.ID}},
		{`INSERT INTO lorebooks VALUES ('book', 1)`, nil},
		{`INSERT INTO lorebook_revisions VALUES ('book', 1, 'book', '{}', 1)`, nil},
		{`INSERT INTO card_lorebooks VALUES (?, 'book', NULL)`, []any{b.ID}},
		{`INSERT INTO card_lorebooks VALUES (?, 'book', 1)`, []any{c.ID}},
	} {
		if _, err := s.db.ExecContext(ctx, stmt.query, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}

	var before, after int
	if err := s.db.QueryRowContext(ctx, `SELECT total_changes()`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	groups, err := s.ScanDuplicates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT total_changes()`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("scan wrote to database: %d -> %d", before, after)
	}
	if len(groups) != 1 || len(groups[0].CardIDs) != 3 || len(groups[0].Pairs) != 3 {
		t.Fatalf("unexpected groups: %+v", groups)
	}
	pairs := map[string]DuplicatePair{}
	for _, pair := range groups[0].Pairs {
		pairs[pair.CardIDs[0]+":"+pair.CardIDs[1]] = pair
	}
	pair := func(x, y string) DuplicatePair {
		if x > y {
			x, y = y, x
		}
		return pairs[x+":"+y]
	}
	if p := pair(a.ID, b.ID); p.Classification != "exact" || p.MetadataConflict || !p.LorebookConflict {
		t.Fatalf("exact pair: %+v", p)
	}
	if p := pair(b.ID, c.ID); p.Classification != "near" || !p.MetadataConflict || !p.LorebookConflict {
		t.Fatalf("near pair: %+v", p)
	}
	if p := pair(a.ID, c.ID); p.Classification != "near" || !p.MetadataConflict || !p.LorebookConflict {
		t.Fatalf("near pair: %+v", p)
	}
}

func TestDuplicateCanonicalRepeatedKeys(t *testing.T) {
	cases := []struct {
		a, b  string
		equal bool
	}{
		{`{"name":"a","nested":{"x":1,"x":2}}`, `{"nested":{"x":1,"x":2},"name":"a"}`, true},
		{`{"name":"a","nested":{"x":1,"x":2}}`, `{"name":"a","nested":{"x":2}}`, false},
		{`{"name":"a","nested":{"x":1,"x":2}}`, `{"name":"a","nested":{"x":2,"x":1}}`, false},
		{`{"name":"a","tags":[1],"tags":[2]}`, `{"name":"a","tags":[3],"tags":[2]}`, false},
		{`{"data":{"name":"a","tags":[1]},"data":{"name":"b"}}`, `{"data":{"name":"a","tags":[2]},"data":{"name":"b"}}`, false},
		{`{"data":{"name":"a","tags":[1]},"other":{"tags":[1]}}`, `{"data":{"name":"a","tags":[2]},"other":{"tags":[1]}}`, true},
		{`{"data":{"name":"a","tags":[1]},"other":{"tags":[1]}}`, `{"data":{"name":"a","tags":[2]},"other":{"tags":[2]}}`, false},
	}
	for _, tc := range cases {
		a, err := duplicateCanonical(tc.a, true)
		if err != nil {
			t.Fatal(err)
		}
		b, err := duplicateCanonical(tc.b, true)
		if err != nil {
			t.Fatal(err)
		}
		if (a == b) != tc.equal {
			t.Errorf("comparison: %s / %s", a, b)
		}
	}
}

type cancelAfterChecks struct {
	context.Context
	remaining int
}

func (c *cancelAfterChecks) Err() error {
	c.remaining--
	if c.remaining <= 0 {
		return context.Canceled
	}
	return nil
}

func TestDuplicateGroupsLimitsAndCancellation(t *testing.T) {
	cards := make([]duplicateCard, 448)
	if groups, err := duplicateGroups(context.Background(), map[string][]duplicateCard{"a": cards}, []string{"a"}); !errors.Is(err, ErrTooLarge) || groups != nil {
		t.Fatalf("limit: %v %v", groups, err)
	}
	ctx := &cancelAfterChecks{Context: context.Background(), remaining: 5}
	if groups, err := duplicateGroups(ctx, map[string][]duplicateCard{"a": cards[:10]}, []string{"a"}); !errors.Is(err, context.Canceled) || groups != nil {
		t.Fatalf("cancellation: %v %v", groups, err)
	}
	// The limit applies across groups, not only within one group.
	if groups, err := duplicateGroups(context.Background(), map[string][]duplicateCard{"a": cards[:320], "b": cards[:320]}, []string{"a", "b"}); !errors.Is(err, ErrTooLarge) || groups != nil {
		t.Fatalf("total limit: %v %v", groups, err)
	}
}

func TestDuplicateLossyUnicode(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		lossy bool
	}{
		{`"\ud800"`, true},
		{`"\ud801"`, true},
		{`"\udc00"`, true},
		{`"\ud800\ud800"`, true},
		{`"\ud800\udc00"`, false},
		{`"\\ud800"`, false},
		{"\"\xff\"", true},
	} {
		if got := duplicateLossyUnicode(tc.raw); got != tc.lossy {
			t.Errorf("%q: got %v", tc.raw, got)
		}
	}
}
