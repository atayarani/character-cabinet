package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestConversationArchive(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	input := Conversation{Source: "test", SourceRef: "fixture", Messages: []ConversationMessage{
		{Speaker: "user", Revisions: []ConversationRevision{{Text: "question"}}},
		{Speaker: "character", Revisions: []ConversationRevision{{Text: "first"}, {Text: "corrected"}}},
	}}
	saved, err := s.SaveConversation(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID == "" || saved.Messages[0].ID == "" || saved.Messages[1].ID == "" || saved.Messages[1].Revisions[0].ID == "" || saved.Messages[1].Revisions[1].ID == "" || saved.Messages[1].Revisions[0].ID == saved.Messages[1].Revisions[1].ID {
		t.Fatal("IDs not assigned uniquely")
	}
	if input.ID != "" || input.Messages[0].ID != "" || input.Messages[1].Revisions[0].ID != "" {
		t.Fatal("caller input was modified")
	}
	if _, err := s.SaveConversation(ctx, saved); !errors.Is(err, ErrInvalid) {
		t.Fatalf("overwrite: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	readOnly, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readOnly.GetConversation(ctx, saved.ID)
	if err != nil || !reflect.DeepEqual(saved, got) {
		t.Fatalf("reopened: %#v, %v", got, err)
	}
	if _, err := readOnly.SaveConversation(ctx, input); err == nil {
		t.Fatal("read-only save succeeded")
	}
	if err := readOnly.DeleteConversation(ctx, saved.ID); err == nil {
		t.Fatal("read-only delete succeeded")
	}
	readOnly.Close()
	s, err = OpenExisting(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.DeleteConversation(ctx, saved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetConversation(ctx, saved.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted conversation: %v", err)
	}
	if err := s.DeleteConversation(ctx, saved.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing: %v", err)
	}
}

func TestConversationArchiveValidation(t *testing.T) {
	s, err := Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	valid := func() Conversation {
		return Conversation{Source: "test", Messages: []ConversationMessage{{Speaker: "a", Revisions: []ConversationRevision{{Text: "x"}}}}}
	}
	cases := []struct {
		name  string
		value Conversation
		want  error
	}{
		{"missing source", Conversation{Messages: []ConversationMessage{}}, ErrInvalid},
		{"missing messages", Conversation{Source: "test"}, ErrInvalid},
		{"missing revisions", Conversation{Source: "test", Messages: []ConversationMessage{{Speaker: "a"}}}, ErrInvalid},
		{"invalid unicode", Conversation{Source: "test", Messages: []ConversationMessage{{Revisions: []ConversationRevision{{Text: string([]byte{0xff})}}}}}, ErrInvalid},
		{"too large", Conversation{Source: "test", Messages: []ConversationMessage{{Revisions: []ConversationRevision{{Text: strings.Repeat("x", MaxDocument)}}}}}, ErrTooLarge},
	}
	withID := valid()
	withID.Messages[0].Revisions[0].ID = "chosen"
	cases = append(cases, struct {
		name  string
		value Conversation
		want  error
	}{"client revision id", withID, ErrInvalid})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.SaveConversation(context.Background(), tc.value); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM conversations").Scan(&count); err != nil || count != 0 {
		t.Fatalf("invalid input wrote data: %d %v", count, err)
	}
}

func TestConversationArchiveUpgradeRequiresApproval(t *testing.T) {
	dir := t.TempDir()
	s, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	identity := s.LibraryID()
	if _, err := s.db.Exec("DROP TABLE conversations; PRAGMA user_version = 8"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := OpenExisting(dir); !errors.Is(err, ErrUpgradeNeeded) {
		t.Fatalf("open: %v", err)
	}
	if _, err := OpenReadOnly(dir); !errors.Is(err, ErrUpgradeNeeded) {
		t.Fatalf("read-only open: %v", err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.LibraryID() != identity {
		t.Fatal("identity changed")
	}
	if _, err := s.SaveConversation(context.Background(), Conversation{Source: "test", Messages: []ConversationMessage{}}); err != nil {
		t.Fatal(err)
	}
}
