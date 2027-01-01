package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"testing"
)

func TestRatingsSchemaMigrationFromV6(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	dsn := url.URL{Scheme: "file", Path: filepath.Join(dir, "library.sqlite3")}
	q := dsn.Query()
	q.Add("_pragma", "foreign_keys(1)")
	dsn.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []string{schema, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6} {
		if _, err := db.Exec(migration); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO cards VALUES ('old-1', 'Existing card', NULL, 100, 100); INSERT INTO card_documents VALUES ('old-1', '{"name":"Existing card"}');`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != len(migrations) {
		t.Fatalf("expected user_version %d, got %d (%v)", len(migrations), version, err)
	}
	card, err := s.SetCardRating(ctx, "old-1", "like")
	if err != nil || card.Rating != "like" || card.UpdatedAt != 100 {
		t.Fatalf("unexpected migrated rating: %+v, %v", card, err)
	}
}

func TestCardRatingLifecycleAndReimport(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Set, switch, and clear without modifying updated_at or edit_version.
	created, err := s.CreateCard(ctx, json.RawMessage(`{"name":"Harbor","description":"Original"}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCardRating(ctx, created.ID, "stars"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected invalid rating error, got %v", err)
	}
	if _, err := s.SetCardRating(ctx, "missing", "like"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected not found error, got %v", err)
	}
	liked, err := s.SetCardRating(ctx, created.ID, "like")
	if err != nil || liked.Rating != "like" || liked.UpdatedAt != created.UpdatedAt || liked.EditVersion != created.EditVersion {
		t.Fatalf("rating mutated card metadata: %+v vs %+v (%v)", liked, created, err)
	}
	if summaries, err := s.ListCards(ctx, 10, 0); err != nil || len(summaries) != 1 || summaries[0].Rating != "like" {
		t.Fatalf("ListCards missing rating: %+v, %v", summaries, err)
	}
	if sources, err := s.ConceptSources(ctx); err != nil || len(sources) != 1 || sources[0].Rating != "like" {
		t.Fatalf("ConceptSources missing rating: %+v, %v", sources, err)
	}
	if raw, err := json.Marshal(liked); err != nil || !bytes.Contains(raw, []byte(`"rating":"like"`)) {
		t.Fatalf("expected rating field in JSON: %s, %v", raw, err)
	}
	disliked, err := s.SetCardRating(ctx, created.ID, "dislike")
	if err != nil || disliked.Rating != "dislike" {
		t.Fatalf("switch rating failed: %+v, %v", disliked, err)
	}
	if items, err := s.ListRatings(ctx, "like", 10, 0); err != nil || len(items) != 0 {
		t.Fatalf("expected no liked ratings, got %+v, %v", items, err)
	}
	if items, err := s.ListRatings(ctx, "dislike", 10, 0); err != nil || len(items) != 1 || items[0].CardID == nil || *items[0].CardID != created.ID {
		t.Fatalf("expected one disliked rating, got %+v, %v", items, err)
	}
	if _, err := s.ListRatings(ctx, "bad", 10, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected invalid rating filter error, got %v", err)
	}

	// Delete retains detached record; direct CreateCard relinks by content.
	if err := s.DeleteCard(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	detached, err := s.ListRatings(ctx, "", 10, 0)
	if err != nil || len(detached) != 1 || detached[0].CardID != nil || detached[0].Rating != "dislike" || detached[0].CardTitle != "Harbor" {
		t.Fatalf("expected detached rating after delete: %+v, %v", detached, err)
	}
	recreated, err := s.CreateCard(ctx, json.RawMessage(`{"name":"Harbor","description":"Original"}`), nil, nil)
	if err != nil || recreated.Rating != "dislike" {
		t.Fatalf("CreateCard did not relink rating: %+v, %v", recreated, err)
	}
	cleared, err := s.SetCardRating(ctx, recreated.ID, "")
	if err != nil || cleared.Rating != "" {
		t.Fatalf("clear rating failed: %+v, %v", cleared, err)
	}
	if raw, err := json.Marshal(cleared); err != nil || bytes.Contains(raw, []byte(`"rating"`)) {
		t.Fatalf("expected omitted rating in JSON: %s, %v", raw, err)
	}
	if err := s.DeleteCard(ctx, recreated.ID); err != nil {
		t.Fatal(err)
	}
	recreatedAgain, err := s.CreateCard(ctx, json.RawMessage(`{"name":"Harbor","description":"Original"}`), nil, nil)
	if err != nil || recreatedAgain.Rating != "" {
		t.Fatalf("cleared rating resurrected after delete/recreate: %+v, %v", recreatedAgain, err)
	}

	// PNG import -> rate -> edit -> delete -> re-import original file OR edited text.
	pngBytes := apng(0, "Embedded")
	pngAsset, err := s.PutAsset(ctx, "image/png", bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatal(err)
	}
	pngImp, err := s.Import(ctx, ImportRequest{Kind: "card", Asset: pngAsset.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCardRating(ctx, *pngImp.CardID, "like"); err != nil {
		t.Fatal(err)
	}
	editedDoc := json.RawMessage(`{"spec":"chara_card_v3","data":{"name":"Harbor Revised","first_mes":"New greeting","extensions":{"opaque":{"retain":true}}}}`)
	if _, err := s.PatchCard(ctx, *pngImp.CardID, CardPatch{Document: editedDoc}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCard(ctx, *pngImp.CardID); err != nil {
		t.Fatal(err)
	}
	ratings, err := s.ListRatings(ctx, "like", 10, 0)
	if err != nil || len(ratings) != 1 || ratings[0].CardID != nil || ratings[0].CardTitle != "Harbor Revised" {
		t.Fatalf("expected refreshed detached title: %+v, %v", ratings, err)
	}
	reimportedOrig, err := s.Import(ctx, ImportRequest{Kind: "card", Asset: pngAsset.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	if card, err := s.GetCard(ctx, *reimportedOrig.CardID); err != nil || card.Rating != "like" {
		t.Fatalf("original PNG re-import did not relink rating: %+v, %v", card, err)
	}
	// Delete again and re-import via JSON matching the edited text + same lorebook.
	if err := s.DeleteCard(ctx, *reimportedOrig.CardID); err != nil {
		t.Fatal(err)
	}
	editedJSON := json.RawMessage(`{"spec":"chara_card_v3","data":{"name":"Harbor Revised","first_mes":"New greeting","character_book":{"name":"Embedded","entries":[]}}}`)
	jsonAsset, err := s.PutAsset(ctx, "application/json", bytes.NewReader(editedJSON))
	if err != nil {
		t.Fatal(err)
	}
	reimportedEdited, err := s.Import(ctx, ImportRequest{Kind: "card", Asset: jsonAsset.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	if card, err := s.GetCard(ctx, *reimportedEdited.CardID); err != nil || card.Rating != "like" {
		t.Fatalf("edited JSON re-import did not relink rating: %+v, %v", card, err)
	}

	// Site import with asset (matches by site/remote_id and url).
	siteAsset, err := s.PutAsset(ctx, "image/png", bytes.NewReader(apng(4, "Site lore")))
	if err != nil {
		t.Fatal(err)
	}
	siteRes, err := s.ImportSiteCard(ctx, SiteImport{
		Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/tester/card", RemoteID: "remote-42"},
		Asset:  siteAsset.SHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCardRating(ctx, siteRes.CardID, "dislike"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCard(ctx, siteRes.CardID); err != nil {
		t.Fatal(err)
	}
	diffAsset, err := s.PutAsset(ctx, "application/json", bytes.NewReader([]byte(`{"name":"Different remote content"}`)))
	if err != nil {
		t.Fatal(err)
	}
	siteReimport, err := s.ImportSiteCard(ctx, SiteImport{
		Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/tester/card-v2", RemoteID: "remote-42"},
		Asset:  diffAsset.SHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	if card, err := s.GetCard(ctx, siteReimport.CardID); err != nil || card.Rating != "dislike" {
		t.Fatalf("site remote_id re-import did not relink rating: %+v, %v", card, err)
	}

	// URL-only site_data import -> rate -> delete -> re-import.
	wyvern := SiteImport{
		Source:   SiteSource{Site: "wyvern", URL: "https://app.wyvern.chat/characters/rated-url", RemoteID: "wyvern-42"},
		SiteData: json.RawMessage(`{"chat_name":"Wyvern Rated"}`),
	}
	wRes, err := s.ImportSiteCard(ctx, wyvern)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCardRating(ctx, wRes.CardID, "like"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCard(ctx, wRes.CardID); err != nil {
		t.Fatal(err)
	}
	wReimport, err := s.ImportSiteCard(ctx, SiteImport{
		Source:   SiteSource{Site: "wyvern", URL: "https://app.wyvern.chat/characters/rated-url"},
		SiteData: json.RawMessage(`{"chat_name":"Wyvern Renamed"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if card, err := s.GetCard(ctx, wReimport.CardID); err != nil || card.Rating != "like" {
		t.Fatalf("URL-only site_data re-import did not relink rating: %+v, %v", card, err)
	}
	// Source identity stays available after deleting a URL-only import.
	if err := s.DeleteCard(ctx, wReimport.CardID); err != nil {
		t.Fatal(err)
	}
	remoteReimport, err := s.ImportSiteCard(ctx, SiteImport{
		Source:   SiteSource{Site: "wyvern", URL: "https://app.wyvern.chat/characters/new-url", RemoteID: "wyvern-42"},
		SiteData: json.RawMessage(`{"chat_name":"Another Name"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if card, err := s.GetCard(ctx, remoteReimport.CardID); err != nil || card.Rating != "like" {
		t.Fatalf("URL-only remote ID re-import did not relink rating: %+v, %v", card, err)
	}

	// CopyArdiaCard relinks by content or importSourceUrl under a new source ID.
	ardiaFirst, err := s.CopyArdiaCard(ctx, "ardia-1", ArdiaCardCopy{
		Document:   json.RawMessage(`{"name":"Legacy Card"}`),
		ImportedAt: 1000,
		UpdatedAt:  1000,
		Metadata:   json.RawMessage(`{"importSourceUrl":"https://example.test/legacy"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCardRating(ctx, ardiaFirst.CardID, "dislike"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCard(ctx, ardiaFirst.CardID); err != nil {
		t.Fatal(err)
	}
	ardiaSecond, err := s.CopyArdiaCard(ctx, "ardia-2", ArdiaCardCopy{
		Document:   json.RawMessage(`{"name":"Legacy Card Updated"}`),
		ImportedAt: 2000,
		UpdatedAt:  2000,
		Metadata:   json.RawMessage(`{"importSourceUrl":"https://example.test/legacy"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if card, err := s.GetCard(ctx, ardiaSecond.CardID); err != nil || card.Rating != "dislike" {
		t.Fatalf("CopyArdiaCard did not relink rating: %+v, %v", card, err)
	}
}

func TestClearRatingRemovesMatchingDetachedRecordsAndNewestWins(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	doc := json.RawMessage(`{"name":"Twin"}`)
	first, err := s.CreateCard(ctx, doc, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateCard(ctx, doc, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCardRating(ctx, first.ID, "like"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCardRating(ctx, second.ID, "dislike"); err != nil {
		t.Fatal(err)
	}
	// Make timestamps deterministic so second is strictly newer.
	if _, err := s.db.Exec(`UPDATE card_ratings SET rated_at = 100 WHERE card_id = ?`, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE card_ratings SET rated_at = 200 WHERE card_id = ?`, second.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCard(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCard(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	third, err := s.CreateCard(ctx, doc, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if third.Rating != "dislike" {
		t.Fatalf("expected newest detached rating (dislike), got %q", third.Rating)
	}
	// Clearing third must delete both third's rating and the older detached match.
	if _, err := s.SetCardRating(ctx, third.ID, ""); err != nil {
		t.Fatal(err)
	}
	remaining, err := s.ListRatings(ctx, "", 10, 0)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected all matching detached ratings removed, got %+v, %v", remaining, err)
	}
}

func TestMergeDuplicatesDeletesRemovedCardRating(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	survivor, err := s.CreateCard(ctx, json.RawMessage(`{"name":"Same","description":"Body","tags":["a"]}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateCard(ctx, json.RawMessage(`{"name":"Same","description":"Body","tags":["a","b"]}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCardRating(ctx, survivor.ID, "like"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCardRating(ctx, other.ID, "dislike"); err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewDuplicateMerge(ctx, survivor.ID, other.ID, "")
	if err != nil || len(preview.BlockedReasons) != 0 {
		t.Fatalf("rating difference must not block merge: %+v, %v", preview, err)
	}
	if _, err := s.MergeDuplicates(ctx, survivor.ID, other.ID, "", preview.StateToken); err != nil {
		t.Fatal(err)
	}
	ratings, err := s.ListRatings(ctx, "", 10, 0)
	if err != nil || len(ratings) != 1 || ratings[0].CardID == nil || *ratings[0].CardID != survivor.ID || ratings[0].Rating != "like" {
		t.Fatalf("expected only survivor rating kept (other deleted, not detached): %+v, %v", ratings, err)
	}
	kept, err := s.GetCard(ctx, survivor.ID)
	if err != nil || kept.Rating != "like" {
		t.Fatalf("survivor rating changed: %+v, %v", kept, err)
	}
}
