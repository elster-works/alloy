package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

// testTools returns Tools for the ffmpeg on PATH, skipping when there is
// none (run the tests inside `nix develop`).
func testTools(t *testing.T) *Tools {
	t.Helper()
	ffmpeg, ffprobe := testutil.FFmpegTools(t)
	return &Tools{FFmpeg: ffmpeg, FFprobe: ffprobe, Concurrency: 1}
}

// generate runs ffmpeg with args (inputs and outputs) for test fixtures.
func generate(t *testing.T, tools *Tools, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := tools.runFFmpegQuiet(ctx, args, time.Minute, Process{}); err != nil {
		t.Fatalf("ffmpeg %v: %v", args, err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	testutil.NoError(t, err)
	return data
}

func writeFile(t *testing.T, path string, data []byte) string {
	t.Helper()
	testutil.NoError(t, os.WriteFile(path, data, 0o644))
	return path
}

// tiffOrientation is a minimal little-endian TIFF block holding only the
// Orientation tag.
func tiffOrientation(orientation int) []byte {
	var b bytes.Buffer
	b.WriteString("II*\x00")
	binary.Write(&b, binary.LittleEndian, uint32(8))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, []uint16{0x0112, 3})
	binary.Write(&b, binary.LittleEndian, uint32(1))
	binary.Write(&b, binary.LittleEndian, []uint16{uint16(orientation), 0})
	binary.Write(&b, binary.LittleEndian, uint32(0))
	return b.Bytes()
}

// withJPEGOrientation inserts an EXIF APP1 segment right after SOI.
func withJPEGOrientation(jpeg []byte, orientation int) []byte {
	payload := append([]byte("Exif\x00\x00"), tiffOrientation(orientation)...)
	segment := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(segment[2:], uint16(len(payload)+2))
	out := append([]byte{}, jpeg[:2]...)
	out = append(out, segment...)
	out = append(out, payload...)
	return append(out, jpeg[2:]...)
}

// withWebPEXIF wraps a simple WebP (one "VP8 " or "VP8L" chunk) in an
// extended VP8X container with an EXIF chunk after the image data, the
// usual layout.
func withWebPEXIF(webp []byte, width, height, orientation int) []byte {
	var body bytes.Buffer
	body.WriteString("WEBP")
	body.WriteString("VP8X")
	binary.Write(&body, binary.LittleEndian, uint32(10))
	body.Write([]byte{0x08, 0, 0, 0})
	body.Write(uint24(width - 1))
	body.Write(uint24(height - 1))
	body.Write(webp[12:]) // the VP8 chunk
	exif := tiffOrientation(orientation)
	body.WriteString("EXIF")
	binary.Write(&body, binary.LittleEndian, uint32(len(exif)))
	body.Write(exif)
	if len(exif)%2 == 1 {
		body.WriteByte(0)
	}
	var out bytes.Buffer
	out.WriteString("RIFF")
	binary.Write(&out, binary.LittleEndian, uint32(body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}

// withPNGOrientation inserts an eXIf chunk right after IHDR.
func withPNGOrientation(data []byte, orientation int) []byte {
	exif := tiffOrientation(orientation)
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(exif)))
	chunk = append(chunk, "eXIf"...)
	chunk = append(chunk, exif...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	out := append([]byte{}, data[:33]...)
	out = append(out, chunk...)
	return append(out, data[33:]...)
}

func uint24(v int) []byte { return []byte{byte(v), byte(v >> 8), byte(v >> 16)} }

// decodePNG reads a small test output with the standard library.
func decodePNG(t *testing.T, path string) image.Image {
	t.Helper()
	file, err := os.Open(path)
	testutil.NoError(t, err)
	defer file.Close()
	img, err := png.Decode(file)
	testutil.NoError(t, err)
	return img
}

// probeImage returns an image's codec and dimensions through ffprobe.
func probeImage(t *testing.T, tools *Tools, path string) (codec string, width, height int) {
	t.Helper()
	// Probe opens video only; images go to ffprobe with their own demuxer.
	out, err := tools.probeInput(context.Background(), []string{path}, false)
	if err != nil {
		t.Fatalf("probe %s: %v", filepath.Base(path), err)
	}
	for _, s := range out.Streams {
		if s.CodecType == "video" {
			return s.CodecName, s.Width, s.Height
		}
	}
	t.Fatalf("%s has no image stream", path)
	return "", 0, 0
}
