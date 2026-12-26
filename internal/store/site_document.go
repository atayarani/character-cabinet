package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

func mapSiteDocument(site string, raw json.RawMessage) (json.RawMessage, error) {
	var data map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&data); err != nil || data == nil {
		return nil, fmt.Errorf("%w: expected site data", ErrInvalid)
	}
	fields := map[string]any{
		"creator": "", "character_version": "", "extensions": map[string]any{},
		"character_book": nil, "alternate_greetings": []string{}, "tags": siteTags(data["tags"]),
	}
	var aliases map[string]string
	switch site {
	case "chub", "characterhub":
		fields["tags"] = siteTags(data["topics"])
		data, _ = data["definition"].(map[string]any)
		if data == nil {
			return nil, fmt.Errorf("%w: expected a Chub definition", ErrInvalid)
		}
		fields["alternate_greetings"] = siteStrings(data["alternate_greetings"])
		aliases = map[string]string{
			"name": "name", "description": "description", "personality": "personality", "scenario": "scenario",
			"first_mes": "first_message", "mes_example": "example_dialogs", "creator_notes": "creator_notes",
			"system_prompt": "system_prompt", "post_history_instructions": "post_history_instructions",
		}
	case "character_tavern":
		fields["alternate_greetings"] = siteStrings(data["alternate_greetings"])
		data, _ = data["card"].(map[string]any)
		if data == nil {
			return nil, fmt.Errorf("%w: expected a Character Tavern card", ErrInvalid)
		}
		fields["name"] = strings.TrimSpace(siteString(data["inChatName"], data["name"]))
		fields["description"] = siteString(data["definition_character_description"], data["description"])
		fields["creator_notes"] = siteString(data["tagline"], data["description"])
		aliases = map[string]string{
			"personality": "definition_personality", "scenario": "definition_scenario", "first_mes": "definition_first_message",
			"mes_example": "definition_example_messages", "system_prompt": "definition_system_prompt", "post_history_instructions": "definition_post_history_prompt",
		}
	case "jannyai":
		fields["name"] = strings.TrimSpace(siteString(data["name"]))
		fields["description"] = sitePlainText(siteString(data["description"]))
		aliases = map[string]string{"personality": "personality", "scenario": "scenario", "first_mes": "firstMessage", "mes_example": "exampleDialogs"}
	case "wyvern":
		fields["name"] = strings.TrimSpace(siteString(data["chat_name"], data["name"]))
		var notes []string
		for _, key := range []string{"creator_notes", "shared_info"} {
			if note := siteString(data[key]); strings.TrimSpace(note) != "" {
				notes = append(notes, note)
			}
		}
		fields["creator_notes"] = strings.Join(notes, "\n\n")
		if creator, ok := data["creator"].(map[string]any); ok {
			fields["creator"] = siteString(creator["displayName"])
		}
		fields["alternate_greetings"] = siteStrings(data["alternate_greetings"])
		fields["character_book"] = wyvernBook(data["lorebooks"])
		extensions := fields["extensions"].(map[string]any)
		for from, to := range map[string]string{
			"secretFields": "wyvern_secret_fields", "secrets": "wyvern_secrets", "scripts": "wyvern_scripts",
			"commands": "wyvern_commands", "personas": "wyvern_personas",
		} {
			switch value := data[from].(type) {
			case []any:
				if len(value) > 0 {
					extensions[to] = value
				}
			case map[string]any:
				if len(value) > 0 {
					extensions[to] = value
				}
			}
		}
		aliases = map[string]string{
			"description": "description", "personality": "personality", "scenario": "scenario", "first_mes": "first_mes",
			"mes_example": "mes_example", "system_prompt": "pre_history_instructions", "post_history_instructions": "post_history_instructions",
		}
	default:
		return nil, fmt.Errorf("%w: unsupported site data", ErrInvalid)
	}
	for to, from := range aliases {
		fields[to] = siteString(data[from])
	}
	if fields["name"] == "" && (fields["description"] == nil || fields["description"] == "") && site != "character_tavern" {
		return nil, fmt.Errorf("%w: expected a site character name or description", ErrInvalid)
	}
	return json.Marshal(map[string]any{"spec": "chara_card_v2", "spec_version": "2.0", "data": fields})
}

