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
	"reflect"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/api"
	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

// Two one-pixel animation frames.
const testAPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACGFjVEwAAAACAAAAAPONk3AAAAAaZmNUTAAAAAAAAAABAAAAAQAAAAAAAAAAAAEACgAAWn8w0AAAAA1JREFUeJxj+M/A8B8ABQAB/4mZPR0AAAAaZmNUTAAAAAEAAAABAAAAAQAAAAAAAAAAAAEACgAAwQzaBAAAABFmZEFUAAAAAnicY2Bg+P8fAAMCAf/1e6XXAAAAAElFTkSuQmCC"

func desktopFixture(t *testing.T) (*desktop.Library, *libraryclient.Client, *store.Store) {
	t.Helper()
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	companion := httptest.NewUnstartedServer(nil)
	companion.Config.Handler = api.New(db, companion.Listener.Addr().String(), "", token, nil)
	companion.Start()
	t.Cleanup(companion.Close)
	client, err := libraryclient.Connect(ctx, companion.Listener.Addr().(*net.TCPAddr).Port, token, db.LibraryID())
	if err != nil {
		t.Fatal(err)
	}
	library := desktop.NewLibrary(client)
	if library.LibraryID() != db.LibraryID() {
		t.Fatal("library identity did not match")
	}

	return library, client, db
}

