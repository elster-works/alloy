package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
	Width          int
	Height         int
	Profile        string
	Level          *int
	// AvgFrameRate is a fraction like "30/1"; "0/0" when unknown.
	AvgFrameRate  string
	PixFmt        string
	ColorTransfer string
}

func (s ProbeStream) isHDR() bool {
	return s.ColorTransfer == "smpte2084" || s.ColorTransfer == "arib-std-b67"
}

// ProbeOutput is ffprobe's stream and format information.
type ProbeOutput struct {
	Streams        []ProbeStream
	FormatDuration string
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
	return t.probeInput(ctx, input)
}

// probeInput runs ffprobe on the given input options.
func (t *Tools) probeInput(ctx context.Context, input []string) (*ProbeOutput, error) {
	out := &limitedBuffer{limit: probeOutputLimit}
	const fields = "format=duration:stream=index,codec_type,codec_name,codec_tag_string,width,height,profile,level,avg_frame_rate,pix_fmt,color_transfer"
	args := append([]string{"-v", "quiet", "-print_format", "json", "-show_entries", fields}, input...)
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
		if v, ok := intField(fields["level"]); ok {
			stream.Level = &v
		}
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

// MediaProbe is what the pipeline needs to know about a media file.
type MediaProbe struct {
	DurationMs int64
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
	if video.Width <= 0 || video.Height <= 0 {
		return nil, errors.New("Missing video dimensions")
	}
	probe := &MediaProbe{
		DurationMs:       int64(math.Round(durationSec * 1000)),
		Width:            video.Width,
		Height:           video.Height,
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

// h264ProfileIDC maps ffprobe's profile names to profile_idc for the H.264
// profiles the ladder can produce.
var h264ProfileIDC = map[string]int{
	"Baseline":             0x42,
	"Constrained Baseline": 0x42,
	"Main":                 0x4d,
	"High":                 0x64,
	"High 10":              0x6e,
}

func videoCodecString(s *ProbeStream) string {
	switch s.CodecName {
	case "h264":
		idc, ok := h264ProfileIDC[s.Profile]
		if !ok || s.Level == nil {
			return ""
		}
		return fmt.Sprintf("avc1.%s00%s", hexByte(idc), hexByte(*s.Level))
	case "hevc":
		// Raw uploaded sources can carry hev1 sample entries, and Safari
		// refuses HEVC that is mis-signalled. Renditions still use hvc1.
		if s.Level == nil {
			return ""
		}
		tag := "hvc1"
		if s.CodecTagString == "hev1" {
			tag = "hev1"
		}
		if s.Profile == "Main 10" {
			return fmt.Sprintf("%s.2.4.L%d.B0", tag, *s.Level)
		}
		return fmt.Sprintf("%s.1.6.L%d.B0", tag, *s.Level)
	case "av1":
		if s.Level == nil {
			return ""
		}
		depth := "08"
		if strings.Contains(s.PixFmt, "10") {
			depth = "10"
		}
		return fmt.Sprintf("av01.0.%02dM.%s", *s.Level, depth)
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

// hexByte formats v as upper-case hex padded to two digits; values above
// 0xff keep all their digits.
func hexByte(v int) string {
	return fmt.Sprintf("%02X", v)
}
