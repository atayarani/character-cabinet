package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLorebookOriginBackfill(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s != nil {
			_ = s.Close()
		}
	})
	card := func(name string) string {
		t.Helper()
		row, err := s.CreateCard(ctx, json.RawMessage(`{"name":"`+name+`"}`), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	const document = `{"name":"Notes","entries":[]}`
	book := func() string {
		t.Helper()
		row, err := s.CreateLorebook(ctx, json.RawMessage(document))
		if err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	link := func(cardID, bookID string) {
		t.Helper()
		raw, _ := json.Marshal(BookLink{ID: bookID})
		if _, err := s.PatchCard(ctx, cardID, CardPatch{Lorebook: raw}); err != nil {
			t.Fatal(err)
		}
	}
	importFile := func(kind, input string) Import {
		t.Helper()
		asset, err := s.PutAsset(ctx, "application/json", strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		in, err := s.Import(ctx, ImportRequest{Kind: kind, Asset: asset.SHA256})
		if err != nil || in.LorebookID == nil {
			t.Fatalf("import failed: %+v %v", in, err)
		}
		return in
	}
	importCard := func(name string) Import {
		return importFile("card", `{"name":"`+name+`","character_book":`+document+`}`)
	}
	check := func(bookID, kind, cardID, title string) {
		t.Helper()
		row, err := s.GetLorebook(ctx, bookID, nil)
		if err != nil {
			t.Fatal(err)
		}
		if kind == "" {
			if row.Origin != nil {
				t.Fatalf("unexpected origin: %+v", row.Origin)
			}
			return
		}
		o := row.Origin
		if o == nil || o.Kind != kind || o.CardTitle != title || (o.CardID == nil) != (cardID == "") || (o.CardID != nil && *o.CardID != cardID) {
			t.Fatalf("unexpected origin: %+v", o)
		}
	}

	imported := importCard("Original card")
	check(*imported.LorebookID, "imported", *imported.CardID, "Original card")
	// Move the original card to another book, then attach the imported book to a different card.
	link(*imported.CardID, book())
	link(card("Different card"), *imported.LorebookID)
	inferred, shared, unlinked := book(), book(), book()
	current := card("Only current link")
	link(current, inferred)
	link(card("First shared link"), shared)
	link(card("Second shared link"), shared)
	standalone := importFile("lorebook", document)
	link(card("Linked standalone"), *standalone.LorebookID)
	deleted := importCard("Deleted before migration")
	if err := s.DeleteCard(ctx, *deleted.CardID); err != nil {
		t.Fatal(err)
	}
	link(card("Links to a deleted card's book"), *deleted.LorebookID)

	// Restore the schema and data to the exact pre-backfill shape.
	if _, err := s.db.Exec(`DROP TABLE conversations; DROP TABLE version_only_lorebooks; DROP TABLE card_version_state; DROP TABLE card_versions; DROP TABLE card_rating_keys; DROP TABLE card_ratings; DROP TABLE presets; DROP INDEX standalone_book_assets; DROP TABLE card_gallery; DROP TABLE lorebook_origins; PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	check(*imported.LorebookID, "imported", *imported.CardID, "Original card")
	check(inferred, "inferred", current, "Only current link")
	for _, id := range []string{shared, unlinked, *standalone.LorebookID, *deleted.LorebookID} {
		check(id, "", "", "")
	}

	link(current, book())
	link(card("New link after migration"), inferred)
	check(inferred, "inferred", current, "Only current link")
	if err := s.DeleteCard(ctx, *imported.CardID); err != nil {
		t.Fatal(err)
	}
	check(*imported.LorebookID, "imported", "", "Original card")
	revision, err := s.ReviseLorebook(ctx, inferred, json.RawMessage(document))
	if err != nil || revision.Revision != 2 || revision.Origin == nil || revision.Origin.Kind != "inferred" {
		t.Fatalf("revision lost origin: %+v %v", revision, err)
	}
}
