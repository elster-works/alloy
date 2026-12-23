package media

import (
	"context"
	"math"
)

const (
	// cutMinAudioKbps keeps the cut's audio near-transparent whatever the
	// tier bitrate.
	cutMinAudioKbps = 192
	// cutBitsPerPixel sets the cut's bitrate from its size and frame rate. It
	// is generous, because the cut is the clip's canonical playback media and
	// not a tier.
	cutBitsPerPixel = 0.15
	cutMinRateKbps  = 8000
	cutMaxRateKbps  = 100_000
	// cutSourceFactor keeps the cut of a small file small. Twice the source's
	// bitrate leaves room for sources in a more efficient codec than H.264.
	// It never takes more than half off: a source's average says little about
	// the few busy seconds in it, and the cut needs a keyframe of its own.
	cutSourceFactor = 2
	cutFallbackFPS  = 30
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
	// SourceKbps is the source file's average bitrate; 0 when unknown.
	SourceKbps int
	SourceHDR  bool
	StartMs    int64
	EndMs      int64
	// OnHardwareFailed is as in EncodeOptions.
	OnHardwareFailed func()
}

// EncodeExactCut cuts [StartMs, EndMs] out of the source with a frame-exact
// re-encode. The range is a web upload's ingest trim or a later re-trim and
// applies to the stored original.
//
// The cut is in effect a source-resolution rendition, so it reuses the
// rendition encode with its hardware fallback and a source-shaped step. It
// is always H.264 High + AAC at source resolution and frame rate and a
// generous bitrate: universally decodable, so playback never depends on stale
// renditions once the cut commits.
func (t *Tools) EncodeExactCut(ctx context.Context, opts CutOptions) (*EncodedRendition, error) {
	s := opts.Settings
	s.AudioBitrateKbps = max(s.AudioBitrateKbps, cutMinAudioKbps)
	step := exactCutStep(opts.SourceWidth, opts.SourceHeight, opts.SourceFPS, opts.SourceKbps)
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
func exactCutStep(width, height int, sourceFPS *float64, sourceKbps int) LadderStep {
	fpsValue := float64(cutFallbackFPS)
	if sourceFPS != nil {
		fpsValue = *sourceFPS
	}
	fps := max(1, int(math.Round(fpsValue)))
	// The scale filter emits -2:<height>, so odd source heights round to
	// even.
	evenHeight := EvenFloor(height)
	full := int(math.Round(float64(width*height*fps) * cutBitsPerPixel / 1000))
	rate := min(cutMaxRateKbps, max(cutMinRateKbps, full))
	if sourceKbps > 0 {
		rate = min(rate, max(sourceKbps*cutSourceFactor, full/2))
	}
	return LadderStep{
		Tier:   Tier{Height: evenHeight, MaxFPS: fps, MaxrateKbps: rate},
		Height: evenHeight,
		FPS:    fps,
		Codec:  CodecH264,
		Name:   "cut",
	}
}
