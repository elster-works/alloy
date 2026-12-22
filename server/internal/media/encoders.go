package media

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Codec is a video codec the ladder can encode.
type Codec string

const (
	CodecH264 Codec = "h264"
	CodecHEVC Codec = "hevc"
	CodecAV1  Codec = "av1"
)

// Codecs lists every codec in the order capability probes report them.
var Codecs = []Codec{CodecH264, CodecHEVC, CodecAV1}

// Acceleration is a hardware encoding backend; AccelNone is software.
type Acceleration string

const (
	AccelNone         Acceleration = "none"
	AccelNVENC        Acceleration = "nvenc"
	AccelQSV          Acceleration = "qsv"
	AccelVAAPI        Acceleration = "vaapi"
	AccelVideoToolbox Acceleration = "videotoolbox"
)

// Accelerations lists every backend in the order capability probes report
// them.
var Accelerations = []Acceleration{AccelNone, AccelNVENC, AccelQSV, AccelVAAPI, AccelVideoToolbox}

// DefaultVAAPIDevice is the render node used when none is configured.
const DefaultVAAPIDevice = "/dev/dri/renderD128"

// Tier is one rung of the configured rendition ladder.
type Tier struct {
	Height int
	MaxFPS int
	// MaxrateKbps is the bitrate the tier's renditions aim for and stay under.
	MaxrateKbps int
	// Codec overrides Settings.VideoCodec for this tier when set.
	Codec Codec
	// OG marks the tier whose rendition powers OpenGraph/social embeds.
	OG bool
	// HDR requests a companion rendition for HDR sources.
	HDR bool
}

// Settings is how the pipeline encodes. The config package owns validation
// and defaults; this package takes the resolved values as given.
type Settings struct {
	VideoCodec           Codec
	HardwareAcceleration Acceleration
	VAAPIDevice          string
	AudioBitrateKbps     int
	Tiers                []Tier
}

// DefaultSettings mirrors the built-in transcoding defaults, for tests and
// capability probes.
func DefaultSettings() Settings {
	return Settings{
		VideoCodec:           CodecH264,
		HardwareAcceleration: AccelNone,
		VAAPIDevice:          DefaultVAAPIDevice,
		AudioBitrateKbps:     128,
		Tiers: []Tier{
			{Height: 1080, MaxFPS: 60, MaxrateKbps: 8000, OG: true},
			{Height: 720, MaxFPS: 60, MaxrateKbps: 5000},
			{Height: 480, MaxFPS: 30, MaxrateKbps: 2500},
		},
	}
}

var encoderMatrix = map[Codec]map[Acceleration]string{
	CodecH264: {AccelNone: "libx264", AccelNVENC: "h264_nvenc", AccelQSV: "h264_qsv", AccelVAAPI: "h264_vaapi", AccelVideoToolbox: "h264_videotoolbox"},
	CodecHEVC: {AccelNone: "libx265", AccelNVENC: "hevc_nvenc", AccelQSV: "hevc_qsv", AccelVAAPI: "hevc_vaapi", AccelVideoToolbox: "hevc_videotoolbox"},
	CodecAV1:  {AccelNone: "libsvtav1", AccelNVENC: "av1_nvenc", AccelQSV: "av1_qsv", AccelVAAPI: "av1_vaapi"},
}

// Encoder returns the ffmpeg encoder for a codec and backend, and false when
// the combination does not exist (AV1 on VideoToolbox).
func Encoder(codec Codec, accel Acceleration) (string, bool) {
	name, ok := encoderMatrix[codec][accel]
	return name, ok
}

// EncoderName is Encoder's name, or "<codec>_<accel>" for a combination
// without an encoder, so reports can still name it.
func EncoderName(codec Codec, accel Acceleration) string {
	if name, ok := Encoder(codec, accel); ok {
		return name
	}
	return string(codec) + "_" + string(accel)
}

