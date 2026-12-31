package desktop_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

func readCharXMore(t *testing.T, path string) map[string][]byte {
	t.Helper()
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	files := make(map[string][]byte)
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		closeErr := r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if closeErr != nil {
			t.Fatal(closeErr)
		}
		if _, exists := files[f.Name]; exists {
			t.Fatalf("duplicate entry %q", f.Name)
		}
		files[f.Name] = data
	}
	return files
}

func TestCharXReadOnlyLorebookAndPrivateMetadata(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	library, client, _ := desktopFixture(t)
	ctx := t.Context()
	book, err := library.CreateLorebook(ctx, json.RawMessage(`{"name":"First revision","entries":[{"content":"old lore"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	cards := make([]store.Card, 2)
	for i := range cards {
		cards[i], err = library.CreateCard(ctx, libraryclient.NewCard{Document: json.RawMessage(`{"name":"Card","description":"Working text"}`)})
		if err != nil {
			t.Fatal(err)
		}
		link := store.BookLink{ID: book.ID}
		if i == 0 {
			link.PinnedRevision = &book.Revision
		}
		raw, err := json.Marshal(link)
		if err != nil {
			t.Fatal(err)
		}
		cards[i], err = library.PatchCard(ctx, cards[i].ID, store.CardPatch{Lorebook: raw})
		if err != nil {
			t.Fatal(err)
		}
	}
	revised, err := library.ReviseLorebook(ctx, book.ID, json.RawMessage(`{"name":"Second revision","entries":[{"content":"new lore"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if revised.Revision == book.Revision {
		t.Fatal("lorebook revision did not change")
	}
	for i, card := range cards {
		t.Run([]string{"pinned", "follow_latest"}[i], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "card.charx")
			if err := desktop.ExportCardCharX(ctx, client.ReadOnly(), card.ID, path); err != nil {
				t.Fatal(err)
			}
			baseline := readCharXMore(t, path)
			want, unwanted := "old lore", "new lore"
			if i == 1 {
				want, unwanted = unwanted, want
			}
			if !bytes.Contains(baseline["card.json"], []byte(want)) || bytes.Contains(baseline["card.json"], []byte(unwanted)) {
				t.Fatalf("wrong lorebook: %s", baseline["card.json"])
			}
			if _, err := library.PatchCard(ctx, card.ID, store.CardPatch{Metadata: json.RawMessage(`{"privateNote":"SECRET_PRIVATE_NOTE"}`)}); err != nil {
				t.Fatal(err)
			}
			if _, err := library.SetCardRating(ctx, card.ID, "dislike", ""); err != nil {
				t.Fatal(err)
			}
			before, err := client.GetCard(ctx, card.ID)
			if err != nil {
				t.Fatal(err)
			}
			booksBefore, err := client.ListLorebooks(ctx, 100, 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := desktop.ExportCardCharX(ctx, client.ReadOnly(), card.ID, path); err != nil {
				t.Fatal(err)
			}
			after, err := client.GetCard(ctx, card.ID)
			if err != nil {
				t.Fatal(err)
			}
			booksAfter, err := client.ListLorebooks(ctx, 100, 0)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(booksBefore, booksAfter) {
				t.Fatal("export changed library state")
			}
			files := readCharXMore(t, path)
			if !reflect.DeepEqual(baseline, files) {
				t.Fatal("private metadata or rating changed export")
			}
			for name, data := range files {
				if bytes.Contains(data, []byte("SECRET_PRIVATE_NOTE")) || bytes.Contains(data, []byte("dislike")) {
					t.Fatalf("private data in %s", name)
				}
			}
		})
	}
}

func TestCharXStripsStaleArtworkChunksAndPreservesFailedDestination(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	library, client, db := desktopFixture(t)
	ctx := t.Context()
	clean := makeSolidPNG(t, color.RGBA{R: 33, A: 255})
	addChunk := func(image []byte, kind, data string) []byte {
		payload := []byte(kind + data)
		chunk := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
		chunk = append(chunk, payload...)
		chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(payload))
		result := append(bytes.Clone(image[:len(image)-12]), chunk...)
		return append(result, image[len(image)-12:]...)
	}
	preserved := addChunk(clean, "tEXt", "Comment\x00keep this")
	stale := addChunk(preserved, "tEXt", "chara\x00OLD_CARD_SECRET")
	stale = addChunk(stale, "iTXt", "ccv3\x00\x00\x00\x00\x00OLD_V3_SECRET")
	stale = addChunk(stale, "zTXt", "chara\x00\x00OLD_COMPRESSED_SECRET")
	cover, err := client.PutAsset(ctx, "image/png", bytes.NewReader(stale))
	if err != nil {
		t.Fatal(err)
	}
	galleryBytes := addChunk(stale, "tEXt", "ccv3\x00GALLERY_SECRET")
	gallery, err := client.PutAsset(ctx, "image/png", bytes.NewReader(galleryBytes))
	if err != nil {
		t.Fatal(err)
	}
	imported, err := db.ImportSiteCard(ctx, store.SiteImport{Source: store.SiteSource{Site: "chub", URL: "https://example.com/stale"}, Document: json.RawMessage(`{"name":"Stale chunks"}`), CoverAsset: &cover.SHA256, GalleryAssets: []string{gallery.SHA256}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "card.charx")
	if err := desktop.ExportCardCharX(ctx, client, imported.CardID, path); err != nil {
		t.Fatal(err)
	}
	files := readCharXMore(t, path)
	count := 0
	for name, data := range files {
		if name == "assets/icon/main.png" || strings.HasPrefix(name, "assets/gallery/") {
			count++
			if !bytes.Equal(data, preserved) {
				t.Errorf("stale metadata or artwork mismatch in %s", name)
			}
		}
	}
	if count != 2 {
		t.Fatalf("expected cover and gallery, got %d", count)
	}
	// Corrupt the gallery after the cover can be written, to exercise cleanup after partial output.
	f, err := db.OpenAsset(gallery)
	if err != nil {
		t.Fatal(err)
	}
	source := f.Name()
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	original := []byte("existing destination")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := library.GetCard(ctx, imported.CardID)
	if err != nil {
		t.Fatal(err)
	}
	if err := desktop.ExportCardCharX(ctx, client.ReadOnly(), imported.CardID, path); err == nil {
		t.Fatal("export accepted corrupt gallery")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("destination changed: %q, %v", got, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary archive remains: %v, %v", entries, err)
	}
	after, err := library.GetCard(ctx, imported.CardID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("failed export changed card: %v", err)
	}
}
