package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/atayarani/character-cabinet/internal/store"
)

// ParseConversation parses a SillyTavern JSONL export or a pasted plain-text conversation.
func ParseConversation(input []byte) (store.Conversation, error) {
	invalid := func() (store.Conversation, error) {
		return store.Conversation{}, fmt.Errorf("%w: invalid conversation input", store.ErrInvalid)
	}
	if len(input) > store.MaxDocument {
		return store.Conversation{}, store.ErrTooLarge
	}
	if !utf8.Valid(input) || len(bytes.TrimSpace(input)) == 0 {
		return invalid()
	}
	c := store.Conversation{Source: "text", Messages: []store.ConversationMessage{}}
	trimmed := bytes.TrimPrefix(input, []byte("\xef\xbb\xbf"))
	if !bytes.HasPrefix(bytes.TrimSpace(trimmed), []byte("{")) {
		c.Messages = append(c.Messages, store.ConversationMessage{Revisions: []store.ConversationRevision{{Text: string(input)}}})
	} else {
		c.Source = "sillytavern"
		lines := bytes.Split(trimmed, []byte("\n"))
		header := true
		for _, line := range lines {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var obj map[string]json.RawMessage
			if json.Unmarshal(line, &obj) != nil || obj == nil {
				return invalid()
			}
			if header {
				var metadata map[string]json.RawMessage
				if raw, ok := obj["chat_metadata"]; !ok || json.Unmarshal(raw, &metadata) != nil || metadata == nil {
					return invalid()
				}
				c.Metadata = append(json.RawMessage(nil), line...)
				header = false
				continue
			}
			var msg store.ConversationMessage
			var text string
			if !conversationString(obj, "mes", &text, true) || !conversationString(obj, "name", &msg.Speaker, false) || !conversationString(obj, "send_date", &msg.Timestamp, false) {
				return invalid()
			}
			if raw, ok := obj["is_user"]; ok {
				var b bool
				if string(raw) == "null" || json.Unmarshal(raw, &b) != nil {
					return invalid()
				}
			}
			if raw, ok := obj["extra"]; ok && !conversationObject(raw) {
				return invalid()
			}
			msg.Metadata = append(json.RawMessage(nil), line...)
			if raw, ok := obj["swipes"]; ok {
				var swipes []string
				if string(raw) == "null" || json.Unmarshal(raw, &swipes) != nil || len(swipes) == 0 {
					return invalid()
				}
				// A null entry is not a text revision, even though json.Unmarshal accepts it for strings.
				var entries []json.RawMessage
				if json.Unmarshal(raw, &entries) != nil {
					return invalid()
				}
				for _, entry := range entries {
					if len(entry) == 0 || entry[0] != '"' {
						return invalid()
					}
				}
				msg.Revisions = make([]store.ConversationRevision, len(swipes))
				for i, swipe := range swipes {
					msg.Revisions[i].Text = swipe
				}
			} else {
				msg.Revisions = []store.ConversationRevision{{Text: text}}
			}
			if raw, ok := obj["swipe_id"]; ok {
				var selected int
				if string(raw) == "null" || json.Unmarshal(raw, &selected) != nil || selected < 0 || selected >= len(msg.Revisions) {
					return invalid()
				}
				msg.Selected = &selected
			}
			if raw, ok := obj["swipe_info"]; ok {
				var info []json.RawMessage
				if string(raw) == "null" || json.Unmarshal(raw, &info) != nil || len(info) > len(msg.Revisions) {
					return invalid()
				}
				for i, item := range info {
					if string(item) == "null" {
						continue
					}
					if !conversationObject(item) {
						return invalid()
					}
					var fields map[string]json.RawMessage
					_ = json.Unmarshal(item, &fields)
					if !conversationString(fields, "send_date", &msg.Revisions[i].Timestamp, false) {
						return invalid()
					}
					msg.Revisions[i].Metadata = append(json.RawMessage(nil), item...)
				}
			}
			c.Messages = append(c.Messages, msg)
		}
		if header || len(c.Messages) == 0 {
			return invalid()
		}
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return invalid()
	}
	if len(raw) > store.MaxDocument {
		return store.Conversation{}, store.ErrTooLarge
	}
	return c, nil
}

func conversationString(obj map[string]json.RawMessage, key string, value *string, required bool) bool {
	raw, ok := obj[key]
	if !ok {
		return !required
	}
	return len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, value) == nil
}

func conversationObject(raw json.RawMessage) bool {
	return strings.HasPrefix(strings.TrimSpace(string(raw)), "{") && json.Valid(raw)
}
