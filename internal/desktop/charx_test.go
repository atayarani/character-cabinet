package desktop_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

func TestExportCardCharX(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	library, client, db := desktopFixture(t)
	ctx := t.Context()
	animation, err := base64.StdEncoding.DecodeString(testAPNG)
	if err != nil {
		t.Fatal(err)
	}
	cover, err := client.PutAsset(ctx, "image/png", bytes.NewReader(animation))
	if err != nil {
		t.Fatal(err)
	}
	galleryBytes := [][]byte{makeSolidPNG(t, color.RGBA{R: 255, A: 255}), animation}
	var hashes []string
	for _, data := range galleryBytes {
		a, err := client.PutAsset(ctx, "image/png", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, a.SHA256)
	}
	result, err := db.ImportSiteCard(ctx, store.SiteImport{
		Source:     store.SiteSource{Site: "chub", URL: "https://example.com/test"},
		Document:   json.RawMessage(`{"spec":"chara_card_v3","data":{"name":"CharX Integration","description":"Edited text","extensions":{"big":9007199254740993},"character_book":{"name":"Linked lore","entries":[{"content":"Lore text"}]},"assets":[{"type":"icon","name":"main","uri":"embeded://old.png","ext":"png"},{"type":"other","name":"remote","uri":"https://example.com/p.png","ext":"png"}]}}`),
		CoverAsset: &cover.SHA256, GalleryAssets: hashes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = library.PatchCard(ctx, result.CardID, store.CardPatch{Metadata: json.RawMessage(`{"privateNote":"SECRET_PRIVATE"}`)}); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "test.charx")
	if err = desktop.ExportCardCharX(ctx, client, result.CardID, destination); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(destination)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	files := map[string][]byte{}
	for _, f := range archive.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
		files[f.Name] = data
	}
	var doc struct {
		Spec string `json:"spec"`
		Data struct {
			Assets []struct{ Type, Name, URI, Ext string } `json:"assets"`
		} `json:"data"`
	}
	if err = json.Unmarshal(files["card.json"], &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Spec != "chara_card_v3" || len(doc.Data.Assets) != 4 {
		t.Fatalf("unexpected document: %s", files["card.json"])
	}
	for _, text := range []string{"Edited text", "Linked lore", "9007199254740993", "https://example.com/p.png"} {
		if !bytes.Contains(files["card.json"], []byte(text)) {
			t.Errorf("missing %q", text)
		}
	}
	if bytes.Contains(files["card.json"], []byte("SECRET_PRIVATE")) {
		t.Fatal("private metadata exported")
	}
	if !bytes.Equal(files["assets/icon/animated.png"], animation) {
		t.Fatal("animated cover changed")
	}
	if bytes.Contains(files["assets/icon/main.png"], []byte("acTL")) {
		t.Fatal("main icon is animated")
	}
	if _, err := png.Decode(bytes.NewReader(files["assets/icon/main.png"])); err != nil {
		t.Fatalf("main icon is not a valid PNG: %v", err)
	}
	for i, asset := range doc.Data.Assets[2:] {
		if asset.Type != "x_gallery" || !strings.HasPrefix(asset.URI, "embeded://assets/gallery/") {
			t.Fatalf("bad gallery reference: %+v", asset)
		}
		if !bytes.Equal(files[strings.TrimPrefix(asset.URI, "embeded://")], galleryBytes[i]) {
			t.Fatal("gallery bytes or order changed")
		}
	}
	if len(files) != 5 {
		t.Fatalf("unexpected files: %v", files)
	}
	// A failed export must not replace an existing file.
	destination = filepath.Join(t.TempDir(), "existing.charx")
	if err = os.WriteFile(destination, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	bad := json.RawMessage(`{"data":{"name":"Bad","assets":[{"type":"background","uri":"embeded://missing.png"}]}}`)
	if _, err = library.PatchCard(ctx, result.CardID, store.CardPatch{Document: bad}); err != nil {
		t.Fatal(err)
	}
	if err = desktop.ExportCardCharX(ctx, client, result.CardID, destination); err == nil || !strings.Contains(err.Error(), "embedded asset") {
		t.Fatalf("expected embedded asset error: %v", err)
	}
	got, _ := os.ReadFile(destination)
	if string(got) != "original" {
		t.Fatal("failed export replaced destination")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err = desktop.ExportCardCharX(cancelled, client, result.CardID, destination); err == nil {
		t.Fatal("cancelled export succeeded")
	}
}

func TestExportCardCharXDecodedBudgetPreservesDestination(t *testing.T) {
	library, client, _ := desktopFixture(t)
	animation, err := base64.StdEncoding.DecodeString(testAPNG)
	if err != nil {
		t.Fatal(err)
	}
	asset, err := client.PutAsset(t.Context(), "image/png", bytes.NewReader(animation))
	if err != nil {
		t.Fatal(err)
	}
	card, err := library.CreateCard(t.Context(), libraryclient.NewCard{Document: json.RawMessage(`{"name":"Budget"}`), CoverAsset: &asset.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "existing.charx")
	for _, value := range []string{"5", "", "0", "-1", "18446744073709551616", "/private/path"} {
		t.Run("value="+value, func(t *testing.T) {
			t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", value)
			if err := os.WriteFile(destination, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			err := desktop.ExportCardCharX(t.Context(), client, card.ID, destination)
			if err == nil || !strings.Contains(err.Error(), "cover image") || !strings.Contains(err.Error(), "CCM_CHARX_MAX_DECODED_BYTES") || strings.Contains(err.Error(), "/private/path") {
				t.Fatalf("expected path-free budget error: %v", err)
			}
			got, err := os.ReadFile(destination)
			if err != nil || string(got) != "original" {
				t.Fatalf("destination changed: %q %v", got, err)
			}
		})
	}
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "10")
	if err := desktop.ExportCardCharX(t.Context(), client, card.ID, destination); err != nil {
		t.Fatalf("retry with larger budget: %v", err)
	}
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "18446744073709551615")
	if err := desktop.ExportCardCharX(t.Context(), client, card.ID, destination); err != nil {
		t.Fatalf("maximum uint64 budget: %v", err)
	}
}

func TestExportCardCharXEmptyGallery(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	library, client, _ := desktopFixture(t)
	card, err := library.CreateCard(t.Context(), libraryclient.NewCard{Document: json.RawMessage(`{"name":"No gallery"}`)})
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "empty.charx")
	if err = desktop.ExportCardCharX(t.Context(), client, card.ID, destination); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(destination)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 2 {
		t.Fatalf("expected document and default cover, got %d", len(z.File))
	}
}

func TestExportCardCharXMissingAndCorruptArtwork(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	library, client, db := desktopFixture(t)
	ctx := t.Context()
	data := makeSolidPNG(t, color.RGBA{R: 1, A: 255})
	asset, err := client.PutAsset(ctx, "image/png", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	card, err := library.CreateCard(ctx, libraryclient.NewCard{Document: json.RawMessage(`{"name":"Missing artwork"}`), CoverAsset: &asset.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	source, err := db.OpenAsset(asset)
	if err != nil {
		t.Fatal(err)
	}
	sourcePath := source.Name()
	source.Close()
	destination := filepath.Join(t.TempDir(), "existing.charx")
	for _, tc := range []struct {
		name    string
		prepare func() error
	}{
		{"corrupt", func() error { return os.WriteFile(sourcePath, []byte("not a PNG"), 0600) }},
		{"missing", func() error { return os.Remove(sourcePath) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.prepare(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(destination, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := desktop.ExportCardCharX(ctx, client, card.ID, destination); err == nil {
				t.Fatal("export accepted invalid artwork")
			}
			got, err := os.ReadFile(destination)
			if err != nil || string(got) != "original" {
				t.Fatalf("destination changed: %q %v", got, err)
			}
			entries, err := os.ReadDir(filepath.Dir(destination))
			if err != nil || len(entries) != 1 {
				t.Fatalf("temporary export remained: %v %v", entries, err)
			}
		})
	}
}
