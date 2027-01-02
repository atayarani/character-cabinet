package libraryclient_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/atayarani/character-cabinet/internal/api"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

const twoFramePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACGFjVEwAAAACAAAAAPONk3AAAAAaZmNUTAAAAAAAAAABAAAAAQAAAAAAAAAAAAEACgAAWn8w0AAAAA1JREFUeJxj+M/A8B8ABQAB/4mZPR0AAAAaZmNUTAAAAAEAAAABAAAAAQAAAAAAAAAAAAEACgAAwQzaBAAAABFmZEFUAAAAAnicY2Bg+P8fAAMCAf/1e6XXAAAAAElFTkSuQmCC"

func temporaryStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func mustStatus(t *testing.T, err error, status int) {
	t.Helper()
	var failure *libraryclient.HTTPError
	if !errors.As(err, &failure) || failure.Status != status {
		t.Fatalf("got %v, want HTTP %d", err, status)
	}
}

func TestClientAgainstCompanion(t *testing.T) {
	ctx := t.Context()
	db, otherDB := temporaryStore(t), temporaryStore(t)
	var current atomic.Pointer[store.Store]
	current.Store(db)
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.New(current.Load(), r.Host, "", token, nil).ServeHTTP(w, r)
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port

	badToken := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	_, err := libraryclient.Connect(ctx, port, badToken, "")
	mustStatus(t, err, http.StatusUnauthorized)
	client, err := libraryclient.Connect(ctx, port, token+"\n", "")
	if err != nil || client.LibraryID() != db.LibraryID() || !client.SupportsDuplicateReview() {
		t.Fatalf("could not connect to the expected library: %v (dupReview=%v)", err, client.SupportsDuplicateReview())
	}

	original, err := base64.StdEncoding.DecodeString(twoFramePNG)
	if err != nil {
		t.Fatal(err)
	}
	// A reader with no known length exercises a streamed upload.
	a, err := client.PutAsset(ctx, "image/apng", io.LimitReader(bytes.NewReader(original), int64(len(original))))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(original)
	if a.SHA256 != hex.EncodeToString(sum[:]) || a.Size != int64(len(original)) {
		t.Fatalf("unexpected uploaded asset: %+v", a)
	}
	info, stream, err := client.OpenAsset(ctx, a.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(stream)
	_ = stream.Close()
	if err != nil || info != a || !bytes.Equal(got, original) {
		t.Fatalf("binary download mismatch: %+v, %v", info, err)
	}

	book, err := client.CreateLorebook(ctx, json.RawMessage(`{"name":"Independent lore","entries":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	doc := json.RawMessage(`{"spec":"chara_card_v2","data":{"name":"Mariner","description":"Character details"}}`)
	card, err := client.CreateCard(ctx, libraryclient.NewCard{Document: doc, CoverAsset: &a.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	link, _ := json.Marshal(store.BookLink{ID: book.ID, PinnedRevision: &book.Revision})
	card, err = client.PatchCard(ctx, card.ID, store.CardPatch{Lorebook: link})
	if err != nil || card.Lorebook == nil || card.Lorebook.ID != book.ID || card.CoverAsset == nil || *card.CoverAsset != a.SHA256 {
		t.Fatalf("patch did not preserve unspecified fields: %+v, %v", card, err)
	}
	revised, err := client.ReviseLorebook(ctx, book.ID, json.RawMessage(`{"name":"Updated lore","entries":[]}`), nil)
	if err != nil || revised.Revision != 2 {
		t.Fatalf("revise lorebook: %+v, %v", revised, err)
	}
	books, err := client.ListLorebooks(ctx, 1, 0)
	if err != nil || len(books) != 1 || books[0].Revision != 2 {
		t.Fatalf("lorebook list: %+v, %v", books, err)
	}
	cards, err := client.ListCards(ctx, 1, 0)
	if err != nil || len(cards) != 1 || cards[0].Title != "Mariner" {
		t.Fatalf("card list: %+v, %v", cards, err)
	}
	card, err = client.GetCard(ctx, card.ID)
	if err != nil || card.Lorebook == nil || card.Lorebook.Revision != 1 || !bytes.Contains(card.Document, []byte("Character details")) {
		t.Fatalf("card detail: %+v, %v", card, err)
	}
	if concepts, err := client.SimilarConcepts(ctx, card.ID); err != nil || len(concepts) != 0 {
		t.Fatalf("disabled concepts: %+v, %v", concepts, err)
	}
	if groups, err := client.ScanDuplicates(ctx); err != nil || len(groups) != 0 {
		t.Fatalf("scan duplicates: %+v, %v", groups, err)
	}
	if imports, err := client.ListImports(ctx, card.ID, 10, 0); err != nil || len(imports) != 0 {
		t.Fatalf("list imports: %+v, %v", imports, err)
	}
	if receipt, err := client.GetArdiaReceiptByCard(ctx, card.ID); err != nil || receipt != nil {
		t.Fatalf("missing ardia receipt: %+v, %v", receipt, err)
	}
	pinned, err := client.GetLorebook(ctx, card.Lorebook.ID, &card.Lorebook.Revision)
	if err != nil || pinned.Title != "Independent lore" {
		t.Fatalf("pinned book: %+v, %v", pinned, err)
	}
	card, err = client.PatchCard(ctx, card.ID, store.CardPatch{CoverAsset: json.RawMessage("null")})
	if err != nil || card.CoverAsset != nil || card.Lorebook == nil {
		t.Fatalf("explicit null did not clear only the cover: %+v, %v", card, err)
	}
	if err := client.DeleteCard(ctx, card.ID); err != nil {
		t.Fatal(err)
	}
	_, err = client.GetCard(ctx, card.ID)
	mustStatus(t, err, http.StatusNotFound)

	// Same host and token, different library: neither reconnect nor writes are allowed.
	current.Store(otherDB)
	if _, err := libraryclient.Connect(ctx, port, token, client.LibraryID()); !errors.Is(err, libraryclient.ErrWrongLibrary) {
		t.Fatalf("reconnect to a different library: %v", err)
	}
	if _, err := client.CreateCard(ctx, libraryclient.NewCard{Document: doc}); !errors.Is(err, libraryclient.ErrWrongLibrary) {
		t.Fatalf("write to a different library: %v", err)
	}
	if cards, err := otherDB.ListCards(ctx, 10, 0); err != nil || len(cards) != 0 {
		t.Fatalf("wrong library received a card: %+v, %v", cards, err)
	}
	server.Close()
	if _, err := client.ListCards(ctx, 1, 0); !errors.Is(err, libraryclient.ErrUnavailable) {
		t.Fatalf("stopped companion: %v", err)
	}
}

func TestClientDoesNotFollowRedirects(t *testing.T) {
	var requests atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
	}))
	defer destination.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	port := redirect.Listener.Addr().(*net.TCPAddr).Port
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	_, err := libraryclient.Connect(t.Context(), port, token, "")
	mustStatus(t, err, http.StatusTemporaryRedirect)
	if got := requests.Load(); got != 0 {
		t.Fatalf("redirect target received %d requests", got)
	}
}

func TestClientArchiveTokenIsolation(t *testing.T) {
	ctx := t.Context()
	db := temporaryStore(t)
	token := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	archiveToken := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{4}, 32))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.NewWithArchiveToken(db, r.Host, "", token, archiveToken, nil).ServeHTTP(w, r)
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port

	client, err := libraryclient.Connect(ctx, port, token, db.LibraryID())
	if err != nil {
		t.Fatal(err)
	}
	if client.SupportsConversations() {
		t.Fatal("reported conversations without archive token")
	}
	if _, err := client.ListConversations(ctx); err == nil {
		t.Fatal("sent conversation request without archive token")
	}
	for _, bad := range []string{"", "short", token} {
		if _, err := client.WithArchiveToken(bad); err == nil {
			t.Fatalf("accepted invalid archive token %q", bad)
		}
	}
	client, err = client.WithArchiveToken(archiveToken)
	if err != nil {
		t.Fatal(err)
	}
	if !client.SupportsConversations() {
		t.Fatal("expected conversations support with separate archive token")
	}
	saved, err := client.SaveConversation(ctx, store.Conversation{
		Source:   "text",
		Messages: []store.ConversationMessage{{Revisions: []store.ConversationRevision{{Text: "synthetic"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ro := client.ReadOnly()
	if got, err := ro.GetConversation(ctx, saved.ID); err != nil || got.ID != saved.ID {
		t.Fatalf("read-only get failed: %v", err)
	}
	if err := ro.DeleteConversation(ctx, saved.ID); !errors.Is(err, libraryclient.ErrReadOnly) {
		t.Fatalf("read-only delete = %v, want ErrReadOnly", err)
	}
	if err := client.DeleteConversation(ctx, saved.ID); err != nil {
		t.Fatal(err)
	}
}
