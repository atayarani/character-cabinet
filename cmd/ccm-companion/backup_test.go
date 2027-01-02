package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/store"
)

func TestLibraryBackupAndRestore(t *testing.T) {
	ctx := t.Context()
	data := filepath.Join(t.TempDir(), "library")
	live, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = live.Close() })
	id := live.LibraryID()
	const original = `{"name":"Original card"}`
	asset, err := live.PutAsset(ctx, "application/json", strings.NewReader(original))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.Import(ctx, store.ImportRequest{Kind: "card", Asset: asset.SHA256}); err != nil {
		t.Fatal(err)
	}
	rated, err := live.CreateCard(ctx, []byte(`{"name":"Deleted rated card"}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.SetCardRating(ctx, rated.ID, "like"); err != nil {
		t.Fatal(err)
	}
	if err := live.DeleteCard(ctx, rated.ID); err != nil {
		t.Fatal(err)
	}
	backup, err := backupLibrary(data) // The SQLite writer is still open.
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.CreateCard(ctx, []byte(`{"name":"Created after backup"}`), nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	check := func(path string, count int) {
		t.Helper()
		s, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		cards, err := s.ListCards(ctx, 10, 0)
		if err != nil || len(cards) != count || s.LibraryID() != id {
			t.Fatalf("unexpected library at %s: %d cards, %v", path, len(cards), err)
		}
		ratings, err := s.ListRatings(ctx, "like", 10, 0)
		if err != nil || len(ratings) != 1 || ratings[0].CardID != nil || ratings[0].CardTitle != "Deleted rated card" {
			t.Fatalf("detached rating missing at %s: %+v, %v", path, ratings, err)
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	err = libraryFiles(data, listener.Addr().(*net.TCPAddr).Port, []string{"restore", backup})
	_ = listener.Close()
	if err == nil || !strings.Contains(err.Error(), "stop the companion") {
		t.Fatalf("restore accepted busy port: %v", err)
	}
	backupAsset := filepath.Join(backup, "assets", asset.SHA256)
	if err := os.WriteFile(backupAsset, []byte(strings.Replace(original, "Original", "Tampered", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreLibrary(data, backup); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("restore accepted a corrupt asset: %v", err)
	}
	check(data, 2)
	if err := os.WriteFile(backupAsset, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	previous, err := restoreLibrary(data, backup)
	if err != nil {
		t.Fatal(err)
	}
	check(data, 1)
	check(previous, 2)
	contents, err := os.ReadFile(filepath.Join(data, "assets", asset.SHA256))
	if err != nil || string(contents) != original {
		t.Fatalf("restore did not preserve original bytes: %v", err)
	}
}

func TestBackupAndRestorePreservesConversation(t *testing.T) {
	ctx := t.Context()
	data := filepath.Join(t.TempDir(), "library")
	live, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = live.Close() })
	original, err := live.SaveConversation(ctx, store.Conversation{
		Source: "local", SourceRef: "conversation-1",
		Messages: []store.ConversationMessage{
			{Speaker: "user", Revisions: []store.ConversationRevision{{Text: "first"}, {Text: "edited"}}},
			{Speaker: "assistant", Revisions: []store.ConversationRevision{{Text: "reply"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if original.ID == "" {
		t.Fatal("conversation ID is empty")
	}
	for _, message := range original.Messages {
		if message.ID == "" {
			t.Fatal("message ID is empty")
		}
		for _, revision := range message.Revisions {
			if revision.ID == "" {
				t.Fatal("revision ID is empty")
			}
		}
	}
	backup, err := verifiedBackup(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.DeleteConversation(ctx, original.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := live.GetConversation(ctx, original.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted conversation still exists: %v", err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	previous, err := restoreLibrary(data, backup)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := store.OpenExisting(data)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	after, err := restored.GetConversation(ctx, original.ID)
	if err != nil || !reflect.DeepEqual(after, original) {
		t.Fatalf("restored conversation mismatch: got %+v, want %+v, error %v", after, original, err)
	}
	previousStore, err := store.OpenExisting(previous)
	if err != nil {
		t.Fatal(err)
	}
	defer previousStore.Close()
	if _, err := previousStore.GetConversation(ctx, original.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("previous library did not retain deletion: %v", err)
	}
}

func TestBackupAndRestorePreservesCardVersions(t *testing.T) {
	ctx := t.Context()
	data := filepath.Join(t.TempDir(), "library")
	live, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	v1, err := live.ImportSiteCard(ctx, store.SiteImport{
		Source:   store.SiteSource{Site: "chub", URL: "https://chub.ai/characters/a/b", RemoteID: "42"},
		Document: []byte(`{"spec":"chara_card_v3","data":{"name":"Versioned","description":"v1"}}`),
	})
	if err != nil {
		live.Close()
		t.Fatal(err)
	}
	if _, err := live.ImportSiteCard(ctx, store.SiteImport{
		Source:   store.SiteSource{Site: "chub", URL: "https://chub.ai/characters/a/b", RemoteID: "42"},
		Document: []byte(`{"spec":"chara_card_v3","data":{"name":"Versioned","description":"v2"}}`),
	}); err != nil {
		live.Close()
		t.Fatal(err)
	}
	before, err := live.ListCardVersions(ctx, v1.CardID)
	if err != nil {
		live.Close()
		t.Fatal(err)
	}
	if _, err := live.ApplyCardVersion(ctx, v1.CardID, 2, store.ApplyCardVersionRequest{StateToken: before.StateToken}); err != nil {
		live.Close()
		t.Fatal(err)
	}
	backup, err := verifiedBackup(data)
	if err != nil {
		live.Close()
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	restoredDir := filepath.Join(t.TempDir(), "restored")
	if _, err := restoreLibrary(restoredDir, backup); err != nil {
		t.Fatal(err)
	}
	restored, err := store.OpenExisting(restoredDir)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	after, err := restored.ListCardVersions(ctx, v1.CardID)
	if err != nil || len(after.Versions) != 3 || after.AppliedVersion == nil || *after.AppliedVersion != 2 || after.BaselineState != store.BaselineKnown {
		t.Fatalf("restored versions mismatch: %+v, %v", after, err)
	}
}
