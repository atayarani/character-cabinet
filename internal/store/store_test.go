package store

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"strings"
	"testing"
)

func pngChunk(out *bytes.Buffer, tag string, data []byte) {
	_ = binary.Write(out, binary.BigEndian, uint32(len(data)))
	out.WriteString(tag)
	out.Write(data)
	_ = binary.Write(out, binary.BigEndian, crc32.Update(crc32.ChecksumIEEE([]byte(tag)), crc32.IEEETable, data))
}

func compressed(raw []byte) []byte {
	var out bytes.Buffer
	z := zlib.NewWriter(&out)
	_, _ = z.Write(raw)
	_ = z.Close()
	return out.Bytes()
}

func apng(padding int, loreName string) []byte {
	var b bytes.Buffer
	b.Write(pngSignature)
	pngChunk(&b, "IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0})
	pngChunk(&b, "acTL", []byte{0, 0, 0, 2, 0, 0, 0, 0})
	frame := []byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 10, 0, 0}
	pngChunk(&b, "fcTL", frame)
	pngChunk(&b, "IDAT", compressed([]byte{0, 255, 0, 0, 255}))
	frame[3] = 1
	pngChunk(&b, "fcTL", frame)
	pngChunk(&b, "fdAT", append([]byte{0, 0, 0, 2}, compressed([]byte{0, 0, 0, 255, 255})...))
	if padding > 0 {
		pngChunk(&b, "raNd", bytes.Repeat([]byte{255}, padding))
	}
	pngChunk(&b, "tEXt", []byte("chara\x00{\"name\":\"V1 fallback\"}"))
	doc := `{"spec":"chara_card_v3","data":{"name":"Harbor Guide","first_mes":"Welcome","character_book":{"name":` +
		`"` + loreName + `","entries":[]},"extensions":{"opaque":{"retain":true}}}}`
	pngChunk(&b, "zTXt", append([]byte("ccv3\x00\x00"), compressed([]byte(base64.StdEncoding.EncodeToString([]byte(doc))))...))
	pngChunk(&b, "IEND", nil)
	return b.Bytes()
}

func TestAPNGImportAndUpstreamArtworkUpdate(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	original := apng(19<<20, "Original harbor lore")
	a, err := s.PutAsset(ctx, "image/apng", bytes.NewReader(original))
	if err != nil {
		t.Fatal(err)
	}
	identical, err := s.PutAsset(ctx, "image/png", bytes.NewReader(original))
	if err != nil || a != identical {
		t.Fatalf("repeat upload changed asset: %v, %v", identical, err)
	}
	files, err := os.ReadDir(s.assetsDir)
	if err != nil || len(files) != 1 {
		t.Fatalf("expected only one immutable asset: %v, %v", files, err)
	}
	file, err := s.OpenAsset(a)
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil || !bytes.Equal(recovered, original) {
		t.Fatal("original APNG bytes changed")
	}
	i, err := s.Import(ctx, ImportRequest{Kind: "card", Asset: a.SHA256, Source: json.RawMessage(`{"site":"botbooru","remote_id":"123"}`)})
	if err != nil || i.CardID == nil || len(i.ImageLorebooks) != 1 || i.ImageLorebooks[0].Relation != "embedded" {
		t.Fatalf("expected card and embedded lore: %+v, %v", i, err)
	}
	card, err := s.GetCard(ctx, *i.CardID)
	if err != nil || card.Title != "Harbor Guide" || card.Lorebook == nil || card.Lorebook.Revision != 1 ||
		!bytes.Contains(card.Document, []byte(`"opaque"`)) || bytes.Contains(card.Document, []byte("character_book")) {
		t.Fatalf("unexpected working card: %+v, %v", card, err)
	}
	newImage, err := s.PutAsset(ctx, "image/apng", bytes.NewReader(apng(0, "New harbor lore")))
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := s.Import(ctx, ImportRequest{Kind: "card", Asset: newImage.SHA256, CardID: i.CardID})
	if err != nil || len(replacement.ImageLorebooks) != 1 || replacement.ImageLorebooks[0].ID == card.Lorebook.ID {
		t.Fatalf("expected independent upstream import: %+v, %v", replacement, err)
	}
	before, err := s.GetCard(ctx, card.ID)
	if err != nil || before.CoverAsset == nil || *before.CoverAsset != a.SHA256 {
		t.Fatalf("import should not automatically replace cover: %+v, %v", before, err)
	}
	cover, _ := json.Marshal(newImage.SHA256)
	after, err := s.PatchCard(ctx, card.ID, CardPatch{CoverAsset: cover})
	if err != nil || after.CoverAsset == nil || *after.CoverAsset != newImage.SHA256 || after.Lorebook == nil ||
		after.Lorebook.ID != card.Lorebook.ID || !bytes.Equal(after.Document, card.Document) {
		t.Fatalf("cover update changed more than artwork: %+v, %v", after, err)
	}
	if err := s.DeleteCard(ctx, card.ID); err != nil {
		t.Fatal(err)
	}
	old, err := s.GetImport(ctx, i.ID)
	if err != nil || old.CardID != nil || len(old.ImageLorebooks) != 1 {
		t.Fatalf("deleting a card should keep the original and provenance: %+v, %v", old, err)
	}
}

