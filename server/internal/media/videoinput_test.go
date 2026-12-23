package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

// secretVideo writes the file a hostile upload tries to pull in: a short
// H.264 MP4 with ffmpeg's default layout (moov after mdat).
func secretVideo(t *testing.T, tools *Tools, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "secret.mp4")
	generate(t, tools, "-f", "lavfi", "-i", "testsrc2=s=160x120:r=10:d=1",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", path)
	return path
}

// ftypPrefix is a valid file type box, which gets a hostile text file past
// the leading-bytes check so the ffmpeg options alone must stop it.
var ftypPrefix = []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2")

// referenceFiles are text formats ffmpeg's probing would open as a demuxer
// that reads other files: DASH, HLS and concat, each pointing at secret
// relatively and as a file: URL.
func referenceFiles(secret string) map[string]string {
	rel := "../" + filepath.Base(secret)
	dash := func(ref string) string {
		return `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT1S" minBufferTime="PT1S" profiles="urn:mpeg:dash:profile:isoff-on-demand:2011">
<Period><AdaptationSet mimeType="video/mp4"><Representation id="1" bandwidth="1000">
<BaseURL>` + ref + `</BaseURL>
</Representation></AdaptationSet></Period></MPD>
`
	}
	dashSegment := `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT1S" minBufferTime="PT1S" profiles="urn:mpeg:dash:profile:isoff-main:2011">
<Period><AdaptationSet mimeType="video/mp4"><Representation id="1" bandwidth="1000">
<SegmentList duration="1"><Initialization sourceURL="file://` + secret + `"/><SegmentURL media="file://` + secret + `"/></SegmentList>
</Representation></AdaptationSet></Period></MPD>
`
	hls := func(ref string) string {
		return "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXTINF:1.0,\n" + ref + "\n#EXT-X-ENDLIST\n"
	}
	return map[string]string{
		"dash relative":     dash(rel),
		"dash file url":     dash("file://" + secret),
		"dash segment list": dashSegment,
		"hls relative":      hls(rel),
		"hls file url":      hls("file://" + secret),
		"concat absolute":   "ffconcat version 1.0\nfile '" + secret + "'\n",
		"concat relative":   "ffconcat version 1.0\nfile '" + rel + "'\n",
	}
}

func TestDASHFixtureReadsOtherFilesWhenProbedBare(t *testing.T) {
	// Without this the rejection tests below could pass on fixtures ffmpeg
	// never followed.
	tools := testTools(t)
	dir := t.TempDir()
	secret := secretVideo(t, tools, dir)
	work := filepath.Join(dir, "work")
	testutil.NoError(t, os.Mkdir(work, 0o755))
	path := writeFile(t, filepath.Join(work, "source"), []byte(referenceFiles(secret)["dash relative"]))
	out, err := tools.probeInput(context.Background(), []string{path}, false)
	if err != nil {
		t.Fatalf("bare probe of the DASH fixture failed (%v); the fixture no longer exercises the hole", err)
	}
	if len(out.Streams) == 0 || out.Streams[0].Width != 160 {
		t.Fatalf("bare probe did not read the referenced file: %+v", out)
	}
}

