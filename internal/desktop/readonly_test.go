package desktop_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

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
