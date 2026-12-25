// Package cardpng writes working cards into PNG or APNG artwork without re-encoding it.
package cardpng

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"

	"github.com/atayarani/character-cabinet/internal/store"
)

// Metadata builds the v2 and v3 card chunks. A creator override applies to the export only.
func Metadata(document, book json.RawMessage, creator string) ([]byte, error) {
	var top, fields map[string]json.RawMessage
	if err := json.Unmarshal(document, &top); err != nil {
		return nil, err
	}
	if raw, ok := top["data"]; ok {
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
	} else {
		fields, top = top, make(map[string]json.RawMessage)
	}
	if fields == nil {
		return nil, errors.New("card has no document fields")
	}
	for key, alias := range map[string]string{
		"name": "char_name", "description": "char_persona", "scenario": "world_scenario",
		"first_mes": "char_greeting", "mes_example": "example_dialogue",
	} {
		if _, ok := fields[key]; !ok && fields[alias] != nil {
			fields[key] = fields[alias]
		}
	}
	if creator != "" {
		raw, err := json.Marshal(creator)
		if err != nil {
			return nil, err
		}
		fields["creator"] = raw
	}
	delete(fields, "character_book")
	if book != nil {
		fields["character_book"] = book
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	top["data"] = data
	var chunks []byte
	for i, keyword := range []string{"chara", "ccv3"} {
		if i == 0 {
			top["spec"], top["spec_version"] = json.RawMessage(`"chara_card_v2"`), json.RawMessage(`"2.0"`)
		} else {
			top["spec"], top["spec_version"] = json.RawMessage(`"chara_card_v3"`), json.RawMessage(`"3.0"`)
		}
		doc, err := json.Marshal(top)
		if err != nil {
			return nil, err
		}
		if len(doc) > store.MaxDocument {
			return nil, errors.New("the card and linked lorebook exceed the export size limit")
		}
		size := len(keyword) + 1 + base64.StdEncoding.EncodedLen(len(doc))
		chunks = binary.BigEndian.AppendUint32(chunks, uint32(size))
		start := len(chunks)
		chunks = append(chunks, "tEXt"...)
		chunks = append(chunks, keyword...)
		chunks = append(chunks, 0)
		chunks = base64.StdEncoding.AppendEncode(chunks, doc)
		chunks = binary.BigEndian.AppendUint32(chunks, crc32.ChecksumIEEE(chunks[start:]))
	}
	return chunks, nil
}

// Write copies artwork chunks and replaces the embedded card. A nil source uses a plain cover.
func Write(ctx context.Context, out io.Writer, source io.Reader, metadata []byte) error {
	if source == nil {
		var blank bytes.Buffer
		if err := store.WriteDefaultCover(&blank); err != nil {
			return err
		}
		source = &blank
	}
	const signature = "\x89PNG\r\n\x1a\n"
	r := bufio.NewReader(source)
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil || string(header[:]) != signature {
		return errors.New("invalid PNG signature")
	}
	if _, err := out.Write(header[:]); err != nil {
		return err
	}
	for first := true; ; first = false {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return err
		}
		n := int64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:])
		if (first && (kind != "IHDR" || n != 13)) || (kind == "IEND" && n != 0) || n > store.MaxImage {
			return errors.New("invalid PNG chunk")
		}
		if kind == "tEXt" || kind == "iTXt" || kind == "zTXt" {
			prefix, err := r.Peek(int(min(n, 6)))
			if err != nil {
				return err
			}
			if bytes.HasPrefix(prefix, []byte("chara\x00")) || bytes.HasPrefix(prefix, []byte("ccv3\x00")) {
				if _, err := io.CopyN(io.Discard, r, n+4); err != nil {
					return err
				}
				continue
			}
		}
		if kind == "IEND" {
			if _, err := out.Write(metadata); err != nil {
				return err
			}
		}
		if _, err := out.Write(header[:]); err != nil {
			return err
		}
		if _, err := io.CopyN(out, r, n+4); err != nil {
			return err
		}
		if kind == "IEND" {
			return nil
		}
	}
}
