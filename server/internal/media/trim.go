package media

import (
	"context"
	"math"
)

const (
	// cutQuality is the CRF-scale quality of the exact cut (mapped to the
	// equivalent knob of hardware encoders). It is well below the rendition
	// default so the cut is near-transparent: it is the clip's canonical
	// playback media, not a tier.
	cutQuality = 18
	// cutMinAudioKbps keeps the cut's audio near-transparent whatever the
	// tier bitrate.
	cutMinAudioKbps = 192
	// cutMaxBitsPerPixel caps the cut's bitrate in H.264 bits per pixel per
	// second. Generous: at CRF 18 it only tames pathological spikes
	// (confetti, static).
	cutMaxBitsPerPixel = 0.15
	cutMinMaxrateKbps  = 8000
	cutMaxMaxrateKbps  = 100_000
	cutFallbackFPS     = 30
)

// CutOptions configures EncodeExactCut.
type CutOptions struct {
	SourcePath string
	OutDir     string
	Settings   Settings
	// Source dimensions and frame rate (nil when unknown).
	SourceWidth  int
	SourceHeight int
	SourceFPS    *float64
	SourceHDR    bool
	StartMs      int64
	EndMs        int64
	// OnHardwareFailed is as in EncodeOptions.
	OnHardwareFailed func()
}

// EncodeExactCut cuts [StartMs, EndMs] out of the source with a frame-exact
// re-encode. The range is a web upload's ingest trim or a later re-trim and
// applies to the stored original.
//
// The cut is in effect a source-resolution rendition, so it reuses the
// rendition encode with its hardware fallback and a source-shaped step. It
// is always H.264 High + AAC at source resolution and frame rate and
// near-transparent quality: universally decodable, so playback never
// depends on stale renditions once the cut commits.
func (t *Tools) EncodeExactCut(ctx context.Context, opts CutOptions) (*EncodedRendition, error) {
	s := opts.Settings
	s.Quality = min(s.Quality, cutQuality)
	s.AudioBitrateKbps = max(s.AudioBitrateKbps, cutMinAudioKbps)
	step := exactCutStep(opts.SourceWidth, opts.SourceHeight, opts.SourceFPS)
	step.ToneMap = opts.SourceHDR
	return t.EncodeRendition(ctx, EncodeOptions{
		SrcPath:          opts.SourcePath,
		OutDir:           opts.OutDir,
		Settings:         s,
		Step:             step,
		Trim:             &Trim{StartMs: opts.StartMs, EndMs: opts.EndMs},
		DurationMs:       opts.EndMs - opts.StartMs,
		OnHardwareFailed: opts.OnHardwareFailed,
	})
}

// exactCutStep is a source-shaped ladder step: source resolution and frame
// rate, always H.264.
func exactCutStep(width, height int, sourceFPS *float64) LadderStep {
	fpsValue := float64(cutFallbackFPS)
	if sourceFPS != nil {
		fpsValue = *sourceFPS
	}
	fps := max(1, int(math.Round(fpsValue)))
	// The scale filter emits -2:<height>, so odd source heights round to
	// even.
	evenHeight := EvenFloor(height)
	maxrate := int(math.Round(float64(width*height*fps) * cutMaxBitsPerPixel / 1000))
	maxrate = min(cutMaxMaxrateKbps, max(cutMinMaxrateKbps, maxrate))
	return LadderStep{
		Tier:   Tier{Height: evenHeight, MaxFPS: fps, MaxrateKbps: maxrate},
		Height: evenHeight,
		FPS:    fps,
		Codec:  CodecH264,
		Name:   "cut",
	}
}
