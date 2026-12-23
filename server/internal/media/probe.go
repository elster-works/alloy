package media

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"time"
)

// probeTimeout bounds ffprobe: it reads container metadata only, so anything
// slower is a wedged process.
const probeTimeout = 30 * time.Second

// probeOutputLimit bounds ffprobe's JSON. Real files produce a few KiB; a
// crafted container with thousands of streams must not grow the heap.
const probeOutputLimit = 4 << 20

// ProbeStream is one stream of ffprobe output. Missing fields are zero or
// nil.
type ProbeStream struct {
	// Index is the absolute container stream index, matching ffmpeg's
	// `0:<index>` map; -1 when absent.
	Index          int
	CodecType      string
	CodecName      string
	CodecTagString string
	// Width and Height are the coded size, before Rotation is applied.
	Width  int
	Height int
	// Rotation is the angle of the track's display matrix in degrees.
	Rotation float64
	Profile  string
	// Extradata starts with the first extradataPrefix bytes of the decoder
	// configuration record (avcC, hvcC, av1C).
	Extradata []byte
	// AvgFrameRate is a fraction like "30/1"; "0/0" when unknown.
	AvgFrameRate  string
	PixFmt        string
	ColorTransfer string
}

// displaySize is the size of the picture a player shows and ffmpeg decodes:
// both apply the display matrix, so a quarter turn swaps the sides. ffmpeg
// treats an angle within one degree as a quarter turn.
func (s ProbeStream) displaySize() (width, height int) {
	if math.Abs(math.Mod(math.Abs(s.Rotation), 180)-90) < 1 {
		return s.Height, s.Width
	}
	return s.Width, s.Height
}

func (s ProbeStream) isHDR() bool {
	return s.ColorTransfer == "smpte2084" || s.ColorTransfer == "arib-std-b67"
}

// ProbeOutput is ffprobe's stream and format information.
type ProbeOutput struct {
	Streams        []ProbeStream
	FormatDuration string
	// StartTime is the container time in microseconds that ffmpeg's -ss
	// counts from; 0 when unknown.
	StartTime int64
}

// Probe runs ffprobe on a video file and returns its parsed streams and
// format. The file is opened strictly as MOV/MP4 (see videoInputArgs); one
// that does not start like an MP4 fails with ErrUnsupportedVideo before
// ffprobe runs.
func (t *Tools) Probe(ctx context.Context, path string) (*ProbeOutput, error) {
	input, err := videoInputArgs(path)
	if err != nil {
		return nil, err
	}
	return t.probeInput(ctx, input, true)
}

// probeInput runs ffprobe on the given input options.
func (t *Tools) probeInput(ctx context.Context, input []string, withExtradata bool) (*ProbeOutput, error) {
	out := &limitedBuffer{limit: probeOutputLimit}
	fields := "format=duration,start_time" +
		":stream=index,codec_type,codec_name,codec_tag_string,width,height,profile,avg_frame_rate,pix_fmt,color_transfer" +
		":stream_side_data=rotation"
	args := []string{"-v", "quiet", "-print_format", "json"}
	if withExtradata {
		fields = "format=duration,start_time" +
			":stream=index,codec_type,codec_name,codec_tag_string,width,height,profile,avg_frame_rate,pix_fmt,color_transfer,extradata" +
			":stream_side_data=rotation"
		args = append(args, "-show_data")
	}
	args = append(args, "-show_entries", fields)
	args = append(args, input...)
	err := Run(ctx, Process{
		Name:    "ffprobe",
		Command: t.FFprobe,
		Args:    args,
		Timeout: probeTimeout,
		Stdout:  out,
	})
	if err != nil {
		return nil, err
	}
	parsed, ok := parseProbeJSON(out.buf.Bytes())
	if !ok {
		return nil, errors.New("ffprobe produced unparseable output")
	}
	return parsed, nil
}

// parseProbeJSON reads ffprobe's JSON leniently: a field of the wrong type
// counts as absent rather than failing the whole probe.
func parseProbeJSON(data []byte) (*ProbeOutput, bool) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil || top == nil {
		return nil, false
	}
	out := &ProbeOutput{}
	var format map[string]any
	if json.Unmarshal(top["format"], &format) == nil {
		out.FormatDuration, _ = format["duration"].(string)
		startTime, _ := format["start_time"].(string)
		out.StartTime, _ = parseMicros(startTime)
	}
	var streams []json.RawMessage
	_ = json.Unmarshal(top["streams"], &streams)
	for _, rawStream := range streams {
		var fields map[string]any
		if json.Unmarshal(rawStream, &fields) != nil || fields == nil {
			continue
		}
		stream := ProbeStream{Index: -1}
		if v, ok := intField(fields["index"]); ok {
			stream.Index = v
		}
		stream.CodecType, _ = fields["codec_type"].(string)
		stream.CodecName, _ = fields["codec_name"].(string)
		stream.CodecTagString, _ = fields["codec_tag_string"].(string)
		stream.Width, _ = intField(fields["width"])
		stream.Height, _ = intField(fields["height"])
		stream.Profile, _ = fields["profile"].(string)
		stream.Rotation = rotationField(fields["side_data_list"])
		extradata, _ := fields["extradata"].(string)
		stream.Extradata = parseHexDump(extradata, extradataPrefix)
		stream.AvgFrameRate, _ = fields["avg_frame_rate"].(string)
		stream.PixFmt, _ = fields["pix_fmt"].(string)
		stream.ColorTransfer, _ = fields["color_transfer"].(string)
		out.Streams = append(out.Streams, stream)
	}
	return out, true
}

