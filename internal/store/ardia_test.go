package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

func TestArdiaCopyPreservesIDAssetsAndWorkingLore(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	asset, err := s.PutAsset(ctx, "image/apng", bytes.NewReader(apng(0, "Original art metadata")))
	if err != nil {
		t.Fatal(err)
	}
	const sourceID = "6bd56507-008a-4b31-8b01-0bfeed6032a7"
	in := ArdiaCardCopy{
		Document:   json.RawMessage(`{"spec":"chara_card_v2","data":{"name":"Working name","tags":["fog"],"character_book":{"name":"Edited lore","entries":[]}}}`),
		CoverAsset: &asset.SHA256,
		ImportedAt: 1700000000000,
		UpdatedAt:  1700000000001,
		Metadata:   json.RawMessage(`{"privateNote":"private legacy note","instanceFingerprint":"test","importSourceUrl":"https://botbooru.com/character/123"}`),
	}
	first, err := s.CopyArdiaCard(ctx, sourceID, in)
	if err != nil || first.Status != "copied" || first.CardID != sourceID || first.CoverAsset == nil || *first.CoverAsset != asset.SHA256 {
		t.Fatalf("copy: %+v %v", first, err)
	}
	card, err := s.GetCard(ctx, sourceID)
	if err != nil || card.Title != "Working name" || card.CreatedAt != in.ImportedAt || card.UpdatedAt != in.UpdatedAt ||
		card.Lorebook == nil || card.Lorebook.PinnedRevision == nil || *card.Lorebook.PinnedRevision != 1 ||
		bytes.Contains(card.Document, []byte("private legacy note")) {
		t.Fatalf("migrated card: %+v %v", card, err)
	}
	book, err := s.GetLorebook(ctx, card.Lorebook.ID, card.Lorebook.PinnedRevision)
	if err != nil || book.Title != "Edited lore" {
		t.Fatalf("expected working lore, not the old embedded art metadata: %+v %v", book, err)
	}
	receipt, err := s.GetArdiaReceipt(ctx, sourceID)
	if err != nil || receipt.CardID == nil || *receipt.CardID != sourceID ||
		!bytes.Contains(receipt.Metadata, []byte("private legacy note")) {
		t.Fatalf("expected private legacy metadata in separate receipt: %+v %v", receipt, err)
	}

	if _, err := s.PatchCard(ctx, sourceID, CardPatch{Document: json.RawMessage(`{"name":"Existing app edit"}`)}); err != nil {
		t.Fatal(err)
	}
	again, err := s.CopyArdiaCard(ctx, sourceID, in)
	if err != nil || again.Status != "already_copied" {
		t.Fatalf("expected idempotent copy: %+v %v", again, err)
	}
	card, err = s.GetCard(ctx, sourceID)
	if err != nil || card.Title != "Existing app edit" {
		t.Fatalf("retry should not overwrite an app edit: %+v %v", card, err)
	}
	all, err := s.ListLorebooks(ctx, 10, 0)
	if err != nil || len(all) != 1 {
		t.Fatalf("retry duplicated lore: %+v %v", all, err)
	}
	changed := in
	changed.Document = json.RawMessage(`{"name":"Conflicting browser edit"}`)
	if _, err := s.CopyArdiaCard(ctx, sourceID, changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed source should cause a conflict, got %v", err)
	}
	if err := s.DeleteCard(ctx, sourceID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CopyArdiaCard(ctx, sourceID, in); !errors.Is(err, ErrConflict) {
		t.Fatalf("retry should not resurrect a deleted card, got %v", err)
	}
}

func TestUpgradeV1KeepsExistingCardsAndEnablesCopy(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, "library.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`
		INSERT INTO cards VALUES ('existing', 'Existing card', NULL, 111, 222);
		INSERT INTO card_documents VALUES ('existing', '{"name":"Existing card"}');
	`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	card, err := s.GetCard(ctx, "existing")
	if err != nil || card.Title != "Existing card" || card.CreatedAt != 111 {
		t.Fatalf("upgrade changed v1 card: %+v %v", card, err)
	}
	if _, err := s.CopyArdiaCard(ctx, "new-ardia-card", ArdiaCardCopy{
		ImportedAt: 1, UpdatedAt: 2, Document: json.RawMessage(`{"name":"Copied card"}`), Metadata: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
}
