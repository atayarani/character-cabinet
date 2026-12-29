package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"reflect"
	"slices"
	"testing"
)

func TestDuplicateMergeOriginalReceiptsAndThreeCards(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	put := func(mediaType string, data []byte) Asset {
		t.Helper()
		asset, err := s.PutAsset(ctx, mediaType, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		return asset
	}
	coverBytes := make([][]byte, 2)
	covers := make([]Asset, 2)
	for i := range covers {
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		img.Set(0, 0, color.RGBA{R: uint8(50 + i*100), A: 255})
		var data bytes.Buffer
		if err := png.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		coverBytes[i] = bytes.Clone(data.Bytes())
		covers[i] = put("image/png", coverBytes[i])
	}
	tags := make([]string, 24)
	for i := range tags {
		tags[i] = fmt.Sprintf("tag-%02d", i+1)
	}
	document := func(tagList []string) []byte {
		t.Helper()
		data, err := json.Marshal(map[string]any{"name": "Synthetic Tammy", "description": "Same text", "tags": tagList})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	originals := [][]byte{document(tags[:23]), document(tags), append([]byte(" \n"), document(tags[:23])...)}
	assets := make([]Asset, 3)
	receipts := make([]Import, 3)
	for i := range receipts {
		assets[i] = put("application/json", originals[i])
		source, err := json.Marshal(SiteSource{Site: "chub", URL: fmt.Sprintf("https://chub.ai/characters/example/%d", i), RemoteID: fmt.Sprint(i)})
		if err != nil {
			t.Fatal(err)
		}
		receipts[i], err = s.Import(ctx, ImportRequest{Kind: "card", Asset: assets[i].SHA256, Source: source})
		if err != nil {
			t.Fatal(err)
		}
		cover, err := json.Marshal(covers[i%2].SHA256)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.PatchCard(ctx, *receipts[i].CardID, CardPatch{CoverAsset: cover}); err != nil {
			t.Fatal(err)
		}
	}
	survivor := *receipts[0].CardID
	groups, err := s.ScanDuplicates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].CardIDs) != 3 {
		t.Fatalf("duplicate scan: %+v", groups)
	}
	merge := func(other string) {
		t.Helper()
		p, err := s.PreviewDuplicateMerge(ctx, survivor, other, covers[1].SHA256)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.BlockedReasons) != 0 {
			t.Fatalf("blocked preview: %v", p.BlockedReasons)
		}
		if !reflect.DeepEqual(p.Tags, tags) {
			t.Fatalf("preview tags: %v", p.Tags)
		}
		if _, err = s.MergeDuplicates(ctx, survivor, other, covers[1].SHA256, p.StateToken); err != nil {
			t.Fatal(err)
		}
		if _, err = s.GetCard(ctx, other); !errors.Is(err, ErrNotFound) {
			t.Fatalf("merged card still exists: %v", err)
		}
	}
	merge(*receipts[1].CardID)
	merge(*receipts[2].CardID)
	card, err := s.GetCard(ctx, survivor)
	if err != nil {
		t.Fatal(err)
	}
	if card.CoverAsset == nil || *card.CoverAsset != covers[1].SHA256 || !reflect.DeepEqual(card.Tags, tags) || !slices.Equal(card.GalleryAssets, []string{covers[0].SHA256}) {
		t.Fatalf("merged card: %+v", card)
	}
	history, err := s.ListImports(ctx, survivor, 10, 0)
	if err != nil || len(history) != 3 {
		t.Fatalf("receipt history count %d: %v", len(history), err)
	}
	checkBytes := func(asset Asset, want []byte) {
		t.Helper()
		stored, err := s.GetAsset(ctx, asset.SHA256)
		if err != nil {
			t.Fatal(err)
		}
		f, err := s.OpenAsset(stored)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(f)
		closeErr := f.Close()
		if err != nil || closeErr != nil || !bytes.Equal(got, want) {
			t.Fatalf("asset %s bytes changed: read %v close %v", asset.SHA256, err, closeErr)
		}
	}
	for i, receipt := range receipts {
		got, err := s.GetImport(ctx, receipt.ID)
		if err != nil || got.CardID == nil || *got.CardID != survivor || got.Asset != assets[i].SHA256 || !bytes.Equal(got.Source, receipt.Source) {
			t.Fatalf("receipt %d: %+v, %v", i, got, err)
		}
		checkBytes(assets[i], originals[i])
		retry, err := s.ImportSiteCard(ctx, SiteImport{Source: SiteSource{Site: "chub", URL: fmt.Sprintf("https://chub.ai/characters/example/%d", i)}, Asset: assets[i].SHA256})
		if err != nil || !retry.Duplicate || retry.CardID != survivor {
			t.Fatalf("original resave %d: %+v, %v", i, retry, err)
		}
	}
	for i := range covers {
		checkBytes(covers[i], coverBytes[i])
	}
	history, err = s.ListImports(ctx, survivor, 10, 0)
	if err != nil || len(history) != 3 {
		t.Fatalf("resave created receipts: %d, %v", len(history), err)
	}
}