func siteString(values ...any) string {
	for _, val := range values {
		if str, ok := val.(string); ok && str != "" {
			return str
		}
	}
	return ""
}

func siteStrings(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, val := range list {
		if str, ok := val.(string); ok && strings.TrimSpace(str) != "" {
			out = append(out, str)
		}
	}
	return out
}

func siteTags(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, val := range list {
		if obj, ok := val.(map[string]any); ok {
			val = obj["name"]
		}
		if str := siteString(val); str != "" {
			out = append(out, str)
		}
	}
	return out
}

func sitePlainText(markup string) string {
	z := html.NewTokenizer(strings.NewReader(markup))
	var out strings.Builder
	for {
		switch z.Next() {
		case html.TextToken:
			out.Write(z.Text())
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			name, _ := z.TagName()
			if string(name) == "p" || string(name) == "br" {
				out.WriteByte(' ')
			}
		case html.ErrorToken:
			return strings.Join(strings.Fields(out.String()), " ")
		}
	}
}

func wyvernBook(value any) any {
	books, _ := value.([]any)
	var result []map[string]any
	for _, item := range books {
		book, _ := item.(map[string]any)
		entries, _ := book["entries"].([]any)
		for _, item := range entries {
			entry, ok := item.(map[string]any)
			if !ok || entry == nil {
				continue
			}
			for key, fallback := range map[string]any{
				"keys": []string{}, "content": "", "enabled": true, "insertion_order": entry["priority"],
				"case_sensitive": false, "name": "", "priority": 0, "id": 0, "comment": "", "selective": false,
				"secondary_keys": []string{}, "constant": false, "position": "before_char", "extensions": map[string]any{},
			} {
				if entry[key] == nil {
					entry[key] = fallback
				}
			}
			if entry["insertion_order"] == nil {
				entry["insertion_order"] = 0
			}
			if entry["entry_id"] != nil {
				entry["id"] = entry["entry_id"]
			}
			result = append(result, entry)
		}
	}
	if len(result) == 0 {
		return nil
	}
	return map[string]any{"entries": result}
}

// Preserve PNG metadata and use site data only for missing fields.
func sitePNGDocument(site string, original, fallback json.RawMessage) (json.RawMessage, error) {
	if original == nil {
		hints, _, err := cardFields(fallback)
		if err != nil {
			return nil, err
		}
		if text(hints["name"]) == "" && text(hints["description"]) == "" {
			return nil, fmt.Errorf("%w: expected a site character name or description", ErrInvalid)
		}
		return fallback, nil
	}
	if fallback == nil {
		return nil, nil
	}
	fields, top, err := cardFields(original)
	if err != nil {
		return nil, err
	}
	hints, _, err := cardFields(fallback)
	if err != nil {
		return nil, err
	}
	changed := false
	chub := site == "chub" || site == "characterhub"
	if chub {
		for key, legacy := range map[string]string{
			"name": "char_name", "description": "char_persona", "personality": "", "scenario": "world_scenario",
			"first_mes": "char_greeting", "mes_example": "example_dialogue", "creator_notes": "",
			"system_prompt": "", "post_history_instructions": "",
		} {
			if text(hints[key]) != "" && text(fields[key]) == "" && (legacy == "" || text(fields[legacy]) == "") {
				fields[key] = hints[key]
				changed = true
			}
		}
	}
	for _, key := range []string{"tags", "alternate_greetings"} {
		var current, extra []json.RawMessage
		if json.Unmarshal(hints[key], &extra) == nil && len(extra) != 0 {
			_ = json.Unmarshal(fields[key], &current)
			if len(current) != 0 && (!chub || slices.ContainsFunc(current, func(value json.RawMessage) bool { return text(value) != "" })) {
				continue
			}
			fields[key] = hints[key]
			changed = true
		}
	}
	if !changed {
		return nil, nil
	}
	doc, err := json.Marshal(fields)
	if err != nil || top == nil {
		return doc, err
	}
	top["data"] = doc
	return json.Marshal(top)
}
