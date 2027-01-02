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

func TestConversationArchiveLinksAndMetadata(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	card, err := s.CreateCard(ctx, []byte(`{"name":"Card"}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	selected := 1
	input := Conversation{Source: "test", Title: "Title", CardID: &card.ID, Metadata: []byte(`{"character_name":"Card","chat_metadata":{}}`), Messages: []ConversationMessage{{Speaker: "a", Timestamp: "message time", Selected: &selected, Metadata: []byte(`{"number":12345678901234567890,"extra":{"model":"model-a"}}`), Revisions: []ConversationRevision{{Text: "first"}, {Text: "second", Timestamp: "revision time", Metadata: []byte(`{"nested":{"x":true},"extra":{"model":"model-b"}}`)}}}}}
	saved, err := s.SaveConversation(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetConversation(ctx, saved.ID)
	if err != nil || !reflect.DeepEqual(saved, got) {
		t.Fatalf("roundtrip: %#v %v", got, err)
	}
	summaries, err := s.ListConversations(ctx)
	if err != nil || len(summaries) != 1 || summaries[0].ID != saved.ID || summaries[0].Title != "Title" || summaries[0].Source != "test" || summaries[0].CardID == nil || *summaries[0].CardID != card.ID || summaries[0].MessageCount != 1 || summaries[0].LastActivity != "message time" || !reflect.DeepEqual(summaries[0].Models, []string{"model-a", "model-b"}) {
		t.Fatalf("list: %#v %v", summaries, err)
	}
	missing := "missing"
	if _, err := s.SaveConversation(ctx, Conversation{Source: "test", CardID: &missing, Messages: []ConversationMessage{}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing card save: %v", err)
	}
	if err := s.RelinkConversation(ctx, saved.ID, &missing); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing card: %v", err)
	}
	if err := s.RelinkConversation(ctx, "missing", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing conversation: %v", err)
	}
	if err := s.RelinkConversation(ctx, saved.ID, nil); err != nil {
		t.Fatal(err)
	}
	unlinked, err := s.GetConversation(ctx, saved.ID)
	saved.CardID = nil
	if err != nil || !reflect.DeepEqual(saved, unlinked) {
		t.Fatalf("unlink changed data: %#v %v", unlinked, err)
	}
	if err := s.RelinkConversation(ctx, saved.ID, &card.ID); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if err := ro.RelinkConversation(ctx, saved.ID, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("read-only relink: %v", err)
	}
	for _, n := range []int{-1, 2} {
		invalid := input
		invalid.Messages = append([]ConversationMessage(nil), input.Messages...)
		invalid.Messages[0].Selected = &n
		if _, err := s.SaveConversation(ctx, invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("selected %d: %v", n, err)
		}
	}
	for _, raw := range []string{`null`, `[]`, `"x"`, `{bad}`, "{\"x\":\"\xff\"}"} {
		invalid := input
		invalid.Messages = append([]ConversationMessage(nil), input.Messages...)
		invalid.Messages[0].Metadata = []byte(raw)
		if _, err := s.SaveConversation(ctx, invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("metadata %q: %v", raw, err)
		}
		invalid.Messages[0].Metadata = nil
		invalid.Messages[0].Revisions = append([]ConversationRevision(nil), input.Messages[0].Revisions...)
		invalid.Messages[0].Revisions[0].Metadata = []byte(raw)
		if _, err := s.SaveConversation(ctx, invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("revision metadata %q: %v", raw, err)
		}
		invalidHeader := input
		invalidHeader.Metadata = []byte(raw)
		if _, err := s.SaveConversation(ctx, invalidHeader); !errors.Is(err, ErrInvalid) {
			t.Fatalf("conversation metadata %q: %v", raw, err)
		}
	}
}