func TestVideoInputsRefuseReferenceFormats(t *testing.T) {
	tools := testTools(t)
	tools.Logger = slog.New(slog.DiscardHandler)
	dir := t.TempDir()
	ctx := context.Background()
	secret := secretVideo(t, tools, dir)
	secretBytes := readFile(t, secret)

	for name, body := range referenceFiles(secret) {
		for _, prefixed := range []bool{false, true} {
			label := name
			content := []byte(body)
			if prefixed {
				label += " behind ftyp"
				content = append(slices.Clone(ftypPrefix), content...)
			}
			t.Run(label, func(t *testing.T) {
				work := filepath.Join(t.TempDir(), "work")
				testutil.NoError(t, os.Mkdir(work, 0o755))
				// The relative references resolve against the source's
				// folder, so the secret sits next to it.
				testutil.NoError(t, os.Link(secret, filepath.Join(filepath.Dir(work), filepath.Base(secret))))
				src := writeFile(t, filepath.Join(work, "source"), content)

				_, err := tools.ProbeMedia(ctx, src)
				switch {
				case err == nil:
					t.Fatal("probe accepted the file")
				case prefixed && Kind(err) != FailureExit:
					t.Fatalf("probe: %v, want an ffprobe exit", err)
				case !prefixed && !errors.Is(err, ErrUnsupportedVideo):
					t.Fatalf("probe: %v, want ErrUnsupportedVideo", err)
				}

				// The ffmpeg options must hold on their own, whatever the
				// leading-bytes check let through.
				probeOut := &limitedBuffer{limit: probeOutputLimit}
				err = Run(ctx, Process{
					Name: "ffprobe", Command: tools.FFprobe, Timeout: time.Minute, Stdout: probeOut,
					Args: append([]string{"-v", "quiet", "-print_format", "json", "-show_streams"}, videoInput(src)...),
				})
				if err == nil {
					t.Fatalf("ffprobe with the input options read the file: %s", probeOut.buf.String())
				}

				step := exactCutStep(160, 120, nil, 0)
				settings := DefaultSettings()
				outputs := []string{}
				if _, err := tools.EncodeRendition(ctx, EncodeOptions{
					SrcPath: src, OutDir: filepath.Join(work, "rendition"), Settings: settings, Step: step, DurationMs: 1000,
				}); err == nil {
					t.Error("rendition encode succeeded")
				}
				outputs = append(outputs, filepath.Join(work, "rendition", RenditionFilename))
				if _, err := tools.EncodeExactCut(ctx, CutOptions{
					SourcePath: src, OutDir: filepath.Join(work, "cut"), Settings: settings,
					SourceWidth: 160, SourceHeight: 120, StartMs: 0, EndMs: 900,
				}); err == nil {
					t.Error("exact cut succeeded")
				}
				outputs = append(outputs, filepath.Join(work, "cut", RenditionFilename))
				waveform := filepath.Join(work, "waveform.m4a")
				if err := tools.ExtractWaveformAudio(ctx, src, waveform, 1000); err == nil {
					t.Error("waveform extraction succeeded")
				}
				outputs = append(outputs, waveform)
				if poster, err := tools.ExtractPoster(ctx, src, work, PosterOptions{DurationMs: 1000}); err != nil || poster != nil {
					t.Errorf("poster: %v %v, want no frame", poster, err)
				}
				faststart := filepath.Join(work, "faststart.mp4")
				if got, err := tools.FaststartPath(ctx, src, faststart, "video/mp4"); err != nil || got != src {
					t.Errorf("faststart: %q %v", got, err)
				}
				outputs = append(outputs, faststart)
				if !bytes.Equal(readFile(t, src), content) {
					t.Error("the source was modified")
				}

				// Nothing the steps wrote holds a frame of the secret.
				entries, _ := filepath.Glob(filepath.Join(work, "poster-*"))
				outputs = append(outputs, entries...)
				for _, out := range outputs {
					data, err := os.ReadFile(out)
					if err != nil {
						continue
					}
					if len(data) > 0 && containsChunkOf(data, secretBytes) {
						t.Errorf("%s holds bytes of the referenced file", filepath.Base(out))
					}
					t.Errorf("%s was written (%d bytes)", filepath.Base(out), len(data))
				}
			})
		}
	}
}

// containsChunkOf reports whether data holds any 64-byte window of the
// referenced file's media data.
func containsChunkOf(data, secret []byte) bool {
	const window = 64
	for off := len(secret) / 4; off+window <= len(secret); off += window {
		if bytes.Contains(data, secret[off:off+window]) {
			return true
		}
	}
	return false
}

func TestCheckVideoContainer(t *testing.T) {
	dir := t.TempDir()
	box := func(size uint32, typ string, rest int) []byte {
		b := binary.BigEndian.AppendUint32(nil, size)
		return append(append(b, typ...), make([]byte, rest)...)
	}
	cases := []struct {
		name string
		data []byte
		ok   bool
	}{
		{"ftyp", append(slices.Clone(ftypPrefix), box(8, "mdat", 0)...), true},
		{"quicktime without ftyp", box(16, "wide", 8), true},
		{"mdat to end of file", box(0, "mdat", 32), true},
		{"empty", nil, false},
		{"short", []byte("\x00\x00\x00"), false},
		{"dash", []byte(`<?xml version="1.0"?><MPD>`), false},
		{"hls", []byte("#EXTM3U\n"), false},
		{"concat", []byte("ffconcat version 1.0\n"), false},
		{"matroska", []byte("\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01"), false},
		{"unknown box", box(16, "abcd", 8), false},
		{"box larger than file", box(4096, "ftyp", 8), false},
		{"box smaller than its header", box(4, "ftyp", 8), false},
	}
	for _, tc := range cases {
		path := writeFile(t, filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "-")), tc.data)
		err := checkVideoContainer(path)
		if tc.ok && err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if !tc.ok && !errors.Is(err, ErrUnsupportedVideo) {
			t.Errorf("%s: %v, want ErrUnsupportedVideo", tc.name, err)
		}
	}
	if err := checkVideoContainer(filepath.Join(dir, "missing")); err == nil || errors.Is(err, ErrUnsupportedVideo) {
		t.Errorf("missing file: %v", err)
	}
}

