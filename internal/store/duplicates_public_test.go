package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/store"
)

func TestScanDuplicatesPublicRepeatedKeys(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	create := func(doc, metadata string) store.Card {
		t.Helper()
		c, err := s.CreateCard(ctx, json.RawMessage(doc), nil, json.RawMessage(metadata))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a := create(`{"name":"A","tags":["x"],"extensions":{"x":1,"x":2}}`, `{"notes":{"x":1,"x":2}}`)
	b := create(`{"name":"A","tags":["y"],"extensions":{"x":1,"x":2}}`, `{"notes":{"x":1,"x":3}}`)
	create(`{"name":"A","tags":["x"],"extensions":{"x":2}}`, `{"notes":{}}`)
	groups, err := s.ScanDuplicates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Pairs) != 1 {
		t.Fatalf("groups: %+v", groups)
	}
	pair := groups[0].Pairs[0]
	if pair.Classification != "near" || !pair.MetadataConflict || (pair.CardIDs != [2]string{a.ID, b.ID} && pair.CardIDs != [2]string{b.ID, a.ID}) {
		t.Fatalf("pair: %+v", pair)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.ScanDuplicates(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled scan: %v", err)
	}
}

func TestScanDuplicatesPublicPairLimit(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < 448; i++ {
		if _, err := s.CreateCard(ctx, json.RawMessage(`{"name":"same"}`), nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	groups, err := s.ScanDuplicates(ctx)
	if !errors.Is(err, store.ErrTooLarge) || groups != nil {
		t.Fatalf("limit: %v %v", groups, err)
	}
}

func TestScanDuplicatesPublicInvalidUnicode(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	create := func(doc, metadata string) {
		t.Helper()
		if _, err := s.CreateCard(ctx, json.RawMessage(doc), nil, json.RawMessage(metadata)); err != nil {
			t.Fatal(err)
		}
	}
	create(`{"name":"value","nested":{"value":"\ud800"}}`, `{}`)
	create(`{"name":"value","nested":{"value":"\ud801"}}`, `{}`)
	create(`{"name":"value","nested":{"value":"�"}}`, `{}`)
	create(`{"name":"key","nested":{"\ud800":1}}`, `{}`)
	create(`{"name":"key","nested":{"\ud801":1}}`, `{}`)
	create(`{"name":"metadata"}`, `{"nested":{"value":"\ud800"}}`)
	create(`{"name":"metadata"}`, `{"nested":{"value":"\ud801"}}`)
	create(`{"name":"valid","nested":{"value":"\ud83d\ude00"}}`, `{}`)
	create(`{"name":"valid","nested":{"value":"😀"}}`, `{}`)
	groups, err := s.ScanDuplicates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 {
		t.Fatalf("groups: %+v", groups)
	}
	conflicts := 0
	for _, group := range groups {
		if len(group.Pairs) != 1 || group.Pairs[0].Classification != "exact" {
			t.Fatalf("pair: %+v", group)
		}
		if group.Pairs[0].MetadataConflict {
			conflicts++
		}
	}
	if conflicts != 1 {
		t.Fatalf("expected one metadata conflict: %+v", groups)
	}
}

func TestScanDuplicatesPublicMemoryLimit(t *testing.T) {
	for _, metadata := range []bool{false, true} {
		t.Run(fmt.Sprintf("retained_candidates_metadata=%v", metadata), func(t *testing.T) {
			ctx := context.Background()
			s, err := store.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			padding := strings.Repeat("x", 3<<20)
			for i := 0; i < 12; i++ {
				doc := `{"name":"duplicate-candidate"}`
				var private json.RawMessage
				if metadata {
					private = json.RawMessage(fmt.Sprintf(`{"notes":"%s-%d"}`, padding, i))
				} else {
					doc = fmt.Sprintf(`{"name":"duplicate-candidate","tags":["t-%d"],"extension":"%s"}`, i, padding)
				}
				if _, err := s.CreateCard(ctx, json.RawMessage(doc), nil, private); err != nil {
					t.Fatal(err)
				}
			}
			groups, err := s.ScanDuplicates(ctx)
			if !errors.Is(err, store.ErrTooLarge) || groups != nil {
				t.Fatalf("memory limit: %v %v", groups, err)
			}
		})
	}
}