func intField(v any) (int, bool) {
	f, ok := v.(float64)
	return int(f), ok
}

func rotationField(sideData any) float64 {
	list, _ := sideData.([]any)
	for _, entry := range list {
		fields, _ := entry.(map[string]any)
		if rotation, ok := fields["rotation"].(float64); ok {
			return rotation
		}
	}
	return 0
}

// parseMicros reads one of ffprobe's timestamps, seconds with six decimals,
// as microseconds.
func parseMicros(value string) (int64, bool) {
	seconds, err := parseJSNumber(value)
	if err != nil {
		return 0, false
	}
	return int64(math.Round(seconds * 1e6)), true
}

// extradataPrefix is how much of a decoder configuration record is kept. The
// profile, compatibility and level fields of every codec fit in it; the
// parameter sets after them can run to kilobytes.
const extradataPrefix = 16

// parseHexDump reads the first limit bytes of ffprobe's -show_data output:
//
//	00000000: 0142 c00a ffe1 0018 6742 c00a d902 0bf9  .B......gB......
//
// The hex column has a fixed width, so text that looks like hex in the
// column after it is never read.
func parseHexDump(dump string, limit int) []byte {
	const hexColumn, hexWidth = 10, 40
	var data []byte
	for line := range strings.Lines(dump) {
		if len(data) >= limit {
			break
		}
		line = strings.TrimRight(line, "\n")
		if line == "" {
			continue
		}
		if len(line) < hexColumn {
			return nil
		}
		column := line[hexColumn:min(len(line), hexColumn+hexWidth)]
		decoded, err := hex.DecodeString(strings.ReplaceAll(column, " ", ""))
		if err != nil {
			return nil
		}
		data = append(data, decoded...)
	}
	return data[:min(len(data), limit)]
}

// MediaProbe is what the pipeline needs to know about a media file.
type MediaProbe struct {
	DurationMs int64
	// Width and Height are the size the video is shown at, so a phone's
	// portrait recording is taller than wide.
	Width      int
	Height     int
	VideoCodec string
	HDR        bool
	PixFmt     string
	// AudioCodec is empty when there is no audio track.
	AudioCodec string
	// FPS is the average video frame rate; nil when the container carries
	// none.
	FPS *float64
	// VideoCodecString and AudioCodecString are RFC 6381 codec parameters
	// (e.g. "avc1.64002A", "mp4a.40.2") for canPlayType filtering; empty
	// when the stream lacks the decoder configuration to derive them.
	VideoCodecString string
	AudioCodecString string
}

// HasAudio reports whether the probe found an audio track.
func (p *MediaProbe) HasAudio() bool { return p.AudioCodec != "" }

// SourceCodecs is the combined RFC 6381 codec list for the clip row's
// source_codecs column; empty (store NULL) when the video codec string is
// unknown, so clients fall back to a container-only capability check.
func (p *MediaProbe) SourceCodecs() string {
	if p.VideoCodecString == "" {
		return ""
	}
	return p.Codecs()
}

// Codecs joins the known codec strings, video first.
func (p *MediaProbe) Codecs() string {
	switch {
	case p.VideoCodecString != "" && p.AudioCodecString != "":
		return p.VideoCodecString + "," + p.AudioCodecString
	case p.VideoCodecString != "":
		return p.VideoCodecString
	default:
		return p.AudioCodecString
	}
}

// ProbeMedia reads duration, dimensions and codecs from a media file. It
// fails when the file has no usable video track, which the upload pipeline
// treats as a rejected source.
func (t *Tools) ProbeMedia(ctx context.Context, path string) (*MediaProbe, error) {
	probed, err := t.Probe(ctx, path)
	if err != nil {
		return nil, err
	}
	return mediaProbeFrom(probed)
}

