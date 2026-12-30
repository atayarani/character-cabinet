package desktop_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"

	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/store"
)

func TestDesktopExportWorkingAPNGAndPinnedLorebook(t *testing.T) {
	library, client, _ := desktopFixture(t)
	ctx := t.Context()
	base, err := base64.StdEncoding.DecodeString(testAPNG)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("tEXtchara\x00" + `{"name":"Original","character_book":{"name":"Pinned lore","entries":[{"content":"Original lore"}]}}`)
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(payload)-4))
	chunk = append(chunk, payload...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(payload))
	original := append(append(bytes.Clone(base[:len(base)-12]), chunk...), base[len(base)-12:]...)
	asset, err := client.PutAsset(ctx, "image/png", bytes.NewReader(original))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := client.Import(ctx, store.ImportRequest{Kind: "card", Asset: asset.SHA256, Source: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.PatchCard(ctx, *receipt.CardID, store.CardPatch{
		Document: json.RawMessage(`{"char_name":"Working card","custom":{"keep":true}}`),
		Metadata: json.RawMessage(`{"privateNote":"Do not export"}`),
	}); err != nil {
		t.Fatal(err)
	}
	beforePath := filepath.Join(t.TempDir(), "before-rating.png")
	if err := desktop.ExportCardPNG(ctx, client, *receipt.CardID, beforePath); err != nil {
		t.Fatal(err)
	}
	beforeRating, err := os.ReadFile(beforePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.SetCardRating(ctx, *receipt.CardID, "like", ""); err != nil {
		t.Fatal(err)
	}
	afterPath := filepath.Join(t.TempDir(), "after-rating.png")
	if err := desktop.ExportCardPNG(ctx, client, *receipt.CardID, afterPath); err != nil {
		t.Fatal(err)
	}
	afterRating, err := os.ReadFile(afterPath)
	if err != nil || !bytes.Equal(beforeRating, afterRating) {
		t.Fatalf("rating changed exported PNG bytes: %v", err)
	}
	draft, err := library.SaveLorebookDraft(ctx, *receipt.LorebookID, `{"name":"New lore","entries":[],"external_id":9007199254740993}`, 1)
	if err != nil || draft.Revision != 2 {
		t.Fatalf("could not save lorebook draft: %+v, %v", draft, err)
	}
	draft, err = library.ReadLorebookDraft(ctx, draft.ID, &draft.Revision)
	if err != nil || !bytes.Contains([]byte(draft.Text), []byte(`9007199254740993`)) {
		t.Fatalf("lorebook editor changed the JSON number: %+v, %v", draft, err)
	}
	books, err := library.ListLorebooks(ctx, 25, 0)
	if err != nil || len(books) != 1 || books[0].Revision != 2 {
		t.Fatalf("latest revision not listed: %v, %v", books, err)
	}
	path := filepath.Join(t.TempDir(), "export.png")
	if err := desktop.ExportCardPNG(ctx, client, *receipt.CardID, path); err != nil {
		t.Fatal(err)
	}
	exported, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(exported, base[:len(base)-12]) || !bytes.HasSuffix(exported, base[len(base)-12:]) {
		t.Fatal("export changed the APNG animation chunks")
	}
	if bytes.Count(exported, []byte("tEXtchara\x00")) != 1 || bytes.Count(exported, []byte("tEXtccv3\x00")) != 1 || bytes.Contains(exported, payload) {
		t.Fatal("export did not replace both card metadata chunks")
	}
	results := desktop.ImportFiles(ctx, client, "card", []string{path})
	if len(results) != 1 || results[0].ID == "" || results[0].Error != "" {
		t.Fatalf("cannot import exported card: %+v", results)
	}
	card, err := library.GetCard(ctx, results[0].ID)
	if err != nil || card.Title != "Working card" || len(card.Metadata) != 0 || card.Lorebook == nil || !bytes.Contains(card.Document, []byte(`"custom":{"keep":true}`)) || bytes.Contains(card.Document, []byte("rating")) || bytes.Contains(exported, []byte("rating")) {
		t.Fatalf("export lost working fields or included private metadata or rating: %+v, %v", card, err)
	}
	book, err := library.GetLorebook(ctx, card.Lorebook.ID, &card.Lorebook.Revision)
	if err != nil || book.Title != "Pinned lore" {
		t.Fatalf("export did not use the pinned revision: %+v, %v", book, err)
	}
}
