package desktop_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/api"
	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

func makeSolidPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, c)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDuplicateReviewScenariosAndReadOnly(t *testing.T) {
	library, client, db := desktopFixture(t)
	ctx := t.Context()

	// Empty library scan.
	empty, err := library.ScanDuplicates(ctx)
	if err != nil || len(empty.Groups) != 0 || empty.Groups == nil || !empty.DuplicateReviewSupported {
		t.Fatalf("empty scan: %+v, %v", empty, err)
	}

	coverA, err := client.PutAsset(ctx, "image/png", bytes.NewReader(makeSolidPNG(t, color.RGBA{255, 0, 0, 255})))
	if err != nil {
		t.Fatal(err)
	}
	coverB, err := client.PutAsset(ctx, "image/png", bytes.NewReader(makeSolidPNG(t, color.RGBA{0, 0, 255, 255})))
	if err != nil {
		t.Fatal(err)
	}
	galleryShared, err := client.PutAsset(ctx, "image/png", bytes.NewReader(makeSolidPNG(t, color.RGBA{0, 255, 0, 255})))
	if err != nil {
		t.Fatal(err)
	}
	galleryOnly, err := client.PutAsset(ctx, "image/png", bytes.NewReader(makeSolidPNG(t, color.RGBA{255, 255, 0, 255})))
	if err != nil {
		t.Fatal(err)
	}

	// Build 23 vs 24 tags for the synthetic Tammy Weller case.
	tags23, _ := json.Marshal([]string{"t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10", "t11", "t12", "t13", "t14", "t15", "t16", "t17", "t18", "t19", "t20", "t21", "t22", "t23"})
	tags24, _ := json.Marshal([]string{"t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10", "t11", "t12", "t13", "t14", "t15", "t16", "t17", "t18", "t19", "t20", "t21", "t22", "t23", "extra-tag"})

	tammyDoc := func(tags json.RawMessage) json.RawMessage {
		return json.RawMessage(`{"spec":"chara_card_v2","data":{"name":"Tammy Weller","description":"Identical body text","personality":"Calm","scenario":"Harbor","first_mes":"Hello there","tags":` + string(tags) + `,"extensions":{"n":9007199254740993}}}`)
	}
	tammyA, err := db.ImportSiteCard(ctx, store.SiteImport{
		Source:        store.SiteSource{Site: "chub", URL: "https://chub.ai/characters/a/tammy", RemoteID: "1"},
		Document:      tammyDoc(tags23),
		CoverAsset:    &coverA.SHA256,
		Filename:      "tammy-a.png",
		GalleryAssets: []string{galleryShared.SHA256, galleryOnly.SHA256},
	})
	if err != nil {
		t.Fatal(err)
	}
	tammyB, err := library.CreateCard(ctx, libraryclient.NewCard{
		Document:   tammyDoc(tags24),
		CoverAsset: &coverB.SHA256,
		Metadata:   json.RawMessage(`{"importSource":"url","importSourceUrl":"https://chub.ai/characters/a/tammy","sourceFileName":"tammy-b.png","privateNote":"Different note"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Add real card import receipts on tammyA and tammyB (two receipts on tammyB, distinct original assets).
	origA, err := client.PutAsset(ctx, "application/json", bytes.NewReader(tammyDoc(tags23)))
	if err != nil {
		t.Fatal(err)
	}
	origB1, err := client.PutAsset(ctx, "application/json", bytes.NewReader(tammyDoc(tags24)))
	if err != nil {
		t.Fatal(err)
	}
	origB2, err := client.PutAsset(ctx, "application/json", bytes.NewReader(json.RawMessage(`{"data":{"name":"Tammy Weller","description":"Identical body text","tags":["t1","t2","t3","t4","t5","t6","t7","t8","t9","t10","t11","t12","t13","t14","t15","t16","t17","t18","t19","t20","t21","t22","t23","extra-tag","receipt-2"]}}`)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Import(ctx, store.ImportRequest{
		Kind:   "card",
		Asset:  origA.SHA256,
		CardID: &tammyA.CardID,
		Source: json.RawMessage(`{"site":"chub","url":"https://chub.ai/characters/a/tammy","filename":"tammy-a.json"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Import(ctx, store.ImportRequest{
		Kind:   "card",
		Asset:  origB1.SHA256,
		CardID: &tammyB.ID,
		Source: json.RawMessage(`{"site":"botbooru","url":"https://botbooru.com/post/2","filename":"tammy-b.json"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Import(ctx, store.ImportRequest{
		Kind:   "card",
		Asset:  origB2.SHA256,
		CardID: &tammyB.ID,
		Source: json.RawMessage(`{"site":"chub","url":"https://chub.ai/characters/a/tammy","filename":"tammy-b-2.json"}`),
	}); err != nil {
		t.Fatal(err)
	}

	// Exact + mixed 3-card group with lorebook and large-int metadata conflict.
	mixedDoc1 := json.RawMessage(`{"data":{"name":"Mixed Trio","description":"Same text","tags":["alpha"]}}`)
	mixedDoc2 := json.RawMessage(`{"data":{"name":"Mixed Trio","description":"Same text","tags":["alpha","beta"]}}`)
	book1, err := library.CreateLorebook(ctx, json.RawMessage(`{"name":"Book One","entries":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	bookRev2, err := library.ReviseLorebook(ctx, book1.ID, json.RawMessage(`{"name":"Book One v2","entries":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	mixed1, err := library.CreateCard(ctx, libraryclient.NewCard{
		Document:   mixedDoc1,
		CoverAsset: &coverA.SHA256,
		Metadata:   json.RawMessage(`{"large":9007199254740993}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	mixed2, err := library.CreateCard(ctx, libraryclient.NewCard{
		Document:   mixedDoc1,
		CoverAsset: &coverA.SHA256,
		Metadata:   json.RawMessage(`{"large":9007199254740992}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	mixed3, err := library.CreateCard(ctx, libraryclient.NewCard{
		Document:   mixedDoc2,
		CoverAsset: &coverB.SHA256,
		Metadata:   json.RawMessage(`{"privateNote":"   "}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	pin1, _ := json.Marshal(store.BookLink{ID: book1.ID, PinnedRevision: &book1.Revision})
	follow, _ := json.Marshal(store.BookLink{ID: book1.ID, PinnedRevision: nil})
	if _, err := library.PatchCard(ctx, mixed1.ID, store.CardPatch{Lorebook: pin1}); err != nil {
		t.Fatal(err)
	}
	if _, err := library.PatchCard(ctx, mixed2.ID, store.CardPatch{Lorebook: follow}); err != nil {
		t.Fatal(err)
	}
	if bookRev2.Revision != 2 {
		t.Fatalf("unexpected revision: %d", bookRev2.Revision)
	}

	// Same name, different greeting/prompt/version: must NOT appear in scan.
	for _, doc := range []string{
		`{"data":{"name":"Shared Name","first_mes":"Hello 1","character_version":"1.0"}}`,
		`{"data":{"name":"Shared Name","first_mes":"Hello 2","character_version":"1.0"}}`,
		`{"data":{"name":"Shared Name","first_mes":"Hello 1","system_prompt":"Alt"}}`,
		`{"data":{"name":"Shared Name","first_mes":"Hello 1","character_version":"2.0"}}`,
	} {
		if _, err := library.CreateCard(ctx, libraryclient.NewCard{Document: json.RawMessage(doc)}); err != nil {
			t.Fatal(err)
		}
	}

	// Legacy Ardia migration receipt pair (identical docs, different covers).
	ardiaRes, err := db.CopyArdiaCard(ctx, "ardia-src-1", store.ArdiaCardCopy{
		Document:   json.RawMessage(`{"data":{"name":"Ardia Card","description":"Migrated","tags":["legacy"]}}`),
		CoverAsset: &coverA.SHA256,
		ImportedAt: 1700000000000,
		UpdatedAt:  1700000000000,
		Metadata:   json.RawMessage(`{"privateNote":"Original legacy note"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	newNote := "Updated after migration"
	ardiaCard, err := library.GetCard(ctx, ardiaRes.CardID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.SaveCardEdits(ctx, ardiaRes.CardID, ardiaCard.EditVersion, nil, &newNote); err != nil {
		t.Fatal(err)
	}
	ardiaPeer, err := library.CreateCard(ctx, libraryclient.NewCard{
		Document:   json.RawMessage(`{"data":{"name":"Ardia Card","description":"Migrated","tags":["legacy"]}}`),
		CoverAsset: &coverB.SHA256,
	})
	if err != nil {
		t.Fatal(err)
	}

	scan, err := library.ScanDuplicates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(scan.Groups) != 3 {
		t.Fatalf("expected 3 groups (Tammy, Mixed Trio, Ardia), got %d: %+v", len(scan.Groups), scan.Groups)
	}

	// Tammy Weller comparison.
	tammyCmp, err := library.CompareDuplicateCards(ctx, tammyA.CardID, tammyB.ID)
	if err != nil {
		t.Fatal(err)
	}
	if tammyCmp.Classification != "near" || !tammyCmp.TagsOnlyDifference || tammyCmp.CoverEqual || len(tammyCmp.DocumentDiffs) != 0 {
		t.Fatalf("tammy comparison mismatch: %+v", tammyCmp)
	}
	if !tammyCmp.MetadataConflict || !tammyCmp.PrivateNoteConflict || tammyCmp.CardB.PrivateNote != "Different note" {
		t.Fatalf("tammy metadata/note conflict missing: %+v", tammyCmp)
	}
	if len(tammyCmp.GalleryOnlyA) != 2 || len(tammyCmp.GalleryOnlyB) != 0 {
		t.Fatalf("tammy gallery diff: shared=%v onlyA=%v onlyB=%v", tammyCmp.GalleryShared, tammyCmp.GalleryOnlyA, tammyCmp.GalleryOnlyB)
	}
	if !strings.Contains(tammyCmp.ProvenanceNote, "different original file assets") {
		t.Fatalf("missing provenance warning: %q", tammyCmp.ProvenanceNote)
	}
	if len(tammyCmp.CardA.Imports) != 1 || len(tammyCmp.CardB.Imports) != 2 {
		t.Fatalf("unexpected import receipt counts: A=%d B=%d", len(tammyCmp.CardA.Imports), len(tammyCmp.CardB.Imports))
	}
	// Verify review operations did not mutate Tammy A or Tammy B.
	afterA, err := library.GetCard(ctx, tammyA.CardID)
	if err != nil {
		t.Fatal(err)
	}
	afterB, err := library.GetCard(ctx, tammyB.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterA.EditVersion != tammyCmp.CardA.EditVersion || afterB.EditVersion != tammyCmp.CardB.EditVersion || afterB.UpdatedAt != tammyB.UpdatedAt {
		t.Fatal("duplicate review mutated card data")
	}

	// Mixed trio: exact pair (large int metadata diff) and near pair (whitespace privateNote diff + lorebook conflict).
	mixedExact, err := library.CompareDuplicateCards(ctx, mixed1.ID, mixed2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if mixedExact.Classification != "exact" || !mixedExact.MetadataConflict || !mixedExact.LorebookConflict {
		t.Fatalf("mixed exact pair: %+v", mixedExact)
	}
	if len(mixedExact.MetadataDiffs) != 1 || mixedExact.MetadataDiffs[0].ValueA != "9007199254740993" || mixedExact.MetadataDiffs[0].ValueB != "9007199254740992" {
		t.Fatalf("large-int metadata precision lost: %+v", mixedExact.MetadataDiffs)
	}
	mixedNear, err := library.CompareDuplicateCards(ctx, mixed1.ID, mixed3.ID)
	if err != nil {
		t.Fatal(err)
	}
	if mixedNear.Classification != "near" || !mixedNear.LorebookConflict || !strings.Contains(mixedNear.LorebookNote, "Only one card") {
		t.Fatalf("mixed near pair: %+v", mixedNear)
	}
	if !mixedNear.MetadataConflict || !mixedNear.PrivateNoteConflict || mixedNear.CardB.PrivateNote != "   " || len(mixedNear.MetadataDiffs) != 1 || mixedNear.MetadataDiffs[0].Label != "large" {
		t.Fatalf("whitespace-only privateNote or large metadata diff unexpected: privateConflict=%v noteB=%q diffs=%+v", mixedNear.PrivateNoteConflict, mixedNear.CardB.PrivateNote, mixedNear.MetadataDiffs)
	}

	// Legacy Ardia receipt comparison: document equal, cover different, receipt metadata changed.
	ardiaCmp, err := library.CompareDuplicateCards(ctx, ardiaRes.CardID, ardiaPeer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ardiaCmp.Classification != "near" || !ardiaCmp.DocumentEqual || ardiaCmp.CoverEqual {
		t.Fatalf("ardia classification: %+v", ardiaCmp)
	}
	if !ardiaCmp.ArdiaChecked || !ardiaCmp.ArdiaConflict || ardiaCmp.CardA.ArdiaReceipt == nil || !ardiaCmp.CardA.ArdiaReceipt.MetadataChanged {
		t.Fatalf("ardia receipt mismatch: %+v", ardiaCmp)
	}
	if !strings.Contains(ardiaCmp.ProvenanceNote, "Neither card") {
		t.Fatalf("expected missing provenance note, got %q", ardiaCmp.ProvenanceNote)
	}

	// Changed and deleted cards after scan.
	if _, err := library.PatchCard(ctx, mixed3.ID, store.CardPatch{Document: json.RawMessage(`{"data":{"name":"Mixed Trio","description":"Edited after scan","tags":["alpha","beta"]}}`)}); err != nil {
		t.Fatal(err)
	}
	staleCmp, err := library.CompareDuplicateCards(ctx, mixed1.ID, mixed3.ID)
	if err != nil {
		t.Fatal(err)
	}
	if staleCmp.Classification != "different" {
		t.Fatalf("expected different after edit, got %q", staleCmp.Classification)
	}
	if err := library.DeleteCard(ctx, mixed2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := library.CompareDuplicateCards(ctx, mixed1.ID, mixed2.ID); err == nil || !strings.Contains(err.Error(), "no longer exists") {
		t.Fatalf("expected deleted-card error, got %v", err)
	}
}

func TestDuplicateReviewOlderCompanionAndErrors(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))

	// Simulated older companion without duplicate_review capability or endpoints.
	oldServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CCM-Library-ID", db.LibraryID())
		if r.URL.Path == "/v1/health" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"api_version":1}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer oldServer.Close()
	oldClient, err := libraryclient.Connect(ctx, oldServer.Listener.Addr().(*net.TCPAddr).Port, token, db.LibraryID())
	if err != nil {
		t.Fatal(err)
	}
	if oldClient.SupportsDuplicateReview() {
		t.Fatal("older companion should not report duplicate review support")
	}
	oldDesktop := desktop.NewLibrary(oldClient)
	if _, err := oldDesktop.ScanDuplicates(ctx); err == nil || !strings.Contains(err.Error(), "Restart the companion") {
		t.Fatalf("expected older companion message, got %v", err)
	}

	// Simulated 1fd8c20 companion: /v1/duplicate-cards works, but no duplicate_review health flag.
	cardA, err := db.CreateCard(ctx, json.RawMessage(`{"name":"Legacy","description":"Same"}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	cardB, err := db.CreateCard(ctx, json.RawMessage(`{"name":"Legacy","description":"Same"}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	midServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/health" {
			w.Header().Set("X-CCM-Library-ID", db.LibraryID())
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"api_version":1}`))
			return
		}
		api.New(db, r.Host, "", token, nil).ServeHTTP(w, r)
	}))
	defer midServer.Close()
	midClient, err := libraryclient.Connect(ctx, midServer.Listener.Addr().(*net.TCPAddr).Port, token, db.LibraryID())
	if err != nil {
		t.Fatal(err)
	}
	midDesktop := desktop.NewLibrary(midClient)
	scan, err := midDesktop.ScanDuplicates(ctx)
	if err != nil || scan.DuplicateReviewSupported || len(scan.Groups) != 1 {
		t.Fatalf("mid companion scan: %+v, %v", scan, err)
	}
	cmp, err := midDesktop.CompareDuplicateCards(ctx, cardA.ID, cardB.ID)
	if err != nil || cmp.ArdiaChecked || !strings.Contains(cmp.ArdiaNote, "duplicate_review") {
		t.Fatalf("mid companion compare: %+v, %v", cmp, err)
	}

	// Simulated 413 oversized scan error.
	tooLarge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CCM-Library-ID", db.LibraryID())
		if r.URL.Path == "/v1/health" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"api_version":1,"duplicate_review":1}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_, _ = w.Write([]byte(`{"error":"Content too large"}`))
	}))
	defer tooLarge.Close()
	largeClient, err := libraryclient.Connect(ctx, tooLarge.Listener.Addr().(*net.TCPAddr).Port, token, db.LibraryID())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := desktop.NewLibrary(largeClient).ScanDuplicates(ctx); err == nil || !strings.Contains(err.Error(), "32 MiB") {
		t.Fatalf("expected 413 limit message, got %v", err)
	}
	tooLarge.Close()
	if _, err := desktop.NewLibrary(largeClient).ScanDuplicates(ctx); err == nil || !strings.Contains(err.Error(), "unavailable") || errors.Is(err, nil) {
		t.Fatalf("expected unavailable message, got %v", err)
	}
}
