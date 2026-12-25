package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/atayarani/character-cabinet/internal/store"
)

// LorebookEntryEdit identifies an existing array index or object key, not the entry's embedded ID.
// A nil field leaves the saved value and its format unchanged.
type LorebookEntryEdit struct {
	Key     string    `json:"key"`
	Add     bool      `json:"add"`
	Name    *string   `json:"name,omitempty"`
	Keys    *[]string `json:"keys,omitempty"`
	Content *string   `json:"content,omitempty"`
	Enabled *bool     `json:"enabled,omitempty"`
}

// ApplyLorebookEdits prepares a draft without sending the document through JavaScript's number parser.
func (l *Library) ApplyLorebookEdits(text string, title *string, edits []LorebookEntryEdit) (string, error) {
	if len(text) > store.MaxDocument {
		return "", store.ErrTooLarge
	}
	var root map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &root) != nil || root == nil {
		return "", fmt.Errorf("%w: expected a lorebook JSON object", store.ErrInvalid)
	}
	if title != nil {
		var name string
		_ = json.Unmarshal(root["name"], &name)
		key := "name"
		if strings.TrimSpace(name) == "" && root["title"] != nil {
			key = "title"
		}
		root[key], _ = json.Marshal(*title)
	}
	var list []json.RawMessage
	var indexed map[string]json.RawMessage
	entries := bytes.TrimSpace(root["entries"])
	if len(entries) == 0 {
		return "", fmt.Errorf("%w: expected lorebook entries", store.ErrInvalid)
	}
	object := entries[0] == '{'
	if object {
		if err := json.Unmarshal(entries, &indexed); err != nil {
			return "", err
		}
	} else if entries[0] != '[' || json.Unmarshal(entries, &list) != nil {
		return "", fmt.Errorf("%w: lorebook entries must be an array or object", store.ErrInvalid)
	}
	usedIDs := make(map[string]bool)
	for _, edit := range edits {
		if !edit.Add {
			continue
		}
		rememberID := func(entry json.RawMessage, field string) {
			var row map[string]json.RawMessage
			if json.Unmarshal(entry, &row) == nil {
				id := bytes.Trim(row[field], `"`)
				usedIDs[string(id)] = true
			}
		}
		for key, entry := range indexed {
			usedIDs[key] = true
			rememberID(entry, "uid")
		}
		for _, entry := range list {
			rememberID(entry, "id")
		}
		break
	}
	nextID := len(list) + len(indexed)
	for _, edit := range edits {
		key := edit.Key
		var n int
		var fields map[string]json.RawMessage
		switch {
		case edit.Add:
			for usedIDs[strconv.Itoa(nextID)] {
				nextID++
			}
			key = strconv.Itoa(nextID)
			nextID++
			if object {
				fields = map[string]json.RawMessage{
					"uid": json.RawMessage(key), "keysecondary": json.RawMessage(`[]`),
					"order": json.RawMessage(`100`), "position": json.RawMessage(`0`),
				}
			} else {
				fields = map[string]json.RawMessage{"id": json.RawMessage(key), "insertion_order": json.RawMessage(strconv.Itoa(len(list)))}
				list = append(list, nil)
				n = len(list) - 1
			}
		case object:
			_ = json.Unmarshal(indexed[key], &fields)
		default:
			var err error
			n, err = strconv.Atoi(key)
			if err == nil && n >= 0 && n < len(list) && strconv.Itoa(n) == key {
				_ = json.Unmarshal(list[n], &fields)
			}
		}
		if fields == nil {
			return "", fmt.Errorf("%w: the selected lorebook entry is not an object", store.ErrInvalid)
		}
		applyLorebookEntryEdit(fields, edit, object)
		entry, err := json.Marshal(fields)
		if err != nil {
			return "", err
		}
		if object {
			indexed[key] = entry
		} else {
			list[n] = entry
		}
	}
	if object {
		root["entries"], _ = json.Marshal(indexed)
	} else {
		root["entries"], _ = json.Marshal(list)
	}
	out, err := json.MarshalIndent(root, "", "  ")
	if len(out) > store.MaxDocument {
		// Indentation is only for editing. The compact document still fits in many cases.
		out, err = json.Marshal(root)
		if len(out) > store.MaxDocument {
			return "", store.ErrTooLarge
		}
	}
	return string(out), err
}

func applyLorebookEntryEdit(fields map[string]json.RawMessage, edit LorebookEntryEdit, indexed bool) {
	field := func(primary, alternate string) string {
		if (indexed && fields[alternate] != nil) || (fields[primary] == nil && (indexed || fields[alternate] != nil)) {
			return alternate
		}
		return primary
	}
	if edit.Name != nil {
		fields[field("name", "comment")], _ = json.Marshal(*edit.Name)
	}
	if edit.Keys != nil {
		fields[field("keys", "key")], _ = json.Marshal(*edit.Keys)
	}
	if edit.Content != nil {
		fields["content"], _ = json.Marshal(*edit.Content)
	}
	if edit.Enabled != nil {
		key, enabled := field("enabled", "disable"), *edit.Enabled
		if key == "disable" {
			enabled = !enabled
		}
		fields[key], _ = json.Marshal(enabled)
	}
}
