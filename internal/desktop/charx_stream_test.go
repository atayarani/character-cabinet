package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"strings"
	"testing"
)

func TestCharXValidatesLargePNGAndEveryAnimationFrame(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	var large bytes.Buffer
	if err := png.Encode(&large, image.NewGray(image.Rect(0, 0, 4097, 4097))); err != nil {
		t.Fatal(err)
	}
	if err := writeCharXPNG(context.Background(), io.Discard, bytes.NewReader(large.Bytes()), ""); err != nil {
		t.Fatalf("valid image above 16 megapixels: %v", err)
	}
	animation, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACGFjVEwAAAACAAAAAPONk3AAAAAaZmNUTAAAAAAAAAABAAAAAQAAAAAAAAAAAAEACgAAWn8w0AAAAA1JREFUeJxj+M/A8B8ABQAB/4mZPR0AAAAaZmNUTAAAAAEAAAABAAAAAQAAAAAAAAAAAAEACgAAwQzaBAAAABFmZEFUAAAAAnicY2Bg+P8fAAMCAf/1e6XXAAAAAElFTkSuQmCC")
	if err != nil {
		t.Fatal(err)
	}
	if err := writeCharXPNG(context.Background(), io.Discard, bytes.NewReader(animation), ""); err != nil {
		t.Fatalf("valid animation: %v", err)
	}
	for offset := 8; offset < len(animation); {
		n := int(binary.BigEndian.Uint32(animation[offset:]))
		if string(animation[offset+4:offset+8]) == "fdAT" {
			animation[offset+12] = 0
			binary.BigEndian.PutUint32(animation[offset+8+n:], crc32.ChecksumIEEE(animation[offset+4:offset+8+n]))
			break
		}
		offset += n + 12
	}
	if err := writeCharXPNG(context.Background(), io.Discard, bytes.NewReader(animation), ""); err == nil {
		t.Fatal("accepted corrupt later animation frame")
	}
}

func TestCharXDecodedBudgetValidatesLaterFrames(t *testing.T) {
	animation, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACGFjVEwAAAACAAAAAPONk3AAAAAaZmNUTAAAAAAAAAABAAAAAQAAAAAAAAAAAAEACgAAWn8w0AAAAA1JREFUeJxj+M/A8B8ABQAB/4mZPR0AAAAaZmNUTAAAAAEAAAABAAAAAQAAAAAAAAAAAAEACgAAwQzaBAAAABFmZEFUAAAAAnicY2Bg+P8fAAMCAf/1e6XXAAAAAElFTkSuQmCC")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "5")
	err = writeCharXPNG(context.Background(), io.Discard, bytes.NewReader(animation), "")
	if err == nil || !strings.Contains(err.Error(), "limit of 5 bytes") || !strings.Contains(err.Error(), "CCM_CHARX_MAX_DECODED_BYTES") {
		t.Fatalf("expected actionable budget error: %v", err)
	}
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "10")
	if err := writeCharXPNG(context.Background(), io.Discard, bytes.NewReader(animation), ""); err != nil {
		t.Fatalf("valid animation at larger budget: %v", err)
	}
	for offset := 8; offset < len(animation); {
		n := int(binary.BigEndian.Uint32(animation[offset:]))
		if string(animation[offset+4:offset+8]) == "fdAT" {
			animation[offset+12] = 0
			binary.BigEndian.PutUint32(animation[offset+8+n:], crc32.ChecksumIEEE(animation[offset+4:offset+8+n]))
			break
		}
		offset += n + 12
	}
	if err := writeCharXPNG(context.Background(), io.Discard, bytes.NewReader(animation), ""); err == nil {
		t.Fatal("accepted corrupt frame beyond the former budget")
	}
}

func TestCharXStillCoverPreservesLargeDefaultImage(t *testing.T) {
	const width, height = 4097, 4097
	compressed := charxTestCompressed(t, width, height)
	header := charxTestHeader(width, height)
	idat := charxTestChunk("IDAT", compressed)
	end := charxTestChunk("IEND", nil)
	control := make([]byte, 8)
	binary.BigEndian.PutUint32(control, 1)
	frame := make([]byte, 26)
	binary.BigEndian.PutUint32(frame[4:], width)
	binary.BigEndian.PutUint32(frame[8:], height)
	animated := append(bytes.Clone(header), charxTestChunk("acTL", control)...)
	animated = append(animated, charxTestChunk("fcTL", frame)...)
	animated = append(animated, idat...)
	animated = append(animated, end...)
	var still bytes.Buffer
	if err := writeStillPNG(context.Background(), &still, bytes.NewReader(animated)); err != nil {
		t.Fatal(err)
	}
	expected := append(bytes.Clone(header), idat...)
	expected = append(expected, end...)
	if !bytes.Equal(still.Bytes(), expected) {
		t.Fatal("still cover did not preserve the default image data")
	}
}

func TestCharXValidationBudgetAndAncillaryChunks(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	compressed := charxTestCompressed(t, 1, 1)
	makePNG := func(width, height uint32, gamma []byte, trailing bool) []byte {
		data := charxTestHeader(width, height)
		if gamma != nil {
			data = append(data, charxTestChunk("gAMA", gamma)...)
		}
		idat := bytes.Clone(compressed)
		if trailing {
			idat = append(idat, 42)
		}
		data = append(data, charxTestChunk("IDAT", idat)...)
		return append(data, charxTestChunk("IEND", nil)...)
	}
	for _, tc := range []struct {
		name  string
		data  []byte
		valid bool
	}{
		{"trailing IDAT bytes", makePNG(1, 1, nil, true), true},
		{"invalid gamma length", makePNG(1, 1, []byte{}, false), false},
		{"invalid gamma value", makePNG(1, 1, []byte{0, 0, 0, 0}, false), false},
		{"decoded byte budget", makePNG(50000, 50000, nil, false), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := writeCharXPNG(context.Background(), io.Discard, bytes.NewReader(tc.data), "")
			if (err == nil) != tc.valid {
				t.Fatalf("error %v, valid %v", err, tc.valid)
			}
		})
	}
}
