package desktop_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/atayarani/character-cabinet/internal/api"
	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

// The web view can call every bound method directly. Each write must fail in Go.
func TestReadOnlyDesktopRejectsEveryWrite(t *testing.T) {
	ctx := t.Context()
	writable, client, _ := desktopFixture(t)
	card, err := writable.CreateCard(ctx, libraryclient.NewCard{Document: json.RawMessage(`{"name":"Kept","tags":["a"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	other, err := writable.CreateCard(ctx, libraryclient.NewCard{Document: json.RawMessage(`{"name":"Kept","tags":["b"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	book, err := writable.SaveLorebookDraft(ctx, "", `{"name":"Lore","entries":[]}`, 0)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() []any {
		cards, err := writable.ListCards(ctx, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		books, err := writable.ListLorebooks(ctx, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		return []any{cards, books}
	}
	before := snapshot()

	library := desktop.NewLibrary(client.ReadOnly())
	rated := "like"
	note := "note"
	writes := map[string]func() error{
		"CreateCard": func() error {
			_, err := library.CreateCard(ctx, libraryclient.NewCard{Document: json.RawMessage(`{"name":"New"}`)})
			return err
		},
		"PatchCard": func() error {
			_, err := library.PatchCard(ctx, card.ID, store.CardPatch{Document: json.RawMessage(`{"name":"Changed"}`)})
			return err
		},
		"SaveCardEdits": func() error {
			_, err := library.SaveCardEdits(ctx, card.ID, card.EditVersion, nil, &note)
			return err
		},
		"SetCardRating": func() error { _, err := library.SetCardRating(ctx, card.ID, rated, ""); return err },
		"DeleteCard":    func() error { return library.DeleteCard(ctx, card.ID) },
		"RemoveGalleryImages": func() error {
			_, err := library.RemoveGalleryImages(ctx, card.ID, []string{})
			return err
		},
		"CreateLorebook": func() error {
			_, err := library.CreateLorebook(ctx, json.RawMessage(`{"name":"New","entries":[]}`))
			return err
		},
		"ReviseLorebook": func() error {
			_, err := library.ReviseLorebook(ctx, book.ID, json.RawMessage(`{"name":"New","entries":[]}`))
			return err
		},
		"SaveLorebookDraft": func() error {
			_, err := library.SaveLorebookDraft(ctx, book.ID, `{"name":"New","entries":[]}`, book.Revision)
			return err
		},
		"MergeDuplicateCards": func() error {
			_, err := library.MergeDuplicateCards(ctx, card.ID, other.ID, "", "token")
			return err
		},
		"ApplyCardVersion": func() error {
			_, err := library.ApplyCardVersion(ctx, card.ID, 1, store.ApplyCardVersionRequest{StateToken: "token"})
			return err
		},
	}
	for name, write := range writes {
		if err := write(); !errors.Is(err, libraryclient.ErrReadOnly) {
			t.Errorf("%s = %v, want the read-only error", name, err)
		}
	}
	file := filepath.Join(t.TempDir(), "import.json")
	if err := os.WriteFile(file, []byte(`{"name":"Imported"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"card", "lorebook"} {
		results := desktop.ImportFiles(ctx, desktop.ClientOf(library), kind, []string{file})
		if len(results) != 1 || results[0].ID != "" || results[0].Error == "" {
			t.Errorf("read-only %s import = %+v", kind, results)
		}
	}
	// Reads and the merge preview stay available.
	if _, err := library.CompareDuplicateCards(ctx, card.ID, other.ID); err != nil {
		t.Errorf("compare failed in read-only mode: %v", err)
	}
	if !reflect.DeepEqual(snapshot(), before) {
		t.Fatal("a read-only call changed the library")
	}
}

func TestStaleLorebookDraftIsRejected(t *testing.T) {
	ctx := t.Context()
	library, _, _ := desktopFixture(t)
	book, err := library.SaveLorebookDraft(ctx, "", `{"name":"One","entries":[]}`, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.SaveLorebookDraft(ctx, book.ID, `{"name":"Two","entries":[]}`, book.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := library.SaveLorebookDraft(ctx, book.ID, `{"name":"Stale","entries":[]}`, book.Revision); err == nil {
		t.Fatal("a stale draft replaced a newer revision")
	}
}

func TestReadOnlyDesktopRejectsConversationWrites(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	token := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	archiveToken := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	companion := httptest.NewUnstartedServer(nil)
	companion.Config.Handler = api.NewWithArchiveToken(db, companion.Listener.Addr().String(), "", token, archiveToken, nil)
	companion.Start()
	defer companion.Close()
	client, err := libraryclient.Connect(ctx, companion.Listener.Addr().(*net.TCPAddr).Port, token, db.LibraryID())
	if err != nil {
		t.Fatal(err)
	}
	client, err = client.WithArchiveToken(archiveToken)
	if err != nil {
		t.Fatal(err)
	}
	writable := desktop.NewLibrary(client)
	saved, err := writable.SaveConversation(ctx, store.Conversation{
		Source:   "text",
		Messages: []store.ConversationMessage{{Speaker: "User", Revisions: []store.ConversationRevision{{Text: "hello"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ro := desktop.NewLibrary(client.ReadOnly())
	if !ro.SupportsConversations() {
		t.Fatal("expected archive capability in read-only mode")
	}
	if list, err := ro.ListConversations(ctx); err != nil || len(list) != 1 {
		t.Fatalf("read-only list failed: %#v %v", list, err)
	}
	if got, err := ro.GetConversation(ctx, saved.ID); err != nil || got.ID != saved.ID {
		t.Fatalf("read-only get failed: %#v %v", got, err)
	}
	writes := map[string]func() error{
		"SaveConversation": func() error {
			_, err := ro.SaveConversation(ctx, store.Conversation{Source: "text", Messages: []store.ConversationMessage{}})
			return err
		},
		"RelinkConversation": func() error { return ro.RelinkConversation(ctx, saved.ID, "") },
		"DeleteConversation": func() error { return ro.DeleteConversation(ctx, saved.ID) },
	}
	for name, write := range writes {
		if err := write(); !errors.Is(err, libraryclient.ErrReadOnly) {
			t.Errorf("%s = %v, want read-only error", name, err)
		}
	}
	if list, err := writable.ListConversations(ctx); err != nil || len(list) != 1 || list[0].ID != saved.ID {
		t.Fatalf("read-only call changed archive: %#v %v", list, err)
	}
}
