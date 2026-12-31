package desktop

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"testing"
)

func TestWriteCharXPNGRejectsInvalidImage(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	original := buf.Bytes()
	for _, tc := range []struct {
		name, chunk string
		change      func([]byte)
	}{
		{"zero width", "IHDR", func(p []byte) { binary.BigEndian.PutUint32(p[:4], 0) }},
		{"invalid compressed data", "IDAT", func(p []byte) { p[0] = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.Clone(original)
			for offset := 8; offset < len(data); {
				n := int(binary.BigEndian.Uint32(data[offset:]))
				if string(data[offset+4:offset+8]) == tc.chunk {
					tc.change(data[offset+8 : offset+8+n])
					binary.BigEndian.PutUint32(data[offset+8+n:], crc32.ChecksumIEEE(data[offset+4:offset+8+n]))
					break
				}
				offset += n + 12
			}
			if err := writeCharXPNG(context.Background(), io.Discard, bytes.NewReader(data), ""); err == nil {
				t.Fatal("accepted corrupt PNG")
			}
		})
	}
}

func TestWriteCharXPNGRemovesCardMetadata(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	original := buf.Bytes()
	chunk := []byte("tEXtchara\x00private old card")
	encoded := binary.BigEndian.AppendUint32(nil, uint32(len(chunk)-4))
	encoded = append(encoded, chunk...)
	encoded = binary.BigEndian.AppendUint32(encoded, crc32.ChecksumIEEE(chunk))
	source := append(bytes.Clone(original[:len(original)-12]), encoded...)
	source = append(source, original[len(original)-12:]...)
	var output bytes.Buffer
	if err := writeCharXPNG(context.Background(), &output, bytes.NewReader(source), ""); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(output.Bytes(), original) {
		t.Fatal("did not remove stale card metadata")
	}
}

func charxTestChunk(kind string, data []byte) []byte {
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	chunk = append(chunk, kind...)
	chunk = append(chunk, data...)
	return binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
}

func charxTestCompressed(t *testing.T, width, height int) []byte {
	t.Helper()
	var output bytes.Buffer
	z := zlib.NewWriter(&output)
	row := make([]byte, width+1)
	for i := 0; i < height; i++ {
		if _, err := z.Write(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func charxTestHeader(width, height uint32) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, width)
	binary.BigEndian.PutUint32(ihdr[4:], height)
	ihdr[8] = 8
	return append([]byte("\x89PNG\r\n\x1a\n"), charxTestChunk("IHDR", ihdr)...)
}

func TestWriteCharXPNGLargeCompressedImage(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	const width, height = 4097, 4097
	source := charxTestHeader(width, height)
	source = append(source, charxTestChunk("IDAT", charxTestCompressed(t, width, height))...)
	source = append(source, charxTestChunk("IEND", nil)...)
	var output bytes.Buffer
	if err := writeCharXPNG(context.Background(), &output, bytes.NewReader(source), ""); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(source, output.Bytes()) {
		t.Fatal("image bytes changed")
	}
}

func charxTestAPNG(t *testing.T, later []byte, sequence uint32, frames uint32, frameWidth uint32) []byte {
	t.Helper()
	source := charxTestHeader(2, 2)
	control := make([]byte, 8)
	binary.BigEndian.PutUint32(control, frames)
	source = append(source, charxTestChunk("acTL", control)...)
	frame := make([]byte, 26)
	binary.BigEndian.PutUint32(frame[4:], 2)
	binary.BigEndian.PutUint32(frame[8:], 2)
	source = append(source, charxTestChunk("fcTL", frame)...)
	source = append(source, charxTestChunk("IDAT", charxTestCompressed(t, 2, 2))...)
	binary.BigEndian.PutUint32(frame, 1)
	binary.BigEndian.PutUint32(frame[4:], frameWidth)
	source = append(source, charxTestChunk("fcTL", frame)...)
	data := binary.BigEndian.AppendUint32(nil, sequence)
	data = append(data, later...)
	source = append(source, charxTestChunk("fdAT", data)...)
	return append(source, charxTestChunk("IEND", nil)...)
}

func TestWriteCharXPNGValidatesLaterAPNGFrames(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	valid := charxTestCompressed(t, 2, 2)
	for _, tc := range []struct {
		name                    string
		compressed              []byte
		sequence, frames, width uint32
		wantError               bool
	}{
		{"valid", valid, 2, 2, 2, false},
		{"corrupt later frame", []byte("not a zlib stream"), 2, 2, 2, true},
		{"truncated later frame", valid[:len(valid)-1], 2, 2, 2, true},
		{"wrong frame dimensions", valid, 2, 2, 1, true},
		{"frame outside canvas", valid, 2, 2, 3, true},
		{"wrong sequence", valid, 3, 2, 2, true},
		{"wrong frame count", valid, 2, 3, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := charxTestAPNG(t, tc.compressed, tc.sequence, tc.frames, tc.width)
			var output bytes.Buffer
			err := writeCharXPNG(context.Background(), &output, bytes.NewReader(source), "")
			if (err != nil) != tc.wantError {
				t.Fatalf("error = %v, wantError %v", err, tc.wantError)
			}
			if err == nil && !bytes.Equal(source, output.Bytes()) {
				t.Fatal("animation bytes changed")
			}
		})
	}
}