// TestMOVDataReferencesStayClosed builds an MP4 whose video track's data
// reference is a Macintosh alias naming a sibling file, with its own media
// data zeroed. With external references enabled the MOV demuxer reads the
// sibling's samples; with the pipeline's input options it must not.
func TestMOVDataReferencesStayClosed(t *testing.T) {
	tools := testTools(t)
	dir := t.TempDir()
	secret := secretVideo(t, tools, dir)
	decoy := writeFile(t, filepath.Join(dir, "decoy.mp4"), withAliasDataReference(t, readFile(t, secret), filepath.Base(secret)))

	want := frameHashes(t, tools, []string{"-i", secret})
	if len(want) == 0 {
		t.Fatal("secret has no frames")
	}
	input := videoInput(decoy)
	enabled := slices.Clone(input)
	enabled[slices.Index(enabled, "-enable_drefs")+1] = "1"
	if got := frameHashes(t, tools, enabled); !slices.Equal(got, want) {
		t.Fatalf("control: with drefs enabled the decoy decodes to %d frames, not the secret's %d; the fixture no longer exercises data references", len(got), len(want))
	}
	for _, hash := range frameHashes(t, tools, input) {
		if slices.Contains(want, hash) {
			t.Fatal("the pipeline's input options decoded a frame of the referenced file")
		}
	}
}

// frameHashes decodes the first video stream and returns each frame's MD5.
// A decode that fails returns what it produced before failing.
func frameHashes(t *testing.T, tools *Tools, input []string) []string {
	t.Helper()
	args := append(append([]string{"-hide_banner", "-nostdin", "-v", "quiet"}, input...), "-map", "0:v:0", "-f", "framemd5", "-")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, _ := exec.CommandContext(ctx, tools.FFmpeg, args...).Output()
	var hashes []string
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, ",")
		hashes = append(hashes, strings.TrimSpace(fields[len(fields)-1]))
	}
	return hashes
}

// withAliasDataReference zeroes the top-level mdat payload and replaces the
// (single) track's dref with one 'alis' entry pointing at name in the same
// folder. The moov must follow the mdat, so growing it moves no sample.
func withAliasDataReference(t *testing.T, mp4 []byte, name string) []byte {
	t.Helper()
	out := slices.Clone(mp4)
	mdat, ok := findBox(out, 0, len(out), "mdat")
	if !ok {
		t.Fatal("no mdat")
	}
	clear(out[mdat.start+8 : mdat.end])

	var alias []byte
	alias = append(alias, make([]byte, 10)...) // skipped
	alias = append(alias, 0)                   // volume name length
	alias = append(alias, make([]byte, 27)...) // volume name
	alias = append(alias, make([]byte, 12)...) // skipped
	alias = append(alias, byte(len(name)))     // file name length
	alias = append(alias, append([]byte(name), make([]byte, 63-len(name))...)...)
	alias = append(alias, make([]byte, 16)...)      // skipped
	alias = binary.BigEndian.AppendUint16(alias, 1) // levels up from the alias
	alias = binary.BigEndian.AppendUint16(alias, 1) // levels down to the target
	alias = append(alias, make([]byte, 16)...)      // skipped
	path := []byte("/volume/" + name)
	if len(path)%2 == 1 {
		path = append(path, 0)
	}
	alias = binary.BigEndian.AppendUint16(alias, 2) // absolute path record
	alias = binary.BigEndian.AppendUint16(alias, uint16(len(path)))
	alias = append(alias, path...)
	alias = binary.BigEndian.AppendUint16(alias, 0xffff) // end of records
	alias = binary.BigEndian.AppendUint16(alias, 0)

	entry := binary.BigEndian.AppendUint32(nil, uint32(12+len(alias)))
	entry = append(entry, "alis"...)
	entry = append(entry, 0, 0, 0, 0) // flags 0: the data is not in this file
	entry = append(entry, alias...)
	dref := binary.BigEndian.AppendUint32(nil, uint32(16+len(entry)))
	dref = append(dref, "dref"...)
	dref = append(dref, 0, 0, 0, 0)
	dref = binary.BigEndian.AppendUint32(dref, 1)
	dref = append(dref, entry...)

	parents := []box{}
	start, end := 0, len(out)
	for _, typ := range []string{"moov", "trak", "mdia", "minf", "dinf"} {
		b, ok := findBox(out, start, end, typ)
		if !ok {
			t.Fatalf("no %s", typ)
		}
		if typ == "moov" && b.start < mdat.start {
			t.Fatal("moov precedes mdat")
		}
		parents = append(parents, b)
		start, end = b.start+8, b.end
	}
	old, ok := findBox(out, start, end, "dref")
	if !ok {
		t.Fatal("no dref")
	}
	delta := len(dref) - (old.end - old.start)
	for _, p := range parents {
		size := binary.BigEndian.Uint32(out[p.start:])
		binary.BigEndian.PutUint32(out[p.start:], uint32(int(size)+delta))
	}
	return slices.Concat(out[:old.start], dref, out[old.end:])
}

