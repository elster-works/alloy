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
	Height      int
	MaxFPS      int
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
	// Quality is a CRF-scale value (lower is better), mapped to the
	// equivalent rate-control knob of hardware encoders.
	Quality          int
	AudioBitrateKbps int
	Tiers            []Tier
}

// DefaultSettings mirrors the built-in transcoding defaults, for tests and
// capability probes.
func DefaultSettings() Settings {
	return Settings{
		VideoCodec:           CodecH264,
		HardwareAcceleration: AccelNone,
		VAAPIDevice:          DefaultVAAPIDevice,
		Quality:              22,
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
// codec overrides the settings' default; maxrateKbps <= 0 means uncapped.
func encoderVideoArgs(s Settings, codec Codec, maxrateKbps int, hdr bool) ([]string, error) {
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
	args := encoderQualityArgs(s, codec, name, hdr)
	if hdr && codec == CodecHEVC {
		args = append(args, "-profile:v", "main10")
	}
	if maxrateKbps <= 0 {
		return args, nil
	}
	rate := strconv.Itoa(maxrateKbps) + "k"
	bufsize := strconv.Itoa(int(math.Round(float64(maxrateKbps)*1.5))) + "k"
	if s.HardwareAcceleration == AccelVAAPI {
		args = append(args, "-b:v", rate)
	}
	return append(args, "-maxrate", rate, "-bufsize", bufsize), nil
}

func encoderQualityArgs(s Settings, codec Codec, name string, hdr bool) []string {
	format := "yuv420p"
	if s.HardwareAcceleration == AccelQSV {
		format = "nv12"
	}
	if hdr {
		format = "p010le"
		if s.HardwareAcceleration == AccelNone {
			format = "yuv420p10le"
		}
	}
	q := strconv.Itoa(s.Quality)
	hvc1 := func(args []string) []string {
		if codec == CodecHEVC {
			return append(args, "-tag:v", "hvc1")
		}
		return args
	}
	switch s.HardwareAcceleration {
	case AccelNone:
		switch codec {
		case CodecH264:
			return []string{"-c:v", name, "-preset", "veryfast", "-crf", q, "-pix_fmt", format, "-sc_threshold", "0"}
		case CodecHEVC:
			return []string{"-c:v", name, "-preset", "veryfast", "-crf", q, "-pix_fmt", format, "-x265-params", "scenecut=0", "-tag:v", "hvc1"}
		default:
			return []string{"-c:v", name, "-preset", "8", "-crf", q, "-pix_fmt", format, "-svtav1-params", "scd=0"}
		}
	case AccelNVENC:
		return hvc1([]string{"-c:v", name, "-preset", "p5", "-rc", "vbr", "-cq", q, "-b:v", "0", "-pix_fmt", format})
	case AccelQSV:
		return hvc1([]string{"-c:v", name, "-preset", "veryfast", "-global_quality", q, "-pix_fmt", format})
	case AccelVAAPI:
		return hvc1([]string{"-c:v", name, "-rc_mode", "VBR"})
	default:
		// VideoToolbox takes a 1-100 quality where higher is better.
		vt := int(math.Round(float64((51-s.Quality)*100) / 51))
		vt = max(1, min(100, vt))
		return hvc1([]string{"-c:v", name, "-q:v", strconv.Itoa(vt), "-pix_fmt", format})
	}
}