func TestStandaloneBookRevisionsAndManualAttachment(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	input := `{"name":"Independent","entries":{"42":{"key":["Harbor"],"content":"Fog"}}}`
	a, err := s.PutAsset(ctx, "application/json", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	i, err := s.Import(ctx, ImportRequest{Kind: "lorebook", Asset: a.SHA256})
	if err != nil || i.CardID != nil || i.LorebookID == nil {
		t.Fatalf("unexpected standalone lorebook import: %+v, %v", i, err)
	}
	bookID := *i.LorebookID
	card, err := s.CreateCard(ctx, json.RawMessage(`{"name":"Independent card"}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := json.RawMessage(`{"id":"` + bookID + `"}`)
	if _, err := s.PatchCard(ctx, card.ID, CardPatch{Lorebook: b}); err != nil {
		t.Fatal(err)
	}
	art, err := s.PutAsset(ctx, "image/png", bytes.NewReader(apng(0, "Embedded")))
	if err != nil {
		t.Fatal(err)
	}
	image, err := s.Import(ctx, ImportRequest{Kind: "image", Asset: art.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	link, err := s.AttachLorebook(ctx, image.ID, BookLink{ID: bookID})
	if err != nil || link.Relation != "attached" || link.Revision != 1 {
		t.Fatalf("unexpected manual image attachment: %+v, %v", link, err)
	}
	revised, err := s.ReviseLorebook(ctx, bookID, json.RawMessage(`{"name":"Revision two","entries":[]}`))
	if err != nil || revised.Revision != 2 {
		t.Fatalf("expected second revision: %+v, %v", revised, err)
	}
	following, err := s.GetCard(ctx, card.ID)
	if err != nil || following.Lorebook == nil || following.Lorebook.Revision != 2 {
		t.Fatalf("card did not follow latest lorebook: %+v, %v", following, err)
	}
	image, err = s.GetImport(ctx, image.ID)
	if err != nil || len(image.ImageLorebooks) != 2 || image.ImageLorebooks[0].Revision != 1 {
		t.Fatalf("image attachment should still point at its original revision: %+v, %v", image, err)
	}
	book, err := s.GetLorebook(ctx, bookID, &link.Revision)
	if err != nil || !bytes.Contains(book.Document, []byte(`"42"`)) {
		t.Fatalf("original world info format not preserved: %+v, %v", book, err)
	}
}

func TestRejectedBadInputsDoNotCommit(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.PutAsset(ctx, "image/png", strings.NewReader("not a PNG")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unexpected non-PNG error: %v", err)
	}
	if _, err := s.CreateCard(ctx, json.RawMessage(`{"name":"Broken","character_book":{"entries":true}}`), nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unexpected invalid lorebook error: %v", err)
	}
	cards, err := s.ListCards(ctx, 100, 0)
	if err != nil || len(cards) != 0 {
		t.Fatalf("invalid card transaction did not roll back: %+v, %v", cards, err)
	}
}
