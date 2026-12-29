package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

func seedRealisticCards(t *testing.T, s *Store, count, padBytes int) {
	t.Helper()
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	cardStmt, err := tx.Prepare(`INSERT INTO cards (id, title, cover_asset, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		t.Fatal(err)
	}
	defer cardStmt.Close()
	docStmt, err := tx.Prepare(`INSERT INTO card_documents (card_id, document) VALUES (?, ?)`)
	if err != nil {
		t.Fatal(err)
	}
	defer docStmt.Close()
	metaStmt, err := tx.Prepare(`INSERT INTO card_metadata (card_id, document) VALUES (?, ?)`)
	if err != nil {
		t.Fatal(err)
	}
	defer metaStmt.Close()
	pad := strings.Repeat("The harbor lantern sways above dark stone piers. ", padBytes/48+1)
	if len(pad) > padBytes {
		pad = pad[:padBytes]
	}
	tags := `["fantasy","mystery","slice of life","slow burn","adventure","coastal","magic","detective","ensemble","atmospheric","modern","drama","friendship","humor","quest","guild","urban","lore","dialogue","original"]`
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("card-%05d", i)
		title := fmt.Sprintf("Character %05d", i)
		if _, err := cardStmt.Exec(id, title, nil, int64(1700000000000+i), int64(1700000000000+i)); err != nil {
			t.Fatal(err)
		}
		doc := fmt.Sprintf(`{"spec":"chara_card_v2","spec_version":"2.0","data":{"name":%q,"description":"Card %d %s","personality":"Curious, observant, dry humor.","scenario":"A quiet town beside the bay.","first_mes":"Hello from card %d. The rain finally stopped.","alternate_greetings":["Second hello %d.","Third hello %d."],"mes_example":"<START>\n{{user}}: Hi\n{{char}}: Welcome to %d.","creator_notes":"Synthetic fixture note %d.","system_prompt":"","post_history_instructions":"","creator":"Fixture Author","character_version":"1.0","tags":%s,"extensions":{"fixture_id":%d}}}`,
			title, i, pad, i, i, i, i, i, tags, i)
		if _, err := docStmt.Exec(id, doc); err != nil {
			t.Fatal(err)
		}
		meta := fmt.Sprintf(`{"importSource":"url","importSourceUrl":"https://example.test/cards/%d","sourceFileName":"card-%d.png"}`, i, i)
		if _, err := metaStmt.Exec(id, meta); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestScanDuplicatesCapacityAndResponseLimit(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	seedRealisticCards(t, s, 1600, 17500)

	// Add synthetic Tammy Weller near-duplicate pair so the 1,300+ library returns real results.
	if _, err := s.CreateCard(ctx, json.RawMessage(`{"spec":"chara_card_v2","data":{"name":"Tammy Weller","description":"Same","tags":["t1","t2"]}}`), nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateCard(ctx, json.RawMessage(`{"spec":"chara_card_v2","data":{"name":"Tammy Weller","description":"Same","tags":["t1","t2","t3"]}}`), nil, nil); err != nil {
		t.Fatal(err)
	}

	var beforeChanges int
	if err := s.db.QueryRowContext(ctx, `SELECT total_changes()`).Scan(&beforeChanges); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	groups, err := s.ScanDuplicates(ctx)
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("1,602-card realistic scan failed: %v", err)
	}
	var afterChanges int
	if err := s.db.QueryRowContext(ctx, `SELECT total_changes()`).Scan(&afterChanges); err != nil {
		t.Fatal(err)
	}
	if beforeChanges != afterChanges {
		t.Fatalf("scan modified database: %d -> %d", beforeChanges, afterChanges)
	}
	encoded, err := json.Marshal(groups)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Pairs) != 1 || groups[0].Pairs[0].Classification != "near" {
		t.Fatalf("unexpected groups: %+v", groups)
	}
	if len(encoded) > MaxDuplicateResponseBytes {
		t.Fatalf("response exceeded client limit: %d", len(encoded))
	}
	t.Logf("1602 realistic cards (~28 MiB raw): response=%d bytes, elapsed=%v, heapInuse=%d MiB", len(encoded), elapsed, after.HeapInuse/(1<<20))

	// A 447-card group with 128-byte IDs stays under 100,000 pairs but exceeds the 16 MiB JSON client cap.
	longCards := make([]duplicateCard, 447)
	for i := range longCards {
		longCards[i] = duplicateCard{id: fmt.Sprintf("%0128d", i), document: "{}"}
	}
	if groups, err := duplicateGroups(ctx, map[string][]duplicateCard{"same": longCards}, []string{"same"}); !errors.Is(err, ErrTooLarge) || groups != nil {
		t.Fatalf("expected ErrTooLarge for >16 MiB JSON response, got groups=%d err=%v", len(groups), err)
	}
}
