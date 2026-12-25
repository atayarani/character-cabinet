package store

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"unicode/utf8"
)

const (
	MaxDocument = 4 << 20
	MaxImage    = 256 << 20
	maxPNGText  = 2 * MaxDocument
)

var pngSignature = []byte{137, 80, 78, 71, 13, 10, 26, 10}

func object(raw json.RawMessage) (map[string]json.RawMessage, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	if len(raw) > MaxDocument {
		return nil, ErrTooLarge
	}
	var fields map[string]json.RawMessage
	if !utf8.Valid(raw) || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, fmt.Errorf("%w: expected a UTF-8 JSON object", ErrInvalid)
	}
	return fields, nil
}

func pngDocument(f *os.File, readText bool) (json.RawMessage, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	var signature [8]byte
	if _, err := io.ReadFull(f, signature[:]); err != nil || !bytes.Equal(signature[:], pngSignature) {
		return nil, fmt.Errorf("%w: invalid PNG signature", ErrInvalid)
	}
	var header [8]byte
	var chara, ccv3 json.RawMessage
	for offset := int64(8); offset+12 <= info.Size(); {
		if _, err := io.ReadFull(f, header[:]); err != nil {
			return nil, err
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:])
		if offset == 8 && (kind != "IHDR" || size != 13) {
			return nil, fmt.Errorf("%w: PNG is missing IHDR", ErrInvalid)
		}
		offset += size + 12
		if offset > info.Size() {
			break
		}
		if kind == "IEND" && size == 0 {
			if ccv3 != nil {
				return ccv3, nil
			}
			return chara, nil
		}
		if readText && size <= maxPNGText && (kind == "tEXt" || kind == "zTXt" || kind == "iTXt") {
			data := make([]byte, int(size)+4)
			if _, err := io.ReadFull(f, data); err != nil {
				return nil, err
			}
			checksum := crc32.Update(crc32.ChecksumIEEE(header[4:]), crc32.IEEETable, data[:size])
			if binary.BigEndian.Uint32(data[size:]) != checksum {
				continue
			}
			key, tail, ok := bytes.Cut(data[:size], []byte{0})
			if !ok || (!bytes.Equal(key, []byte("chara")) && !bytes.Equal(key, []byte("ccv3"))) {
				continue
			}
			doc := pngText(kind, tail)
			if doc != nil {
				if string(key) == "ccv3" {
					ccv3 = doc
				} else {
					chara = doc
				}
			}
		} else if _, err := f.Seek(size+4, io.SeekCurrent); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("%w: incomplete PNG chunk stream", ErrInvalid)
}

func pngText(kind string, raw []byte) json.RawMessage {
	var compressed bool
	switch kind {
	case "zTXt":
		if len(raw) == 0 || raw[0] != 0 {
			return nil
		}
		raw, compressed = raw[1:], true
	case "iTXt":
		if len(raw) < 2 || raw[0] > 1 || raw[1] != 0 {
			return nil
		}
		compressed = raw[0] == 1
		parts := bytes.SplitN(raw[2:], []byte{0}, 3)
		if len(parts) != 3 {
			return nil
		}
		raw = parts[2]
	}
	if compressed {
		r, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil
		}
		defer r.Close()
		raw, err = io.ReadAll(io.LimitReader(r, maxPNGText+1))
		if err != nil || len(raw) > maxPNGText {
			return nil
		}
	}
	raw = bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}))
	if len(raw) != 0 && raw[0] == '{' {
		if _, err := object(raw); err == nil {
			return raw
		}
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(string(bytes.Join(bytes.Fields(raw), nil)))
	if err != nil {
		return nil
	}
	if _, err := object(decoded); err != nil {
		return nil
	}
	return bytes.TrimPrefix(decoded, []byte{0xef, 0xbb, 0xbf})
}
