package desktop_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/store"
)

func TestDesktopImportsSelectedFiles(t *testing.T) {
	library, client, db := desktopFixture(t)
	ctx := t.Context()
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	jsonCard := []byte(" {\n \"data\": {\"name\":\"Paper card\"}}\n")
	base, err := base64.StdEncoding.DecodeString(testAPNG)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("tEXtchara\x00" + `{"name":"Animated card","character_book":{"name":"Attached to the original","entries":[]}}`)
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(payload)-4))
	chunk = append(chunk, payload...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(payload))
	// Insert a chara chunk before IEND without changing the animation chunks.
	apngCard := append(append(bytes.Clone(base[:len(base)-12]), chunk...), base[len(base)-12:]...)

	paths := []string{
		write("paper.json", jsonCard),
		write("no-card-data.png", base),
		write("animated.APNG", apngCard),
		write("not-a-card.txt", jsonCard),
	}
	if results := desktop.ImportFiles(ctx, client, "card", nil); len(results) != 0 {
		t.Fatalf("a canceled picker returned imports: %+v", results)
	}
	results := desktop.ImportFiles(ctx, client, "card", paths)
	if len(results) != 4 || results[0].ID == "" || results[2].ID == "" ||
		results[1].ID != "" || results[1].Error == "" || results[3].ID != "" || results[3].Error == "" {
		t.Fatalf("expected two successful imports and two per-file errors: %+v", results)
	}
	cards, err := library.ListCards(ctx, 20, 0)
	if err != nil || len(cards) != 2 {
		t.Fatalf("unexpected cards after import: %v, %v", cards, err)
	}
	for index, original := range map[int][]byte{0: jsonCard, 2: apngCard} {
		result := results[index]
		history, err := db.ListImports(ctx, result.ID, 20, 0)
		if err != nil || len(history) != 1 || string(history[0].Source) != `{"filename":"`+filepath.Base(paths[index])+`"}` {
			t.Fatalf("import history or source filename missing: %+v, %v", history, err)
		}
		_, stream, err := client.OpenAsset(ctx, history[0].Asset)
		if err != nil {
			t.Fatal(err)
		}
		recovered, err := io.ReadAll(stream)
		_ = stream.Close()
		if err != nil || !bytes.Equal(original, recovered) {
			t.Fatal("an imported asset did not retain its original bytes")
		}
	}
	card, err := library.GetCard(ctx, results[2].ID)
	if err != nil || card.Title != "Animated card" || card.CoverAsset == nil ||
		card.Lorebook == nil || card.Lorebook.PinnedRevision == nil || *card.Lorebook.PinnedRevision != 1 {
		t.Fatalf("APNG card lost its cover or embedded lorebook: %+v, %v", card, err)
	}

	standalone := []byte(" {\n \"name\":\"Harbor Lore\", \"entries\":{\"0\":{\"comment\":\"The docks\",\"content\":\"Ships arrive at dawn.\"}}}\n")
	bookPaths := []string{
		write("world-info.JSON", standalone),
		paths[0],
		paths[2],
		write("portable.json", []byte(`{"name":"Portable Lore","entries":[{"name":"Roads","content":"A road leads inland."}]}`)),
	}
	books := desktop.ImportFiles(ctx, client, "lorebook", bookPaths)
	if len(books) != 4 || books[0].ID == "" || books[3].ID == "" ||
		books[1].ID != "" || books[1].Error == "" || books[2].ID != "" || books[2].Error == "" {
		t.Fatalf("expected both lorebook formats and errors for non-lorebook files: %+v", books)
	}
	book, err := library.GetLorebook(ctx, books[0].ID, nil)
	if err != nil || book.Title != "Harbor Lore" || book.Revision != 1 || !bytes.Contains(book.Document, []byte("Ships arrive at dawn.")) {
		t.Fatalf("standalone lorebook not available: %+v, %v", book, err)
	}
	history, err := db.ListImports(ctx, "", 20, 0)
	if err != nil || len(history) != 4 {
		t.Fatalf("expected four import records: %+v, %v", history, err)
	}
	index := slices.IndexFunc(history, func(receipt store.Import) bool {
		return receipt.LorebookID != nil && *receipt.LorebookID == book.ID
	})
	if index < 0 {
		t.Fatal("standalone lorebook import record missing")
	}
	receipt := history[index]
	if receipt.Kind != "lorebook" || receipt.CardID != nil || string(receipt.Source) != `{"filename":"world-info.JSON"}` {
		t.Fatalf("standalone import must have no card link: %+v", receipt)
	}
	_, stream, err := client.OpenAsset(ctx, receipt.Asset)
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := io.ReadAll(stream)
	_ = stream.Close()
	if err != nil || !bytes.Equal(recovered, standalone) {
		t.Fatal("standalone import changed source bytes")
	}
	cards, err = library.ListCards(ctx, 20, 0)
	if err != nil || len(cards) != 2 {
		t.Fatalf("standalone imports changed the card count: %+v, %v", cards, err)
	}
}
