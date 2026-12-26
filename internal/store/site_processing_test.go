package store

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestGalleryRemovalAndResave(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	put := func(data []byte) string {
		t.Helper()
		asset, err := s.PutAsset(ctx, "image/png", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		return asset.SHA256
	}
	original := put(apng(0, "Original lore"))
	first := put(apng(0, "Gallery one"))
	second := put(apng(0, "Gallery two"))
	request := SiteImport{Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/demo/card"}, Asset: original}

	saved, err := s.ImportSiteCard(ctx, request)
	if err != nil || saved.Duplicate {
		t.Fatalf("save older card: %+v, %v", saved, err)
	}
	request.GalleryAssets = []string{first, "missing"}
	if _, err := s.ImportSiteCard(ctx, request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected invalid gallery asset: %v", err)
	}
	prior, err := s.GetCard(ctx, saved.CardID)
	if err != nil || len(prior.GalleryAssets) != 0 {
		t.Fatalf("failed import left gallery links: %+v, %v", prior.GalleryAssets, err)
	}
	request.GalleryAssets = []string{second, first, second}
	for range 2 {
		retry, err := s.ImportSiteCard(ctx, request)
		if err != nil || !retry.Duplicate || retry.CardID != saved.CardID {
			t.Fatalf("expected original card: %+v, %v", retry, err)
		}
	}
	card, err := s.GetCard(ctx, saved.CardID)
	if err != nil || !slices.Equal(card.GalleryAssets, []string{second, first}) || card.EditVersion != prior.EditVersion || card.UpdatedAt != prior.UpdatedAt {
		t.Fatalf("expected ordered gallery without changing card content: %+v, %v", card, err)
	}
	history, err := s.ListImports(ctx, saved.CardID, 10, 0)
	if err != nil || len(history) != 1 || history[0].Asset != original {
		t.Fatalf("expected one original receipt: %+v, %v", history, err)
	}

	wyvern := SiteImport{
		Source:        SiteSource{Site: "wyvern", URL: "https://app.wyvern.chat/characters/demo"},
		SiteData:      json.RawMessage(`{"chat_name":"Wyvern gallery card"}`),
		CoverAsset:    &original,
		GalleryAssets: []string{first},
	}
	result, err := s.ImportSiteCard(ctx, wyvern)
	if err != nil || result.Duplicate {
		t.Fatalf("structured gallery import: %+v, %v", result, err)
	}
	wyvern.GalleryAssets = []string{first, second}
	retry, err := s.ImportSiteCard(ctx, wyvern)
	if err != nil || !retry.Duplicate || retry.CardID != result.CardID {
		t.Fatalf("structured gallery resave: %+v, %v", retry, err)
	}
	wyvernCard, err := s.GetCard(ctx, retry.CardID)
	if err != nil || !slices.Equal(wyvernCard.GalleryAssets, []string{first, second}) {
		t.Fatalf("expected gallery assets: %+v, %v", wyvernCard.GalleryAssets, err)
	}

	if _, err := s.RemoveGalleryImages(ctx, saved.CardID, []string{second, "invalid"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected invalid batch: %v", err)
	}
	if _, err := s.RemoveGalleryImages(ctx, "missing-card", []string{first}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected missing card: %v", err)
	}
	remaining, err := s.RemoveGalleryImages(ctx, saved.CardID, []string{first})
	if err != nil || !slices.Equal(remaining, []string{second}) {
		t.Fatalf("expected only the unselected image: %v, %v", remaining, err)
	}
	remaining, err = s.RemoveGalleryImages(ctx, result.CardID, []string{first, second})
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected an empty gallery: %v, %v", remaining, err)
	}
	for _, asset := range []string{first, second} {
		if _, err := s.GetAsset(ctx, asset); err != nil {
			t.Fatalf("gallery removal deleted shared asset: %v", err)
		}
	}

	edited, err := s.PatchCard(ctx, result.CardID, CardPatch{Document: json.RawMessage(`{"name":"Local Wyvern edit"}`)})
	if err != nil {
		t.Fatal(err)
	}
	for _, sync := range []struct {
		in SiteImport
		id string
	}{{request, saved.CardID}, {wyvern, result.CardID}} {
		got, err := s.ImportSiteCard(ctx, sync.in)
		if err != nil || !got.Duplicate || got.CardID != sync.id {
			t.Fatalf("resync did not return the same card: %+v, %v", got, err)
		}
		gotCard, err := s.GetCard(ctx, got.CardID)
		if err != nil || len(gotCard.GalleryAssets) != 2 || !slices.Contains(gotCard.GalleryAssets, first) || !slices.Contains(gotCard.GalleryAssets, second) {
			t.Fatalf("resync did not restore the gallery: %+v, %v", gotCard, err)
		}
		if got.CardID == edited.ID && gotCard.EditVersion != edited.EditVersion {
			t.Fatal("gallery resync overwrote the local card edit")
		}
	}
}

func TestChubPNGWithBlankFields(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var image, original bytes.Buffer
	if err := WriteDefaultCover(&image); err != nil {
		t.Fatal(err)
	}
	art := image.Bytes()
	original.Write(art[:len(art)-12]) // Insert the character metadata before IEND.
	doc := `{"spec":"chara_card_v2","spec_version":"2.0","data":{
		"name":"PNG title","description":"  ","first_mes":" ","scenario":"PNG scenario",
		"alternate_greetings":[" "],"extensions":{"keep":true}
	}}`
	pngChunk(&original, "tEXt", append([]byte("chara\x00"), base64.StdEncoding.EncodeToString([]byte(doc))...))
	original.Write(art[len(art)-12:])
	asset, err := s.PutAsset(ctx, "image/png", &original)
	if err != nil {
		t.Fatal(err)
	}
	request := SiteImport{
		Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/example/guide"},
		Asset:  asset.SHA256,
		SiteData: json.RawMessage(`{"topics":["Demo"],"definition":{"name":"API title",
			"description":"API description","personality":"API personality","first_message":"API greeting",
			"scenario":"API scenario","system_prompt":"API prompt","alternate_greetings":["Next greeting"]}}`),
	}
	saved, err := s.ImportSiteCard(ctx, request)
	if err != nil || saved.Duplicate {
		t.Fatalf("save Chub card: %+v, %v", saved, err)
	}
	row, err := s.GetCard(ctx, saved.CardID)
	if err != nil || row.CoverAsset == nil || *row.CoverAsset != asset.SHA256 {
		t.Fatalf("original PNG must supply the cover: %+v, %v", row, err)
	}
	for _, field := range []string{`"name":"PNG title"`, `"description":"API description"`, `"personality":"API personality"`,
		`"first_mes":"API greeting"`, `"scenario":"PNG scenario"`, `"system_prompt":"API prompt"`,
		`"alternate_greetings":["Next greeting"]`, `"keep":true`} {
		if !bytes.Contains(row.Document, []byte(field)) {
			t.Fatalf("missing %s from %s", field, row.Document)
		}
	}
	if retry, err := s.ImportSiteCard(ctx, request); err != nil || !retry.Duplicate || retry.CardID != saved.CardID {
		t.Fatalf("expected the same card: %+v, %v", retry, err)
	}
}

func TestBrowserFetchedSiteData(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	original := apng(0, "Embedded lore")
	asset, err := s.PutAsset(ctx, "image/png", bytes.NewReader(original))
	if err != nil {
		t.Fatal(err)
	}
	request := SiteImport{
		Source:   SiteSource{Site: "character_tavern", URL: "https://character-tavern.com/character/author/guide"},
		Asset:    asset.SHA256,
		SiteData: json.RawMessage(`{"card":{"name":"API title","definition_first_message":"API greeting"},"tags":[{"name":"Sea"}],"alternate_greetings":["Next greeting"]}`),
	}
	result, err := s.ImportSiteCard(ctx, request)
	if err != nil || result.CardName != "Harbor Guide" || result.Duplicate {
		t.Fatalf("original card must win: %+v, %v", result, err)
	}
	row, err := s.GetCard(ctx, result.CardID)
	if err != nil || row.Lorebook == nil || row.Lorebook.Revision != 1 {
		t.Fatalf("embedded lore was not preserved: %+v, %v", row, err)
	}
	for _, field := range []string{`"name":"Harbor Guide"`, `"first_mes":"Welcome"`, `"tags":["Sea"]`, `"alternate_greetings":["Next greeting"]`, `"opaque":{"retain":true}`} {
		if !bytes.Contains(row.Document, []byte(field)) {
			t.Fatalf("missing %s from %s", field, row.Document)
		}
	}
	if duplicate, err := s.ImportSiteCard(ctx, request); err != nil || !duplicate.Duplicate || duplicate.CardID != row.ID {
		t.Fatalf("expected same card: %+v, %v", duplicate, err)
	}
	imports, err := s.ListImports(ctx, row.ID, 10, 0)
	if err != nil || len(imports) != 1 || imports[0].Asset != asset.SHA256 {
		t.Fatalf("expected one original receipt: %+v, %v", imports, err)
	}
	f, err := s.OpenAsset(asset)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil || !bytes.Equal(got, original) {
		t.Fatal("original APNG changed")
	}

	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 3, 2)), nil); err != nil {
		t.Fatal(err)
	}
	cover, err := s.PutSiteCover(ctx, &jpg)
	if err != nil || cover.MediaType != "image/png" {
		t.Fatalf("expected a converted PNG: %+v, %v", cover, err)
	}
	f, err = s.OpenAsset(cover)
	if err != nil {
		t.Fatal(err)
	}
	dims, err := png.DecodeConfig(f)
	_ = f.Close()
	if err != nil || dims.Width != 3 || dims.Height != 2 {
		t.Fatalf("converted cover dimensions: %+v, %v", dims, err)
	}
	if same, err := s.PutSiteCover(ctx, bytes.NewReader(original)); err != nil || same != asset {
		t.Fatalf("PNG cover must not be re-encoded: %+v, %v", same, err)
	}
	if _, err := s.PutSiteCover(ctx, strings.NewReader("<html>Not an image</html>")); err == nil {
		t.Fatal("accepted a non-image cover")
	}

	janny, err := s.ImportSiteCard(ctx, SiteImport{
		Source: SiteSource{Site: "jannyai", URL: "https://jannyai.com/characters/example"}, CoverAsset: &cover.SHA256,
		SiteData: json.RawMessage(`{"name":"Browser card","description":"<p>Text &amp; HTML</p><p>More</p>","firstMessage":"Hello","tags":["one",{"name":"two"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	row, err = s.GetCard(ctx, janny.CardID)
	if err != nil || row.CoverAsset == nil || *row.CoverAsset != cover.SHA256 ||
		!bytes.Contains(row.Document, []byte(`"first_mes":"Hello"`)) || !bytes.Contains(row.Document, []byte(`"tags":["one","two"]`)) {
		t.Fatalf("unexpected JannyAI site import: %+v, %v", row, err)
	}
	fields, _, err := cardFields(row.Document)
	if err != nil || text(fields["description"]) != "Text & HTML More" {
		t.Fatalf("expected plain text: %s, %v", fields["description"], err)
	}
	wyvern, err := s.ImportSiteCard(ctx, SiteImport{
		Source:   SiteSource{Site: "wyvern", URL: "https://app.wyvern.chat/characters/example"},
		SiteData: json.RawMessage(`{"chat_name":"Wyvern card","creator":{"displayName":"Author"},"lorebooks":[{"entries":[{"entry_id":9007199254740993,"priority":4,"content":"Lore"}]}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	row, err = s.GetCard(ctx, wyvern.CardID)
	if err != nil || row.CoverAsset == nil || row.Lorebook == nil || !bytes.Contains(row.Document, []byte(`"creator":"Author"`)) {
		t.Fatalf("expected a fallback cover and linked lore: %+v, %v", row, err)
	}
	book, err := s.GetLorebook(ctx, row.Lorebook.ID, &row.Lorebook.Revision)
	if err != nil || !bytes.Contains(book.Document, []byte(`"id":9007199254740993`)) || !bytes.Contains(book.Document, []byte(`"insertion_order":4`)) {
		t.Fatalf("unexpected Wyvern lore: %s, %v", book.Document, err)
	}
}