// encoderGlobalArgs go before the input.
func encoderGlobalArgs(s Settings) []string {
	if s.HardwareAcceleration != AccelVAAPI {
		return nil
	}
	return []string{"-vaapi_device", s.VAAPIDevice}
}

// videoFilterChain joins filters, uploading frames to the GPU last for
// VAAPI.
func videoFilterChain(s Settings, filters []string, hdr bool) string {
	if s.HardwareAcceleration == AccelVAAPI {
		format := "nv12"
		if hdr {
			format = "p010le"
		}
		filters = append(filters[:len(filters):len(filters)], "format="+format, "hwupload")
	}
	return strings.Join(filters, ",")
}

// encoderVideoArgs is the video encoder and rate control for one encode.
// codec overrides the settings' default. The bitrate is the only rate setting,
// so a tier gives files of the same size with every encoder.
func encoderVideoArgs(s Settings, codec Codec, rateKbps int, hdr bool) ([]string, error) {
	if codec == "" {
		codec = s.VideoCodec
	}
	name, ok := Encoder(codec, s.HardwareAcceleration)
	if !ok {
		return nil, fmt.Errorf("no %s encoder for %s", s.HardwareAcceleration, codec)
	}
	if hdr && codec == CodecH264 {
		return nil, fmt.Errorf("HDR requires HEVC or AV1")
	}
	args := append([]string{"-c:v", name}, encoderModeArgs(s.HardwareAcceleration, codec)...)
	if format := encoderPixelFormat(s.HardwareAcceleration, hdr); format != "" {
		args = append(args, "-pix_fmt", format)
	}
	if codec == CodecHEVC {
		args = append(args, "-tag:v", "hvc1")
		if hdr {
			args = append(args, "-profile:v", "main10")
		}
	}
	return append(args, encoderRateArgs(s.HardwareAcceleration, codec, rateKbps)...), nil
}

// encoderModeArgs picks the preset and rate-control mode, and keeps software
// encoders from adding keyframes of their own at scene changes.
func encoderModeArgs(accel Acceleration, codec Codec) []string {
	switch accel {
	case AccelNone:
		switch codec {
		case CodecH264:
			return []string{"-preset", "veryfast", "-sc_threshold", "0"}
		case CodecHEVC:
			return []string{"-preset", "veryfast", "-x265-params", "scenecut=0"}
		default:
			return []string{"-preset", "8", "-svtav1-params", "scd=0"}
		}
	case AccelNVENC:
		return []string{"-preset", "p5", "-rc", "vbr"}
	case AccelQSV:
		return []string{"-preset", "veryfast"}
	case AccelVAAPI:
		return []string{"-rc_mode", "VBR"}
	default:
		return nil
	}
}

// encoderPixelFormat is empty for VA-API, whose filter chain already uploads
// frames in the right format.
func encoderPixelFormat(accel Acceleration, hdr bool) string {
	switch {
	case accel == AccelVAAPI:
		return ""
	case hdr && accel == AccelNone:
		return "yuv420p10le"
	case hdr:
		return "p010le"
	case accel == AccelQSV:
		return "nv12"
	default:
		return "yuv420p"
	}
}

func encoderRateArgs(accel Acceleration, codec Codec, rateKbps int) []string {
	kbps := func(rate int) string { return strconv.Itoa(rate) + "k" }
	target := rateKbps
	switch {
	case accel == AccelNone && codec == CodecAV1:
		// SVT-AV1 refuses a limit next to a target.
		return []string{"-b:v", kbps(rateKbps)}
	case accel == AccelQSV:
		// Quick Sync ignores the limit without a target, and reads a target
		// equal to the limit as constant bitrate, which pads calm scenes.
		target -= max(1, rateKbps/100)
	}
	bufsize := int(math.Round(float64(rateKbps) * 1.5))
	return []string{"-b:v", kbps(target), "-maxrate", kbps(rateKbps), "-bufsize", kbps(bufsize)}
}
