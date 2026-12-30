package desktop_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

func TestLorebookFormPreservesFormatsAndPinnedRevisions(t *testing.T) {
	l, _, _ := desktopFixture(t)
	ctx := t.Context()
	for _, tc := range []struct {
		name, key, original, expected string
	}{
		{"card array", "0", `{"name":"Harbor","scale":9007199254740993,"entries":[{"id":9007199254740999,"name":"Gate","keys":["gate, north"],"content":"Old","extensions":{"opaque":true}},null,{"id":3,"content":"Unchanged"}]}`,
			`"enabled":false`},
		{"indexed world info", "17", `{"title":"Harbor","scale":9007199254740993,"entries":{"17":{"uid":9007199254740999,"comment":"Gate","key":["gate, north"],"content":"Old","disable":false,"extensions":{"opaque":true}},"3":{"uid":3,"content":"Unchanged"}}}`,
			`"disable":true`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, err := l.SaveLorebookDraft(ctx, "", tc.original, 0)
			if err != nil || first.Revision != 1 {
				t.Fatalf("create: %+v %v", first, err)
			}
			newCard := func(name string) store.Card {
				row, err := l.CreateCard(ctx, libraryclient.NewCard{Document: json.RawMessage(`{"name":"` + name + `"}`)})
				if err != nil {
					t.Fatal(err)
				}
				return row
			}
			follow, pinned := newCard("Follow"), newCard("Pinned")
			for _, card := range []store.Card{follow, pinned} {
				link := store.BookLink{ID: first.ID}
				if card.ID == pinned.ID {
					link.PinnedRevision = &first.Revision
				}
				raw, _ := json.Marshal(link)
				if _, err := l.PatchCard(ctx, card.ID, store.CardPatch{Lorebook: raw}); err != nil {
					t.Fatal(err)
				}
			}
			updated, name, enabled := "New text", "Harbor notes", false
			newEntry, trigger := "Fog", []string{"ship", "reef, east"}
			next, err := l.ApplyLorebookEdits(first.Text, &name, []desktop.LorebookEntryEdit{
				{Key: tc.key, Content: &updated, Enabled: &enabled}, {Add: true, Name: &newEntry, Keys: &trigger},
			})
			if err != nil {
				t.Fatal(err)
			}
			second, err := l.SaveLorebookDraft(ctx, first.ID, next, first.Revision)
			if err != nil || second.Revision != 2 || second.Title != name {
				t.Fatalf("save revision: %+v %v", second, err)
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, []byte(second.Text)); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{`"scale":9007199254740993`, `9007199254740999`, `"gate, north"`, `"opaque":true`, `"New text"`, `"Unchanged"`, `"reef, east"`, tc.expected} {
				if !strings.Contains(compact.String(), want) {
					t.Fatalf("missing %s in %s", want, compact.String())
				}
			}
			if strings.Contains(second.Text, `"17"`) != (tc.key == "17") {
				t.Fatalf("changed the entry container: %s", second.Text)
			}
			for _, target := range []struct {
				id  string
				rev int64
			}{{follow.ID, 2}, {pinned.ID, 1}} {
				card, err := l.GetCard(ctx, target.id)
				if err != nil || card.Lorebook == nil || card.Lorebook.Revision != target.rev {
					t.Fatalf("changed the link incorrectly: %+v %v", card, err)
				}
			}
			old, err := l.ReadLorebookDraft(ctx, first.ID, &first.Revision)
			if err != nil || old.Text != first.Text {
				t.Fatalf("changed the old revision: %+v %v", old, err)
			}
			if _, err := l.ApplyLorebookEdits(first.Text, nil, []desktop.LorebookEntryEdit{{Key: "missing", Name: &name}}); err == nil {
				t.Fatal("accepted an entry key that is not in the document")
			}
		})
	}
}
