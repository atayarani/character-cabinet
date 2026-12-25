package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/atayarani/character-cabinet/internal/store"
)

// SaveCardEdits applies only the fields that changed in the desktop form.
func (l *Library) SaveCardEdits(ctx context.Context, id, version string, fields map[string]json.RawMessage, privateNote *string) (store.Card, error) {
	if version == "" {
		return store.Card{}, errors.New("restart the companion with the current build before editing cards")
	}
	card, err := l.client.GetCard(ctx, id)
	if err != nil {
		return store.Card{}, err
	}
	if card.EditVersion != version {
		return store.Card{}, errors.New("card text or private metadata changed. Copy your edits, then reopen the card")
	}

	patch := store.CardPatch{IfEditVersion: version}
	if len(fields) != 0 {
		patch.Document, err = editDocument(card.Document, fields)
		if err != nil {
			return store.Card{}, err
		}
	}
	if privateNote != nil {
		meta := make(map[string]json.RawMessage)
		if len(card.Metadata) != 0 {
			if err := json.Unmarshal(card.Metadata, &meta); err != nil {
				return store.Card{}, err
			}
		}
		meta["privateNote"], _ = json.Marshal(*privateNote)
		patch.Metadata, err = json.Marshal(meta)
		if err != nil {
			return store.Card{}, err
		}
		// Private notes must not change the card's position in the edit sort.
		if patch.Document == nil {
			touch := false
			patch.TouchUpdatedAt = &touch
		}
	}
	if patch.Document == nil && patch.Metadata == nil {
		return card, nil
	}
	return l.client.PatchCard(ctx, id, patch)
}

func editDocument(doc json.RawMessage, fields map[string]json.RawMessage) (json.RawMessage, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(doc, &root); err != nil {
		return nil, err
	}
	data := root
	if inner, ok := root["data"]; ok {
		if err := json.Unmarshal(inner, &data); err != nil {
			return nil, err
		}
	}
	if data == nil {
		return nil, errors.New("the card document is not an object")
	}
	for key, raw := range fields {
		switch key {
		case "tags", "alternate_greetings":
			var values []*string
			if err := json.Unmarshal(raw, &values); err != nil || values == nil {
				return nil, fmt.Errorf("%s must be a list of strings", key)
			}
			for _, value := range values {
				if value == nil {
					return nil, fmt.Errorf("%s must be a list of strings", key)
				}
			}
		case "name", "char_name", "description", "char_persona", "personality", "scenario", "world_scenario",
			"creator", "creator_notes", "character_version", "system_prompt", "first_mes", "char_greeting",
			"mes_example", "example_dialogue", "post_history_instructions":
			var value *string
			if err := json.Unmarshal(raw, &value); err != nil || value == nil {
				return nil, fmt.Errorf("%s must be text", key)
			}
			if (key == "name" || key == "char_name") && strings.TrimSpace(*value) == "" {
				return nil, errors.New("enter a card name")
			}
		default:
			return nil, fmt.Errorf("the desktop editor cannot change %q", key)
		}
		data[key] = raw
	}
	if _, wrapped := root["data"]; wrapped {
		inner, err := json.Marshal(data)
		if err != nil {
			return nil, err
		}
		root["data"] = inner
	}
	return json.Marshal(root)
}