func TestDesktopLibraryRoutes(t *testing.T) {
	library, client, _ := desktopFixture(t)
	ctx := t.Context()

	// The HTTP asset path must not flatten the animation.
	apng, err := base64.StdEncoding.DecodeString(testAPNG)
	if err != nil {
		t.Fatal(err)
	}
	asset, err := client.PutAsset(ctx, "image/apng", bytes.NewReader(apng))
	if err != nil {
		t.Fatal(err)
	}
	card, err := library.CreateCard(ctx, libraryclient.NewCard{
		Document:   json.RawMessage(`{"name":"Wails test card","character_book":{"name":"Linked lore","entries":[]}}`),
		CoverAsset: &asset.SHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	cards, err := library.ListCards(ctx, 20, 0)
	if err != nil || len(cards) != 1 || cards[0].Title != "Wails test card" {
		t.Fatalf("unexpected cards: %+v, %v", cards, err)
	}
	card, err = library.GetCard(ctx, card.ID)
	if err != nil || card.Lorebook == nil || card.CoverAsset == nil {
		t.Fatalf("expected cover and lorebook link: %+v, %v", card, err)
	}
	book, err := library.GetLorebook(ctx, card.Lorebook.ID, &card.Lorebook.Revision)
	if err != nil || book.Title != "Linked lore" {
		t.Fatalf("unexpected linked lore: %+v, %v", book, err)
	}

	// Match Wails's prefix stripping before invoking the same-origin handler.
	handler := http.StripPrefix(desktop.AssetRoute, library)
	get := func(method, sha string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, desktop.AssetRoute+"/"+sha, nil))
		return w
	}
	got := get(http.MethodGet, *card.CoverAsset)
	if got.Code != http.StatusOK || got.Header().Get("Content-Type") != "image/png" || !bytes.Equal(got.Body.Bytes(), apng) {
		t.Fatalf("cover did not stream byte-for-byte: %d %v", got.Code, got.Header())
	}
	if got.Header().Get("Authorization") != "" || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected asset headers: %v", got.Header())
	}
	thumb := get(http.MethodGet, "thumb/"+asset.SHA256)
	still, err := png.Decode(thumb.Body)
	if thumb.Code != http.StatusOK || err != nil || still.Bounds() != image.Rect(0, 0, 1, 1) {
		t.Fatalf("thumbnail did not contain a still PNG: %d, %v", thumb.Code, err)
	}
	r, g, b, a := still.At(0, 0).RGBA()
	if r != 0xffff || g != 0 || b != 0 || a != 0xffff {
		t.Fatalf("thumbnail did not show the default red APNG frame: %04x %04x %04x %04x", r, g, b, a)
	}

	var portrait bytes.Buffer
	size := image.Rect(0, 400, 600, 1200)
	if err := png.Encode(&portrait, image.NewRGBA(size)); err != nil {
		t.Fatal(err)
	}
	large, err := client.PutAsset(ctx, "image/png", &portrait)
	if err != nil {
		t.Fatal(err)
	}
	resized, err := png.Decode(get(http.MethodGet, "thumb/"+large.SHA256).Body)
	if err != nil || resized.Bounds() != image.Rect(0, 0, 240, 320) {
		t.Fatalf("expected a 240 by 320 thumbnail, got %v, %v", resized, err)
	}
	portrait.Reset()
	if err := png.Encode(&portrait, image.NewPaletted(image.Rect(0, 0, 8193, 1), color.Palette{color.Black})); err != nil {
		t.Fatal(err)
	}
	oversize, err := client.PutAsset(ctx, "image/png", &portrait)
	if err != nil {
		t.Fatal(err)
	}
	if got := get(http.MethodGet, "thumb/"+oversize.SHA256); got.Code != http.StatusUnprocessableEntity {
		t.Fatalf("thumbnail route accepted an image above the dimension limit: %d", got.Code)
	}

	if got := get(http.MethodPost, asset.SHA256); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("asset route accepted a write: %d", got.Code)
	}
	if got := get(http.MethodGet, strings.Repeat("0", 64)); got.Code != http.StatusNotFound {
		t.Fatalf("missing asset: %d", got.Code)
	}
	jsonAsset, err := client.PutAsset(ctx, "application/json", strings.NewReader(`{"name":"private source"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := get(http.MethodGet, jsonAsset.SHA256); got.Code != http.StatusNotFound || strings.Contains(got.Body.String(), "private source") {
		t.Fatalf("image route exposed a JSON asset: %d %q", got.Code, got.Body.String())
	}
}

func TestDesktopEditor(t *testing.T) {
	library, client, _ := desktopFixture(t)
	ctx := t.Context()
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	cover, err := client.PutAsset(ctx, "image/png", &imageBytes)
	if err != nil {
		t.Fatal(err)
	}
	// Large extension values cannot round-trip through JavaScript numbers.
	card, err := library.CreateCard(ctx, libraryclient.NewCard{
		CoverAsset: &cover.SHA256,
		Document:   json.RawMessage(`{"spec":"chara_card_v3","data":{"name":"Original","extensions":{"large":9007199254740993},"character_book":{"name":"Linked lore","entries":[]}}}`),
		Metadata:   json.RawMessage(`{"importSource":"url","large":9007199254740995}`),
	})
	if err != nil || card.EditVersion == "" || card.Lorebook == nil {
		t.Fatalf("could not read edit version and lorebook: %+v, %v", card, err)
	}
	note := "Private draft"
	notesOnly, err := library.SaveCardEdits(ctx, card.ID, card.EditVersion, nil, &note)
	if err != nil || notesOnly.UpdatedAt != card.UpdatedAt || !bytes.Equal(notesOnly.Document, card.Document) ||
		!bytes.Contains(notesOnly.Metadata, []byte(`"privateNote":"Private draft"`)) || !bytes.Contains(notesOnly.Metadata, []byte("9007199254740995")) {
		t.Fatalf("notes-only save touched card text or lost metadata: %+v, %v", notesOnly, err)
	}
	name := map[string]json.RawMessage{"name": json.RawMessage(`"Edited"`)}
	if _, err := library.SaveCardEdits(ctx, card.ID, card.EditVersion, name, nil); err == nil {
		t.Fatal("desktop editor accepted a stale snapshot")
	}
	_, err = client.PatchCard(ctx, card.ID, store.CardPatch{
		Document: json.RawMessage(`{"name":"Stale overwrite"}`), IfEditVersion: card.EditVersion,
	})
	var failure *libraryclient.HTTPError
	if !errors.As(err, &failure) || failure.Status != http.StatusConflict {
		t.Fatalf("companion accepted a stale patch: %v", err)
	}
	for _, invalid := range []map[string]json.RawMessage{
		{"name": json.RawMessage(`" "`)},
		{"tags": json.RawMessage(`[null]`)},
		{"character_book": json.RawMessage(`null`)},
	} {
		if _, err := library.SaveCardEdits(ctx, card.ID, notesOnly.EditVersion, invalid, nil); err == nil {
			t.Fatalf("invalid fields accepted: %v", invalid)
		}
	}
	updated, err := library.SaveCardEdits(ctx, card.ID, notesOnly.EditVersion, name, nil)
	if err != nil || updated.Title != "Edited" || !reflect.DeepEqual(updated.Lorebook, card.Lorebook) ||
		updated.CoverAsset == nil || *updated.CoverAsset != cover.SHA256 ||
		!bytes.Equal(updated.Metadata, notesOnly.Metadata) || !bytes.Contains(updated.Document, []byte("9007199254740993")) {
		t.Fatalf("edit lost fields or the lorebook link: %+v, %v", updated, err)
	}
	rated, err := library.SetCardRating(ctx, card.ID, "dislike", "")
	if err != nil || rated.Rating != "dislike" || rated.UpdatedAt != updated.UpdatedAt || rated.EditVersion != updated.EditVersion {
		t.Fatalf("desktop SetCardRating failed or changed edit metadata: %+v, %v", rated, err)
	}
	if err := library.DeleteCard(ctx, card.ID); err != nil {
		t.Fatal(err)
	}
	ratings, err := client.ListRatings(ctx, "dislike", 10, 0)
	if err != nil || len(ratings) != 1 || ratings[0].CardID != nil || ratings[0].CardTitle != "Edited" {
		t.Fatalf("client ListRatings missing detached rating: %+v, %v", ratings, err)
	}
}
