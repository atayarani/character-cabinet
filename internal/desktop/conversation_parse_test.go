package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/store"
)

func TestParseConversationJSONL(t *testing.T) {
	input := "\xef\xbb\xbf" + `{"chat_metadata":{},"user_name":"User","character_name":"Ada","create_date":"2026-01-01"}
{"name":"Ada","is_user":false,"mes":"second","send_date":"message time","swipes":["first","second"],"swipe_id":1,"swipe_info":[{"send_date":"first time","extra":{"model":"a","api":"openai"}},{"send_date":"second time","gen_started":"start","gen_finished":"end"}],"extra":{"tokens":12},"custom":123}`
	c, err := ParseConversation([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != "" || c.Source != "sillytavern" || c.SourceRef != "" || c.Title != "" || c.CardID != nil || len(c.Messages) != 1 {
		t.Fatalf("unexpected conversation: %+v", c)
	}
	var header map[string]json.RawMessage
	if json.Unmarshal(c.Metadata, &header) != nil || string(header["character_name"]) != `"Ada"` || string(header["user_name"]) != `"User"` || string(header["create_date"]) != `"2026-01-01"` {
		t.Fatalf("header metadata was not preserved: %s", c.Metadata)
	}
	m := c.Messages[0]
	if m.ID != "" || m.Speaker != "Ada" || m.Timestamp != "message time" || m.Selected == nil || *m.Selected != 1 || len(m.Revisions) != 2 {
		t.Fatalf("unexpected message: %+v", m)
	}
	if m.Revisions[0].ID != "" || m.Revisions[0].Text != "first" || m.Revisions[0].Timestamp != "first time" || m.Revisions[1].Text != "second" || m.Revisions[1].Timestamp != "second time" {
		t.Fatalf("unexpected revisions: %+v", m.Revisions)
	}
	var original map[string]json.RawMessage
	if json.Unmarshal(m.Metadata, &original) != nil || string(original["custom"]) != "123" || string(original["extra"]) != `{"tokens":12}` {
		t.Fatal("original message metadata was not preserved")
	}
	var revision map[string]json.RawMessage
	if json.Unmarshal(m.Revisions[0].Metadata, &revision) != nil || string(revision["extra"]) != `{"model":"a","api":"openai"}` {
		t.Fatal("revision metadata was not preserved")
	}
}

func TestParseConversationText(t *testing.T) {
	text := "Hello\nworld\n"
	c, err := ParseConversation([]byte(text))
	if err != nil || c.Source != "text" || len(c.Messages) != 1 || len(c.Messages[0].Revisions) != 1 || c.Messages[0].Revisions[0].Text != text || c.Messages[0].Selected != nil {
		t.Fatalf("text parse failed: %+v, %v", c, err)
	}
}

func TestParseConversationInvalid(t *testing.T) {
	cases := []string{
		"", "  \n", "\xff", "{secret transcript", `{"chat_metadata":{}}`,
		"{\"chat_metadata\":{}}\n{secret transcript}",
		"{\"chat_metadata\":[]}\n{\"mes\":\"x\"}",
		"{\"chat_metadata\":{}}\n[]", "{\"chat_metadata\":{}}\n{}",
		"{\"chat_metadata\":{}}\n{\"mes\":null}",
		"{\"chat_metadata\":{}}\n{\"mes\":\"x\",\"is_user\":\"yes\"}",
		"{\"chat_metadata\":{}}\n{\"mes\":\"x\",\"extra\":[]}",
		"{\"chat_metadata\":{}}\n{\"mes\":\"x\",\"swipes\":[null]}",
		"{\"chat_metadata\":{}}\n{\"mes\":\"x\",\"swipes\":[]}",
		"{\"chat_metadata\":{}}\n{\"mes\":\"x\",\"swipe_id\":1}",
		"{\"chat_metadata\":{}}\n{\"mes\":\"x\",\"swipe_id\":-1}",
		"{\"chat_metadata\":{}}\n{\"mes\":\"x\",\"swipe_info\":[[]]}",
		"{\"chat_metadata\":{}}\n{\"mes\":\"x\",\"swipe_info\":[{},{}]}",
	}
	for i, input := range cases {
		_, err := ParseConversation([]byte(input))
		if !errors.Is(err, store.ErrInvalid) {
			t.Errorf("case %d: expected invalid error, got %v", i, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret transcript") {
			t.Errorf("case %d: error leaked input", i)
		}
	}
}

func TestParseConversationSize(t *testing.T) {
	for _, input := range []string{strings.Repeat("x", store.MaxDocument+1), strings.Repeat("x", store.MaxDocument)} {
		_, err := ParseConversation([]byte(input))
		if !errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("expected size error, got %v", err)
		}
	}
}

func TestParseConversationDoesNotLogInput(t *testing.T) {
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(previous)
	_, _ = ParseConversation([]byte("{secret transcript"))
	_, _ = ParseConversation([]byte("secret transcript"))
	if strings.Contains(output.String(), "secret transcript") {
		t.Fatal("log leaked input")
	}
}

func TestParseConversationWithoutOptionalMetadata(t *testing.T) {
	c, err := ParseConversation([]byte("{\"chat_metadata\":{}}\n{\"mes\":\"hello\"}"))
	if err != nil {
		t.Fatal(err)
	}
	m := c.Messages[0]
	if m.Selected != nil || m.Timestamp != "" || len(m.Revisions) != 1 || m.Revisions[0].Text != "hello" || m.Revisions[0].Timestamp != "" || m.Revisions[0].Metadata != nil {
		t.Fatalf("unexpected optional fields: %+v", m)
	}
}