type box struct{ start, end int }

func findBox(data []byte, start, end int, typ string) (box, bool) {
	for off := start; off+8 <= end; {
		size := int(binary.BigEndian.Uint32(data[off:]))
		if size < 8 || off+size > end {
			return box{}, false
		}
		if string(data[off+4:off+8]) == typ {
			return box{off, off + size}, true
		}
		off += size
	}
	return box{}, false
}

func TestAcceptedContainersStillProcess(t *testing.T) {
	// The forced demuxer reads the whole ISO base media family. Each layout
	// a client can produce must still probe, cut, encode and give a poster.
	tools := testTools(t)
	dir := t.TempDir()
	ctx := context.Background()
	video := []string{"-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=1.5", "-f", "lavfi", "-i", "sine=duration=1.5"}
	h264 := []string{"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest"}
	cases := []struct {
		name string
		args []string
		need string // encoder that must be available
	}{
		{"mp4 trailing moov", slices.Concat(video, h264, []string{"a.mp4"}), ""},
		{"mp4 faststart", slices.Concat(video, h264, []string{"-movflags", "+faststart", "b.mp4"}), ""},
		{"fragmented mp4", slices.Concat(video, h264, []string{"-movflags", "+frag_keyframe+empty_moov", "c.mp4"}), ""},
		{"quicktime brand", slices.Concat(video, h264, []string{"-f", "mov", "d.mov"}), ""},
		{"hevc mp4", slices.Concat(video, []string{"-c:v", "libx265", "-preset", "ultrafast", "-tag:v", "hvc1", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", "e.mp4"}), "libx265"},
		{"av1 mp4", slices.Concat(video, []string{"-c:v", "libsvtav1", "-preset", "12", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", "f.mp4"}), "libsvtav1"},
	}
	encoders, err := exec.Command(tools.FFmpeg, "-hide_banner", "-encoders").Output()
	testutil.NoError(t, err)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.need != "" && !bytes.Contains(encoders, []byte(" "+tc.need+" ")) {
				t.Skipf("%s not available", tc.need)
			}
			args := slices.Clone(tc.args)
			out := filepath.Join(dir, args[len(args)-1])
			args[len(args)-1] = out
			generate(t, tools, args...)
			// Uploads are stored without an extension.
			src := filepath.Join(t.TempDir(), "source")
			testutil.NoError(t, os.Rename(out, src))
			probe, err := tools.ProbeMedia(ctx, src)
			testutil.NoError(t, err)
			if probe.Width != 320 || probe.Height != 180 || !probe.HasAudio() {
				t.Fatalf("probe %+v", probe)
			}
			work := filepath.Dir(src)
			played, err := tools.FaststartPath(ctx, src, filepath.Join(work, "faststart.mp4"), "video/mp4")
			testutil.NoError(t, err)
			cut, err := tools.EncodeExactCut(ctx, CutOptions{
				SourcePath: played, OutDir: filepath.Join(work, "cut"), Settings: DefaultSettings(),
				SourceWidth: probe.Width, SourceHeight: probe.Height, SourceFPS: probe.FPS, StartMs: 200, EndMs: 1200,
			})
			testutil.NoError(t, err)
			if cut.Height != 180 || cut.DurationMs < 900 || cut.DurationMs > 1100 {
				t.Fatalf("cut %+v", cut)
			}
			s := DefaultSettings()
			s.Tiers = []Tier{{Height: 144, MaxFPS: 10, MaxrateKbps: 200}}
			if _, err := tools.EncodeRendition(ctx, EncodeOptions{
				SrcPath: played, OutDir: filepath.Join(work, "r144"), Settings: s,
				Step: EffectiveLadder(s, probe.Height, probe.FPS)[0], DurationMs: probe.DurationMs,
			}); err != nil {
				t.Fatal(err)
			}
			testutil.NoError(t, tools.ExtractWaveformAudio(ctx, played, filepath.Join(work, "waveform.m4a"), probe.DurationMs))
			poster, err := tools.ExtractPoster(ctx, played, work, PosterOptions{DurationMs: probe.DurationMs})
			if err != nil || poster == nil {
				t.Fatalf("poster %v %v", poster, err)
			}
		})
	}
}
