package store

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func cardPNG(t *testing.T, doc string, frameDelay byte) []byte {
	t.Helper()
	var b bytes.Buffer
	b.Write(pngSignature)
	pngChunk(&b, "IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0})
	pngChunk(&b, "acTL", []byte{0, 0, 0, 2, 0, 0, 0, 0})
	frame := []byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, frameDelay, 0, 0}
	pngChunk(&b, "fcTL", frame)
	pngChunk(&b, "IDAT", compressed([]byte{0, 255, 0, 0, 255}))
	frame[3] = 1
	pngChunk(&b, "fcTL", frame)
	pngChunk(&b, "fdAT", append([]byte{0, 0, 0, 2}, compressed([]byte{0, 0, 0, 255, 255})...))
	pngChunk(&b, "zTXt", append([]byte("ccv3\x00\x00"), compressed([]byte(base64.StdEncoding.EncodeToString([]byte(doc))))...))
	pngChunk(&b, "IEND", nil)
	return b.Bytes()
}

func putPNG(t *testing.T, s *Store, data []byte) string {
	t.Helper()
	a, err := s.PutAsset(t.Context(), "image/png", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return a.SHA256
}

func TestSiteVersionHistoryLifecycleAndMatching(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	docV1 := `{"spec":"chara_card_v3","data":{"name":"Harbor Guide","description":"v1 desc","first_mes":"Hello","alternate_greetings":["Alt 1"],"tags":["sea"],"creator_notes":"note 1","extensions":{"k":1},"character_book":{"name":"Book","entries":[{"id":1,"keys":["port"],"content":"old"}]}}}`
	docV1Reformatted := `{ "data" : { "extensions": {"k": 1}, "creator_notes": "note 1", "tags": ["sea"], "alternate_greetings": ["Alt 1"], "first_mes": "Hello", "description": "v1 desc", "name": "Harbor Guide", "character_book": {"entries": [{"content":"old","keys":["port"],"id":1}], "name": "Book"} }, "spec": "chara_card_v3" }`
	docGreeting := `{"spec":"chara_card_v3","data":{"name":"Harbor Guide","description":"v1 desc","first_mes":"Hello","alternate_greetings":["Alt 1","Alt 2"],"tags":["sea"],"creator_notes":"note 1","extensions":{"k":1},"character_book":{"name":"Book","entries":[{"id":1,"keys":["port"],"content":"old"}]}}}`
	docLore := `{"spec":"chara_card_v3","data":{"name":"Harbor Guide","description":"v1 desc","first_mes":"Hello","alternate_greetings":["Alt 1","Alt 2"],"tags":["sea"],"creator_notes":"note 1","extensions":{"k":1},"character_book":{"name":"Book","entries":[{"id":1,"keys":["port"],"content":"new"}]}}}`

	imgV1 := putPNG(t, s, cardPNG(t, docV1, 10))
	imgV1Reformatted := putPNG(t, s, cardPNG(t, docV1Reformatted, 10))
	gal1 := putPNG(t, s, apng(0, "Gallery 1"))
	gal2 := putPNG(t, s, apng(0, "Gallery 2"))

	// Create card v1.
	created, err := s.ImportSiteCard(ctx, SiteImport{
		Source: SiteSource{Site: "chub", URL: "https://www.chub.ai/characters/author/harbor?ref=1#top", RemoteID: "42"},
		Asset:  imgV1,
	})
	if err != nil || created.Result != SiteResultCreated || created.Version != 1 || created.Duplicate {
		t.Fatalf("created = %+v, %v", created, err)
	}
	cardID := created.CardID
	if _, err := s.SetCardRating(ctx, cardID, "like"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchCard(ctx, cardID, CardPatch{
		Document: json.RawMessage(`{"spec":"chara_card_v3","data":{"name":"Harbor Guide","description":"LOCAL EDIT","first_mes":"Hello","alternate_greetings":["Alt 1"],"tags":["sea"],"creator_notes":"note 1","extensions":{"k":1}}}`),
		Metadata: json.RawMessage(`{"privateNote":"keep me"}`),
	}); err != nil {
		t.Fatal(err)
	}
	edited, err := s.GetCard(ctx, cardID)
	if err != nil {
		t.Fatal(err)
	}

	// Repeat unchanged upstream save after local edit (canonical URL without www/query/hash).
	unchanged, err := s.ImportSiteCard(ctx, SiteImport{
		Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/author/harbor/", RemoteID: "42"},
		Asset:  imgV1,
	})
	if err != nil || unchanged.CardID != cardID || unchanged.Result != SiteResultUnchanged || !unchanged.Duplicate || unchanged.Version != 1 {
		t.Fatalf("unchanged = %+v, %v", unchanged, err)
	}

	// Formatting & key-order invariance for structured saves.
	fmtA := putPNG(t, s, apng(0, "Shared cover"))
	structA, err := s.ImportSiteCard(ctx, SiteImport{
		Source:     SiteSource{Site: "wyvern", URL: "https://app.wyvern.chat/characters/fmt", RemoteID: "w1"},
		Document:   json.RawMessage(docV1),
		CoverAsset: &fmtA,
	})
	if err != nil || structA.Result != SiteResultCreated {
		t.Fatalf("structA = %+v, %v", structA, err)
	}
	structB, err := s.ImportSiteCard(ctx, SiteImport{
		Source:     SiteSource{Site: "wyvern", URL: "https://app.wyvern.chat/characters/fmt", RemoteID: "w1"},
		Document:   json.RawMessage(docV1Reformatted),
		CoverAsset: &fmtA,
	})
	if err != nil || structB.CardID != structA.CardID || structB.Result != SiteResultUnchanged || structB.Version != 1 {
		t.Fatalf("formatting/key-order invariance failed: %+v, %v", structB, err)
	}
	// The PNG bytes differ, but the card and the image chunks do not.
	reformatted, err := s.ImportSiteCard(ctx, SiteImport{
		Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/author/harbor", RemoteID: "42"},
		Asset:  imgV1Reformatted,
	})
	if err != nil || imgV1Reformatted == imgV1 || reformatted.CardID != cardID || reformatted.Result != SiteResultUnchanged {
		t.Fatalf("reformatted PNG text made a version: %+v, %v", reformatted, err)
	}

	// Gallery-only update does not create a version or overwrite local edit.
	galRes, err := s.ImportSiteCard(ctx, SiteImport{
		Source:        SiteSource{Site: "chub", URL: "https://chub.ai/characters/author/harbor", RemoteID: "42"},
		Asset:         imgV1,
		GalleryAssets: []string{gal1},
	})
	if err != nil || galRes.CardID != cardID || galRes.Result != SiteResultGalleryUpdated || !galRes.Duplicate || galRes.Version != 1 {
		t.Fatalf("gallery_updated = %+v, %v", galRes, err)
	}
	afterGal, err := s.GetCard(ctx, cardID)
	if err != nil || afterGal.EditVersion != edited.EditVersion || !slices.Equal(afterGal.GalleryAssets, []string{gal1}) || afterGal.UpdateAvailable {
		t.Fatalf("after gallery update = %+v, %v", afterGal, err)
	}

	// Same remote ID with changed URL + greeting-only update + gallery image creates v2 without overwriting working copy.
	imgGreeting := putPNG(t, s, cardPNG(t, docGreeting, 10))
	v2, err := s.ImportSiteCard(ctx, SiteImport{
		Source:        SiteSource{Site: "chub", URL: "https://chub.ai/characters/author/harbor-renamed", RemoteID: "42"},
		Asset:         imgGreeting,
		GalleryAssets: []string{gal2},
	})
	if err != nil || v2.CardID != cardID || v2.Result != SiteResultVersionSaved || v2.Duplicate || v2.Version != 2 {
		t.Fatalf("v2 = %+v, %v", v2, err)
	}

	// Artwork-only update (APNG frame delay changed).
	imgArt := putPNG(t, s, cardPNG(t, docGreeting, 25))
	v3, err := s.ImportSiteCard(ctx, SiteImport{
		Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/author/harbor-renamed", RemoteID: "42"},
		Asset:  imgArt,
	})
	if err != nil || v3.CardID != cardID || v3.Result != SiteResultVersionSaved || v3.Version != 3 {
		t.Fatalf("v3 artwork-only = %+v, %v", v3, err)
	}

	// Lorebook-only update.
	imgLore := putPNG(t, s, cardPNG(t, docLore, 25))
	v4, err := s.ImportSiteCard(ctx, SiteImport{
		Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/author/harbor-renamed", RemoteID: "42"},
		Asset:  imgLore,
	})
	if err != nil || v4.CardID != cardID || v4.Result != SiteResultVersionSaved || v4.Version != 4 {
		t.Fatalf("v4 lorebook-only = %+v, %v", v4, err)
	}

	// Working copy must still hold the local edit and show update_available.
	working, err := s.GetCard(ctx, cardID)
	if err != nil || !bytes.Contains(working.Document, []byte("LOCAL EDIT")) || !working.UpdateAvailable || working.CoverAsset == nil || *working.CoverAsset != imgV1 {
		t.Fatalf("upstream update overwrote working copy: %+v, %v", working, err)
	}
	if !slices.Contains(working.GalleryAssets, gal1) || !slices.Contains(working.GalleryAssets, gal2) {
		t.Fatalf("missing gallery assets: %+v", working.GalleryAssets)
	}

	// Verify ListCards reports update_available and never includes historical versions.
	cards, err := s.ListCards(ctx, 50, 0)
	if err != nil || len(cards) != 2 {
		t.Fatalf("expected 2 cards, got %d (%v)", len(cards), err)
	}
	var found bool
	for _, c := range cards {
		if c.ID == cardID {
			found = true
			if !c.UpdateAvailable {
				t.Fatal("ListCards did not report update_available")
			}
		}
	}
	if !found {
		t.Fatal("card missing from ListCards")
	}

	// Verify changed_fields summaries.
	list, err := s.ListCardVersions(ctx, cardID)
	if err != nil || len(list.Versions) != 4 || !list.UpdateAvailable || list.AppliedVersion == nil || *list.AppliedVersion != 1 || list.LatestUpstreamVersion == nil || *list.LatestUpstreamVersion != 4 {
		t.Fatalf("version list = %+v, %v", list, err)
	}
	byVer := map[int]CardVersionSummary{}
	for _, v := range list.Versions {
		byVer[v.Version] = v
	}
	for version, want := range map[int][]string{1: nil, 2: {"greetings"}, 3: {"artwork"}, 4: {"lorebook"}} {
		if !slices.Equal(byVer[version].ChangedFields, want) {
			t.Fatalf("v%d changed fields = %v, want %v", version, byVer[version].ChangedFields, want)
		}
	}
	books, err := s.ListLorebooks(ctx, 50, 0)
	if err != nil || slices.ContainsFunc(books, func(b LorebookSummary) bool { return b.ID == *byVer[4].LorebookID }) {
		t.Fatalf("the lorebook list shows an unapplied version: %+v, %v", books, err)
	}
	// Lorebook revision was reused for artwork-only v3.
	if byVer[2].LorebookID == nil || byVer[3].LorebookID == nil || *byVer[2].LorebookID != *byVer[3].LorebookID {
		t.Fatalf("expected v3 to reuse v2 lorebook snapshot: v2=%v v3=%v", byVer[2].LorebookID, byVer[3].LorebookID)
	}
	if byVer[4].LorebookID == nil || *byVer[4].LorebookID == *byVer[2].LorebookID {
		t.Fatalf("expected v4 to create new lorebook snapshot: v2=%v v4=%v", byVer[2].LorebookID, byVer[4].LorebookID)
	}

	// Conflicting remote_id on the same URL must not match or overwrite cardID.
	conflictDoc := `{"spec":"chara_card_v3","data":{"name":"Different Character","description":"other"}}`
	conflictImg := putPNG(t, s, cardPNG(t, conflictDoc, 10))
	otherCard, err := s.ImportSiteCard(ctx, SiteImport{
		Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/author/harbor-renamed", RemoteID: "999"},
		Asset:  conflictImg,
	})
	if err != nil || otherCard.CardID == cardID || otherCard.Result != SiteResultCreated {
		t.Fatalf("conflicting remote_id matched wrong card: %+v, %v", otherCard, err)
	}

	// Duplicate scan must exclude historical versions (no false duplicates between v1..v4).
	groups, err := s.ScanDuplicates(ctx)
	if err != nil || len(groups) != 0 {
		t.Fatalf("unexpected duplicate groups: %+v, %v", groups, err)
	}

	// Partial apply (artwork only) creates checkpoint v5 and preserves content, lorebook, note, rating, gallery.
	fFalse, fTrue := false, true
	if _, err := s.ApplyCardVersion(ctx, cardID, 4, ApplyCardVersionRequest{StateToken: "stale"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected stale token conflict, got %v", err)
	}
	partial, err := s.ApplyCardVersion(ctx, cardID, 4, ApplyCardVersionRequest{
		StateToken: list.StateToken, Content: &fFalse, Cover: &fTrue, Lorebook: &fFalse,
	})
	if err != nil || partial.CheckpointVersion == nil || *partial.CheckpointVersion != 5 {
		t.Fatalf("partial apply = %+v, %v", partial, err)
	}
	if partial.Card.CoverAsset == nil || *partial.Card.CoverAsset != imgLore || !bytes.Contains(partial.Card.Document, []byte("LOCAL EDIT")) || partial.Card.Rating != "like" || !bytes.Contains(partial.Card.Metadata, []byte("keep me")) {
		t.Fatalf("partial apply corrupted card: %+v", partial.Card)
	}
	if partial.AppliedVersion == nil || *partial.AppliedVersion != 1 {
		t.Fatalf("partial apply should keep applied_version at 1, got %v", partial.AppliedVersion)
	}

	// Full apply of v4 creates checkpoint v6, applies content + lorebook, clears update_available.
	sharedBookBefore, err := s.GetLorebook(ctx, working.Lorebook.ID, &working.Lorebook.Revision)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := s.ApplyCardVersion(ctx, cardID, 4, ApplyCardVersionRequest{StateToken: partial.StateToken})
	if err != nil || applied.CheckpointVersion == nil || *applied.CheckpointVersion != 6 || applied.AppliedVersion == nil || *applied.AppliedVersion != 4 || applied.Card.UpdateAvailable {
		t.Fatalf("full apply = %+v, %v", applied, err)
	}
	sharedBookAfter, err := s.GetLorebook(ctx, working.Lorebook.ID, &working.Lorebook.Revision)
	if err != nil || !bytes.Equal(sharedBookBefore.Document, sharedBookAfter.Document) {
		t.Fatalf("applying upstream version mutated previous lorebook: %v", err)
	}

	// Restore checkpoint v5 (local edit) without deleting history.
	restored, err := s.ApplyCardVersion(ctx, cardID, 5, ApplyCardVersionRequest{StateToken: applied.StateToken})
	if err != nil || restored.CheckpointVersion == nil || *restored.CheckpointVersion != 7 || !bytes.Contains(restored.Card.Document, []byte("LOCAL EDIT")) {
		t.Fatalf("restore checkpoint = %+v, %v", restored, err)
	}

	if restored.AppliedVersion == nil || *restored.AppliedVersion != 1 || !restored.Card.UpdateAvailable {
		t.Fatalf("a restored checkpoint must return to its own baseline: %+v", restored)
	}
	if books, err = s.ListLorebooks(ctx, 50, 0); err != nil || !slices.ContainsFunc(books, func(b LorebookSummary) bool { return b.ID == *byVer[4].LorebookID }) {
		t.Fatalf("the lorebook list omits an applied lorebook: %+v, %v", books, err)
	}

	// Restore older upstream v1 keeps history intact and marks update_available true again.
	restoredV1, err := s.ApplyCardVersion(ctx, cardID, 1, ApplyCardVersionRequest{StateToken: restored.StateToken})
	if err != nil || restoredV1.AppliedVersion == nil || *restoredV1.AppliedVersion != 1 || !restoredV1.Card.UpdateAvailable {
		t.Fatalf("restore v1 = %+v, %v", restoredV1, err)
	}

	// Card deletion cascades versions while preserving import receipts.
	imports, err := s.ListImports(ctx, cardID, 20, 0)
	if err != nil || len(imports) != 4 {
		t.Fatalf("expected 4 import receipts, got %d (%v)", len(imports), err)
	}
	if err := s.DeleteCard(ctx, cardID); err != nil {
		t.Fatal(err)
	}
	kept, err := s.GetImport(ctx, imports[0].ID)
	if err != nil || kept.CardID != nil {
		t.Fatalf("expected preserved detached import receipt, got %+v, %v", kept, err)
	}
}

func TestConcurrentSiteSavesAndAmbiguousSources(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	doc1 := `{"spec":"chara_card_v3","data":{"name":"Race Card","description":"v1"}}`
	doc2 := `{"spec":"chara_card_v3","data":{"name":"Race Card","description":"v2"}}`
	img1 := putPNG(t, s, cardPNG(t, doc1, 10))
	img2 := putPNG(t, s, cardPNG(t, doc2, 10))
	base := SiteImport{Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/a/race", RemoteID: "r1"}, Asset: img1}
	first, err := s.ImportSiteCard(ctx, base)
	if err != nil {
		t.Fatal(err)
	}

	// Concurrent identical saves of v2 must produce exactly one v2 row.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	results := make(chan SiteImportResult, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := s.ImportSiteCard(ctx, SiteImport{Source: base.Source, Asset: img2})
			if err != nil {
				errs <- err
				return
			}
			results <- res
		}()
	}
	wg.Wait()
	close(errs)
	close(results)
	for err := range errs {
		t.Fatalf("concurrent save failed: %v", err)
	}
	savedCount := 0
	for res := range results {
		if res.CardID != first.CardID || res.Version != 2 {
			t.Fatalf("unexpected concurrent result: %+v", res)
		}
		if res.Result == SiteResultVersionSaved {
			savedCount++
		}
	}
	if savedCount != 1 {
		t.Fatalf("expected exactly 1 version_saved among concurrent saves, got %d", savedCount)
	}
	list, err := s.ListCardVersions(ctx, first.CardID)
	if err != nil || len(list.Versions) != 2 {
		t.Fatalf("expected 2 versions, got %+v (%v)", list, err)
	}

	// Ambiguous source: two cards claiming the same remote_id must return ErrConflict.
	meta := json.RawMessage(`{"importSource":"url","importSourceSite":"chub","importSourceUrl":"https://chub.ai/characters/a/dup","importSourceRemoteId":"dup-id"}`)
	if _, err := s.CreateCard(ctx, json.RawMessage(`{"name":"Dup A"}`), nil, meta); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateCard(ctx, json.RawMessage(`{"name":"Dup B"}`), nil, meta); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportSiteCard(ctx, SiteImport{
		Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/a/dup", RemoteID: "dup-id"},
		Asset:  img2,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict for ambiguous source, got %v", err)
	}
}

func TestSchemaMigrationFromV7AndUnknownBaseline(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	dsn := url.URL{Scheme: "file", Path: filepath.Join(dir, databaseName)}
	q := dsn.Query()
	q.Add("_pragma", "foreign_keys(1)")
	dsn.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{schema, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6, schemaV7} {
		if _, err := db.Exec(m); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	// Prepare assets directory with one recoverable card PNG and one blank PNG.
	assetsDir := filepath.Join(dir, "assets")
	sTmp, err := Open(t.TempDir())
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	defer sTmp.Close()
	docOrig := `{"spec":"chara_card_v3","data":{"name":"Recoverable","description":"Original upstream"}}`
	origBytes := cardPNG(t, docOrig, 10)
	origAsset, err := sTmp.PutAsset(ctx, "image/png", bytes.NewReader(origBytes))
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	var blank bytes.Buffer
	if err := WriteDefaultCover(&blank); err != nil {
		db.Close()
		t.Fatal(err)
	}
	blankAsset, err := sTmp.PutAsset(ctx, "image/png", &blank)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	// Copy asset files into dir/assets.
	if err := copyFileForTest(filepath.Join(sTmp.assetsDir, origAsset.SHA256), filepath.Join(assetsDir, origAsset.SHA256)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := copyFileForTest(filepath.Join(sTmp.assetsDir, blankAsset.SHA256), filepath.Join(assetsDir, blankAsset.SHA256)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	// Chub can fill blank fields that the original PNG does not have.
	chubAsset, err := sTmp.PutAsset(ctx, "image/png", bytes.NewReader(cardPNG(t, `{"spec":"chara_card_v3","data":{"name":"Filled"}}`, 10)))
	if err != nil {
		t.Fatal(err)
	}
	if err := copyFileForTest(filepath.Join(sTmp.assetsDir, chubAsset.SHA256), filepath.Join(assetsDir, chubAsset.SHA256)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id, site string
		asset    Asset
		document string
	}{
		{"rec", "chub", origAsset, `{"spec":"chara_card_v3","data":{"name":"Recoverable","description":"Local edit"}}`},
		{"unk", "wyvern", blankAsset, `{"spec":"chara_card_v3","data":{"name":"Unknown","description":"Local wyvern edit"}}`},
		{"fill", "chub", chubAsset, `{"spec":"chara_card_v3","data":{"name":"Filled","description":"From the API"}}`},
		{"local", "", origAsset, `{"spec":"chara_card_v3","data":{"name":"Local file","description":"Original upstream"}}`},
	} {
		source := "{}"
		if c.site != "" {
			source = `{"site":"` + c.site + `","url":"https://example.com/` + c.id + `","remote_id":"` + c.id + `"}`
		}
		// Use one statement for each call. SQLite binds the same arguments to every statement.
		for _, stmt := range []struct {
			query string
			args  []any
		}{
			{"INSERT OR IGNORE INTO assets VALUES (?, 'image/png', ?, 100)", []any{c.asset.SHA256, c.asset.Size}},
			{"INSERT INTO cards VALUES (?, 'Card', ?, 100, 200)", []any{c.id, c.asset.SHA256}},
			{"INSERT INTO card_documents VALUES (?, ?)", []any{c.id, c.document}},
			{"INSERT INTO imports VALUES (?, 'card', ?, ?, NULL, NULL, ?, 100)", []any{"imp-" + c.id, c.asset.SHA256, c.id, source}},
		} {
			if _, err := db.Exec(stmt.query, stmt.args...); err != nil {
				db.Close()
				t.Fatal(err)
			}
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Ordinary open must refuse pending upgrade.
	if info, err := Inspect(dir); err != nil || info.State != StateUpgrade || info.Version != 7 {
		t.Fatalf("Inspect v7 = %+v, %v", info, err)
	}
	if _, err := OpenExisting(dir); !errors.Is(err, ErrUpgradeNeeded) {
		t.Fatalf("OpenExisting accepted v7 library: %v", err)
	}

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Recoverable card kept its local edit and recovered upstream v1.
	recCard, err := s.GetCard(ctx, "rec")
	if err != nil || !bytes.Contains(recCard.Document, []byte("Local edit")) {
		t.Fatalf("migration overwrote working copy: %+v, %v", recCard, err)
	}
	recVers, err := s.ListCardVersions(ctx, "rec")
	if err != nil || recVers.BaselineState != BaselineKnown || len(recVers.Versions) != 1 || recVers.AppliedVersion == nil || *recVers.AppliedVersion != 1 {
		t.Fatalf("rec versions = %+v, %v", recVers, err)
	}
	// Saving original v1 again returns unchanged without overwriting local edit.
	res, err := s.ImportSiteCard(ctx, SiteImport{
		Source: SiteSource{Site: "chub", URL: "https://example.com/rec", RemoteID: "rec"},
		Asset:  origAsset.SHA256,
	})
	if err != nil || res.CardID != "rec" || res.Result != SiteResultUnchanged {
		t.Fatalf("re-save recovered baseline = %+v, %v", res, err)
	}

	filled, err := s.GetCardVersion(ctx, "fill", 1)
	if err != nil || filled.Differences != (VersionDifferences{}) {
		t.Fatalf("filled site fields look like a local edit: %+v, %v", filled, err)
	}
	if local, err := s.ListCardVersions(ctx, "local"); err != nil || len(local.Versions) != 0 || local.BaselineState != BaselineUnknown {
		t.Fatalf("a local file became an upstream version: %+v, %v", local, err)
	}

	// Unknown baseline card establishes baseline on next site save without overwriting local content.
	unkVers, err := s.ListCardVersions(ctx, "unk")
	if err != nil || unkVers.BaselineState != BaselineUnknown || len(unkVers.Versions) != 0 {
		t.Fatalf("unk versions = %+v, %v", unkVers, err)
	}
	est, err := s.ImportSiteCard(ctx, SiteImport{
		Source:     SiteSource{Site: "wyvern", URL: "https://example.com/unk", RemoteID: "unk"},
		Document:   json.RawMessage(`{"spec":"chara_card_v3","data":{"name":"Unknown","description":"Upstream snapshot"}}`),
		CoverAsset: &blankAsset.SHA256,
	})
	if err != nil || est.CardID != "unk" || est.Result != SiteResultVersionSaved || est.Version != 1 {
		t.Fatalf("establish unknown baseline = %+v, %v", est, err)
	}
	unkAfter, err := s.GetCard(ctx, "unk")
	if err != nil || !bytes.Contains(unkAfter.Document, []byte("Local wyvern edit")) || !unkAfter.UpdateAvailable {
		t.Fatalf("establishing baseline overwrote local edit: %+v, %v", unkAfter, err)
	}
}

func TestDuplicateMergePreservesVersionsAndCheckpoints(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	docA := `{"spec":"chara_card_v3","data":{"name":"Merge Me","description":"Same","tags":["a"]}}`
	docB := `{"spec":"chara_card_v3","data":{"name":"Merge Me","description":"Same","tags":["a","b"]}}`
	docV2 := `{"spec":"chara_card_v3","data":{"name":"Merge Me","description":"Upstream v2","tags":["a","b"]}}`
	imgA := putPNG(t, s, cardPNG(t, docA, 10))
	imgB := putPNG(t, s, cardPNG(t, docB, 10))
	imgV2 := putPNG(t, s, cardPNG(t, docV2, 10))

	a, err := s.ImportSiteCard(ctx, SiteImport{Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/m/1", RemoteID: "m1"}, Asset: imgA})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.ImportSiteCard(ctx, SiteImport{Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/m/2", RemoteID: "m2"}, Asset: imgB})
	if err != nil {
		t.Fatal(err)
	}
	// A merge needs equal private metadata.
	cardA, err := s.GetCard(ctx, a.CardID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchCard(ctx, b.CardID, CardPatch{Metadata: cardA.Metadata}); err != nil {
		t.Fatal(err)
	}
	// Preview before adding a version on B.
	stalePreview, err := s.PreviewDuplicateMerge(ctx, a.CardID, b.CardID, imgA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportSiteCard(ctx, SiteImport{Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/m/2", RemoteID: "m2"}, Asset: imgV2}); err != nil {
		t.Fatal(err)
	}
	// Stale preview must be rejected after version history changed.
	if _, err := s.MergeDuplicates(ctx, a.CardID, b.CardID, imgA, stalePreview.StateToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected stale merge conflict after version change, got %v", err)
	}
	// Apply v2 on B to create a checkpoint on B as well, then merge B into A.
	bVers, err := s.ListCardVersions(ctx, b.CardID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyCardVersion(ctx, b.CardID, 2, ApplyCardVersionRequest{StateToken: bVers.StateToken}); err != nil {
		t.Fatal(err)
	}
	// Restore B back to v1 content so merge is allowed (matching text aside from tags).
	bVers2, err := s.ListCardVersions(ctx, b.CardID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyCardVersion(ctx, b.CardID, 1, ApplyCardVersionRequest{StateToken: bVers2.StateToken}); err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewDuplicateMerge(ctx, a.CardID, b.CardID, imgA)
	if err != nil || len(preview.BlockedReasons) != 0 {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	if _, err := s.MergeDuplicates(ctx, a.CardID, b.CardID, imgA, preview.StateToken); err != nil {
		t.Fatal(err)
	}
	mergedVers, err := s.ListCardVersions(ctx, a.CardID)
	if err != nil {
		t.Fatal(err)
	}
	// A had v1; B had v1, v2, checkpoint v3, checkpoint v4 -> 5 total preserved on A.
	if len(mergedVers.Versions) != 5 {
		t.Fatalf("expected 5 preserved versions after merge, got %d: %+v", len(mergedVers.Versions), mergedVers.Versions)
	}
	// The version numbers in the checkpoints must follow the moved versions.
	for version, want := range map[int]string{4: `{"applied_version":2}`, 5: `{"applied_version":3}`} {
		got, err := s.GetCardVersion(ctx, a.CardID, version)
		if err != nil || got.Kind != VersionKindCheckpoint || string(got.Source) != want {
			t.Fatalf("merged checkpoint v%d = %+v, %v", version, got, err)
		}
	}
	if !mergedVers.UpdateAvailable || *mergedVers.AppliedVersion != 1 {
		t.Fatalf("the merge lost a pending update: %+v", mergedVers)
	}
}

func TestReadOnlyStoreBlocksVersionWrites(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	w, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	img := putPNG(t, w, cardPNG(t, `{"spec":"chara_card_v3","data":{"name":"RO Card","description":"v1"}}`, 10))
	created, err := w.ImportSiteCard(ctx, SiteImport{Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/a/ro"}, Asset: img})
	if err != nil {
		w.Close()
		t.Fatal(err)
	}
	list, err := w.ListCardVersions(ctx, created.CardID)
	if err != nil {
		w.Close()
		t.Fatal(err)
	}
	changed := putPNG(t, w, cardPNG(t, `{"spec":"chara_card_v3","data":{"name":"RO Card","description":"v2"}}`, 10))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	ro, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if _, err := ro.ListCardVersions(ctx, created.CardID); err != nil {
		t.Fatalf("read-only ListCardVersions failed: %v", err)
	}
	if _, err := ro.GetCardVersion(ctx, created.CardID, 1); err != nil {
		t.Fatalf("read-only GetCardVersion failed: %v", err)
	}
	if _, err := ro.ApplyCardVersion(ctx, created.CardID, 1, ApplyCardVersionRequest{StateToken: list.StateToken}); err == nil {
		t.Fatal("read-only store accepted ApplyCardVersion")
	}
	if _, err := ro.ImportSiteCard(ctx, SiteImport{Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/a/ro"}, Asset: changed}); err == nil {
		t.Fatal("read-only store accepted ImportSiteCard")
	}
}

func TestSiteSaveEdgeCases(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	save := func(in SiteImport) SiteImportResult {
		t.Helper()
		result, err := s.ImportSiteCard(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	doc := json.RawMessage(`{"data":{"name":"Edge","description":"v1"}}`)
	cover := putPNG(t, s, cardPNG(t, `{"name":"cover"}`, 10))
	source := SiteSource{Site: "wyvern", URL: "https://app.wyvern.chat/characters/edge", RemoteID: "edge"}
	first := save(SiteImport{Source: source, Document: doc, CoverAsset: &cover})

	// A failed cover download is not an upstream change.
	if got := save(SiteImport{Source: source, Document: doc}); got.Result != SiteResultUnchanged {
		t.Fatalf("a missing cover made a version: %+v", got)
	}
	// The same URL without a remote ID still matches, without gallery images.
	byURL := SiteSource{Site: "wyvern", URL: source.URL + "/?tab=1"}
	if got := save(SiteImport{Source: byURL, Document: json.RawMessage(`{"data":{"name":"Edge","description":"v2"}}`), CoverAsset: &cover}); got.CardID != first.CardID || got.Result != SiteResultVersionSaved || got.Version != 2 {
		t.Fatalf("same URL with changed text: %+v", got)
	}
	// A similar card from another site is a duplicate, not an update.
	other := putPNG(t, s, cardPNG(t, `{"name":"cover"}`, 99))
	if got := save(SiteImport{Source: SiteSource{Site: "jannyai", URL: "https://jannyai.com/characters/edge"}, Document: doc, CoverAsset: &other}); got.CardID != first.CardID || got.Result != SiteResultUnchanged || !got.Duplicate {
		t.Fatalf("other site: %+v", got)
	}
	if list, err := s.ListCardVersions(ctx, first.CardID); err != nil || len(list.Versions) != 2 {
		t.Fatalf("other site changed the history: %+v, %v", list, err)
	}

	// The edited copy of a local file keeps its edits and gains the file as its baseline.
	file := putPNG(t, s, cardPNG(t, `{"data":{"name":"From a file","description":"original"}}`, 10))
	local, err := s.Import(ctx, ImportRequest{Kind: "card", Asset: file})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchCard(ctx, *local.CardID, CardPatch{Document: json.RawMessage(`{"data":{"name":"From a file","description":"edited"}}`)}); err != nil {
		t.Fatal(err)
	}
	if got := save(SiteImport{Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/a/file"}, Asset: file}); got.CardID != *local.CardID || got.Result != SiteResultUnchanged || got.Version != 1 {
		t.Fatalf("saved local original: %+v", got)
	}
	card, err := s.GetCard(ctx, *local.CardID)
	if err != nil || card.UpdateAvailable || !bytes.Contains(card.Document, []byte("edited")) {
		t.Fatalf("local original: %+v, %v", card, err)
	}
}

func TestMergeWithoutPendingUpdatesShowsNoUpdate(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var ids, covers []string
	for _, tags := range []string{`["a"]`, `["a","b"]`} {
		covers = append(covers, putPNG(t, s, cardPNG(t, `{"data":{"name":"Twin","tags":`+tags+`}}`, 10)))
		saved, err := s.ImportSiteCard(ctx, SiteImport{Source: SiteSource{Site: "chub", URL: "https://chub.ai/characters/twin/" + covers[len(covers)-1]}, Asset: covers[len(covers)-1]})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.PatchCard(ctx, saved.CardID, CardPatch{Metadata: json.RawMessage(`{}`)}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, saved.CardID)
	}
	p, err := s.PreviewDuplicateMerge(ctx, ids[0], ids[1], covers[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MergeDuplicates(ctx, ids[0], ids[1], covers[0], p.StateToken); err != nil {
		t.Fatal(err)
	}
	if list, err := s.ListCardVersions(ctx, ids[0]); err != nil || len(list.Versions) != 2 || list.UpdateAvailable {
		t.Fatalf("merged history: %+v, %v", list, err)
	}
}

func copyFileForTest(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0600)
}