// The error texts end up in a clip's user-visible failure reason.
func mediaProbeFrom(probed *ProbeOutput) (*MediaProbe, error) {
	var video, audio *ProbeStream
	for i := range probed.Streams {
		s := &probed.Streams[i]
		if video == nil && s.CodecType == "video" && s.CodecName != "" {
			video = s
		}
		if audio == nil && s.CodecType == "audio" && s.CodecName != "" && s.Index >= 0 {
			audio = s
		}
	}
	if video == nil {
		return nil, errors.New("No video track found")
	}
	durationSec, err := strconv.ParseFloat(strings.TrimSpace(probed.FormatDuration), 64)
	if err != nil || math.IsNaN(durationSec) || math.IsInf(durationSec, 0) || durationSec <= 0 {
		return nil, errors.New("Could not determine media duration")
	}
	width, height := video.displaySize()
	if width <= 0 || height <= 0 {
		return nil, errors.New("Missing video dimensions")
	}
	probe := &MediaProbe{
		DurationMs:       int64(math.Round(durationSec * 1000)),
		Width:            width,
		Height:           height,
		VideoCodec:       video.CodecName,
		HDR:              video.isHDR(),
		PixFmt:           video.PixFmt,
		FPS:              parseFrameRate(video.AvgFrameRate),
		VideoCodecString: videoCodecString(video),
	}
	if audio != nil {
		probe.AudioCodec = audio.CodecName
		probe.AudioCodecString = audioCodecString(audio)
	}
	return probe, nil
}

func parseFrameRate(value string) *float64 {
	if value == "" {
		return nil
	}
	numText, denText, hasDen := strings.Cut(value, "/")
	num, err := parseJSNumber(numText)
	if err != nil || num <= 0 {
		return nil
	}
	if !hasDen {
		return &num
	}
	den, err := parseJSNumber(denText)
	if err != nil || den <= 0 {
		return nil
	}
	rate := num / den
	return &rate
}

// parseJSNumber parses like JavaScript's Number(): surrounding whitespace is
// allowed and an empty string is not a number here.
func parseJSNumber(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, strconv.ErrSyntax
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, strconv.ErrSyntax
	}
	return v, nil
}

// videoCodecString is the RFC 6381 string of a video track, read from the
// sample entry and the decoder configuration record. Browsers answer
// canPlayType from the exact profile, compatibility and level, so nothing in
// it is guessed: a track without a readable record has no string. The web
// app derives the same strings in web/src/lib/mp4-fragment.ts.
func videoCodecString(s *ProbeStream) string {
	switch config := s.Extradata; s.CodecName {
	case "h264":
		if len(config) < 4 || config[0] != 1 {
			return ""
		}
		tag := "avc1"
		if s.CodecTagString == "avc3" {
			tag = "avc3"
		}
		return fmt.Sprintf("%s.%02X%02X%02X", tag, config[1], config[2], config[3])
	case "hevc":
		if len(config) < 13 || config[0] != 1 {
			return ""
		}
		// Safari refuses HEVC whose sample entry is mis-signalled. The Dolby
		// Vision entries wrap the same configuration: dvhe allows in-band
		// parameter sets like hev1, dvh1 does not.
		tag := "hvc1"
		if s.CodecTagString == "hev1" || s.CodecTagString == "dvhe" {
			tag = "hev1"
		}
		space := [...]string{"", "A", "B", "C"}[config[1]>>6]
		tier := "L"
		if config[1]&0x20 != 0 {
			tier = "H"
		}
		compatibility := bits.Reverse32(binary.BigEndian.Uint32(config[2:6]))
		constraints := config[6:12]
		for len(constraints) > 1 && constraints[len(constraints)-1] == 0 {
			constraints = constraints[:len(constraints)-1]
		}
		codec := fmt.Sprintf("%s.%s%d.%X.%s%d", tag, space, config[1]&0x1f, compatibility, tier, config[12])
		for _, constraint := range constraints {
			codec += fmt.Sprintf(".%X", constraint)
		}
		return codec
	case "av1":
		// The first byte is the marker bit and version 1.
		if len(config) < 4 || config[0] != 0x81 {
			return ""
		}
		tier := "M"
		if config[2]&0x80 != 0 {
			tier = "H"
		}
		depth := "08"
		switch {
		case config[2]&0x60 == 0x60:
			depth = "12"
		case config[2]&0x40 != 0:
			depth = "10"
		}
		return fmt.Sprintf("av01.%d.%02d%s.%s", config[1]>>5, config[1]&0x1f, tier, depth)
	}
	return ""
}

var audioCodecRFC6381 = map[string]string{"ac3": "ac-3", "eac3": "ec-3"}

// audioCodecString is the RFC 6381 audio codec string. Sources may carry
// AAC profiles beyond LC; rendition audio is always AAC-LC. Other audio
// falls back to its (mapped) codec name so the string still fails
// canPlayType in browsers lacking the codec: dropping it would make an
// H.264 + AC-3 source look fully playable and play silently.
func audioCodecString(s *ProbeStream) string {
	if s.CodecName == "aac" {
		switch s.Profile {
		case "HE-AAC":
			return "mp4a.40.5"
		case "HE-AACv2":
			return "mp4a.40.29"
		}
		return "mp4a.40.2"
	}
	if mapped, ok := audioCodecRFC6381[s.CodecName]; ok {
		return mapped
	}
	return s.CodecName
}
