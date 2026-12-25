package media

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// gopSeconds is the keyframe interval target. Progressive MP4 seeks land on
// keyframes, so a consistent short GOP keeps scrubbing accurate in every
// tier.
const gopSeconds = 2

// RenditionFilename is the name of the encoded file inside an encode's
// output directory.
const RenditionFilename = "media.mp4"

// hdrNameSuffix ends the name of every HDR rendition and of no other.
const hdrNameSuffix = "-hdr"

// LadderStep is one rendition to encode for a particular source.
type LadderStep struct {
	Tier Tier
	// Height is the output frame height, equal to the tier's: taller tiers
	// are left out.
	Height int
	// FPS is the output frame rate, used for GOP sizing.
	FPS int
	// CapFPS says an fps filter must cap the source's frame rate.
	CapFPS bool
	// Codec is the tier override or the settings' default.
	Codec Codec
	// Name is a stable slug from height/fps/codec, e.g. "1080p60".
	Name string
	// OG marks the rendition that powers OpenGraph/social embeds.
	OG bool
	// HDR preserves PQ/HLG at 10 bits. ToneMap converts HDR to SDR.
	HDR     bool
	ToneMap bool
}

// ExpectedLadder is the ladder an encode with these facts produces.
func ExpectedLadder(s Settings, facts FingerprintFacts) []LadderStep {
	var fps *float64
	if facts.SourceFPS != 0 {
		v := float64(facts.SourceFPS)
		fps = &v
	}
	steps := EffectiveLadder(s, facts.Height, fps)
	if !facts.SourceHDR {
		return steps
	}
	for i := range steps {
		steps[i].ToneMap = true
	}

	// Resolve the HDR ladder independently. H.264 and HEVC siblings can
	// collapse to the same Main 10 output, even when their SDR codecs differ.
	var tiers []Tier
	for _, tier := range s.Tiers {
		if !tier.HDR {
			continue
		}
		if tier.Codec == "" {
			tier.Codec = s.VideoCodec
		}
		if tier.Codec == CodecH264 {
			tier.Codec = CodecHEVC
		}
		tiers = append(tiers, tier)
	}
	s.Tiers = tiers
	for _, step := range EffectiveLadder(s, facts.Height, fps) {
		step.HDR = true
		step.OG = false
		// Include fps and codec even when only one tier enables HDR. Toggling
		// a sibling must not change this rendition's identity.
		step.Name = fmt.Sprintf("%dp%d-%s%s", step.Height, step.FPS, step.Codec, hdrNameSuffix)
		steps = append(steps, step)
	}
	return steps
}

// EffectiveLadder is the steps to encode for a source. Tiers taller than the
// source are left out, and tiers that resolve to the same output (height,
// fps, codec) collapse into one that keeps the highest maxrate and inherits
// the og flag. When no step is flagged og, the tallest is the link preview
// rendition. sourceFPS nil means unknown.
func EffectiveLadder(s Settings, sourceHeight int, sourceFPS *float64) []LadderStep {
	tiers := slices.Clone(s.Tiers)
	slices.SortStableFunc(tiers, func(a, b Tier) int { return cmp.Compare(b.Height, a.Height) })

	var steps []LadderStep
	index := map[string]int{}
	for _, tier := range tiers {
		if tier.Height > sourceHeight {
			continue
		}
		// Cap the frame rate when the source exceeds the tier's target, and
		// also when the source rate is unknown: an uncapped 144fps encode is
		// worse than a rare 24->30 upsample.
		capFPS := sourceFPS == nil || *sourceFPS > float64(tier.MaxFPS)
		fps := tier.MaxFPS
		if !capFPS {
			fps = int(math.Round(*sourceFPS))
		}
		fps = max(1, fps)
		codec := tier.Codec
		if codec == "" {
			codec = s.VideoCodec
		}
		step := LadderStep{Tier: tier, Height: tier.Height, FPS: fps, CapFPS: capFPS, Codec: codec, OG: tier.OG}
		key := fmt.Sprintf("%d:%d:%s", step.Height, fps, codec)
		if i, ok := index[key]; ok {
			existing := &steps[i]
			og := existing.OG || tier.OG
			if existing.Tier.MaxrateKbps >= tier.MaxrateKbps {
				existing.OG = og
				continue
			}
			step.OG = og
			*existing = step
			continue
		}
		index[key] = len(steps)
		steps = append(steps, step)
	}

	slices.SortStableFunc(steps, func(a, b LadderStep) int { return CompareRenditions(a.Height, a.FPS, b.Height, b.FPS) })
	entries := make([]RenditionNameEntry, len(steps))
	hasOG := false
	for i, step := range steps {
		entries[i] = RenditionNameEntry{Height: step.Height, FPS: step.FPS, Codec: string(step.Codec)}
		hasOG = hasOG || step.OG
	}
	names := DeriveRenditionNames(entries)
	for i := range steps {
		// Unflagged ladders still get an unambiguous link preview: the
		// tallest.
		if !hasOG {
			steps[i].OG = i == 0
		}
		steps[i].Name = names[i]
	}
	return steps
}

// CompareRenditions orders renditions best first: taller, then higher frame
// rate. Ties (tiers that differ only in codec) compare equal, so a stable
// sort keeps their order. The admin ladder, the encoder and the player menu
// all list renditions in this order.
func CompareRenditions(aHeight, aFPS, bHeight, bFPS int) int {
	if aHeight != bHeight {
		return bHeight - aHeight
	}
	return bFPS - aFPS
}

// RenditionNameEntry is the input to DeriveRenditionNames.
type RenditionNameEntry struct {
	Height int
	FPS    int
	Codec  string
}

// DeriveRenditionNames names renditions in input order. The base name is
// "<height>p"; the fps is appended only when entries of the same height
// differ in fps, and the codec only when names still collide, so names stay
// stable URL-safe slugs like "1080p", "1080p60" or "1080p-hevc".
func DeriveRenditionNames(entries []RenditionNameEntry) []string {
	fpsByHeight := map[int]map[int]bool{}
	for _, e := range entries {
		if fpsByHeight[e.Height] == nil {
			fpsByHeight[e.Height] = map[int]bool{}
		}
		fpsByHeight[e.Height][e.FPS] = true
	}
	base := func(e RenditionNameEntry) string {
		if len(fpsByHeight[e.Height]) > 1 {
			return fmt.Sprintf("%dp%d", e.Height, e.FPS)
		}
		return fmt.Sprintf("%dp", e.Height)
	}
	counts := map[string]int{}
	for _, e := range entries {
		counts[base(e)]++
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		name := base(e)
		if counts[name] > 1 {
			name += "-" + e.Codec
		}
		names[i] = name
	}
	return names
}

// Trim is a source-time cut in milliseconds.
type Trim struct {
	StartMs int64
	EndMs   int64
}

// Both video and stills tone map in linear RGB before applying their
// respective BT.709 video or sRGB JPEG transfer functions.
const toneMapFilter = "zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=mobius:desat=2"

// renditionArgs builds the ffmpeg arguments for one ladder step. The source
// is opened strictly as MOV/MP4 (videoInput). A trim cuts on the decode
// side: -ss before -i plus an output duration. With a
// re-encode this is frame-exact, since ffmpeg decodes from the preceding
// keyframe and discards frames before the seek point.
func renditionArgs(s Settings, threads int, srcPath string, step LadderStep, trim *Trim) ([]string, error) {
	videoArgs, err := encoderVideoArgs(s, step.Codec, step.Tier.MaxrateKbps, step.HDR)
	if err != nil {
		return nil, err
	}
	gop := strconv.Itoa(int(math.Round(float64(step.FPS) * gopSeconds)))
	filters := []string{fmt.Sprintf("scale=-2:%d:flags=lanczos", step.Height)}
	if step.HDR {
		// Normalize full-range captures to limited-range video before encoding.
		filters[0] += ":out_range=tv"
		filters = append(filters, "format=yuv420p10le")
	}
	if step.CapFPS {
		filters = append(filters, fmt.Sprintf("fps=%d", step.Tier.MaxFPS))
	}

	if step.ToneMap {
		filters = append(filters, toneMapFilter, "zscale=t=bt709:m=bt709:r=limited:dither=error_diffusion", "format=yuv420p")
	}
	args := encoderGlobalArgs(s)
	if trim != nil {
		args = append(args, "-ss", jsNumber(float64(trim.StartMs)/1000))
	}
	args = append(args, videoInput(srcPath)...)
	if trim != nil {
		args = append(args, "-t", jsNumber(float64(trim.EndMs-trim.StartMs)/1000))
	}
	args = append(args, "-map", "0:v:0", "-map", "0:a:0?")
	args = append(args, videoArgs...)
	args = append(args,
		"-vf", videoFilterChain(s, filters, step.HDR),
		"-g", gop,
		"-keyint_min", gop,
		"-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%d)", gopSeconds),
		"-c:a", "aac",
		"-b:a", strconv.Itoa(s.AudioBitrateKbps)+"k",
		"-ac", "2",
	)
	if s.HardwareAcceleration == AccelNone && threads > 0 {
		args = append(args, "-threads", strconv.Itoa(threads))
	}
	return append(args, "-movflags", "+faststart", RenditionFilename), nil
}

// EncodedRendition is a finished encode.
type EncodedRendition struct {
	// Path is the encoded progressive MP4 inside the output directory.
	Path   string
	Width  int
	Height int
	FPS    int
	// DurationMs is the probed output duration: the cut length when a trim
	// was applied.
	DurationMs int64
	// Codecs is the RFC 6381 codec list; empty when it could not be
	// derived.
	Codecs    string
	SizeBytes int64
}

// EncodeOptions configures one rendition encode.
type EncodeOptions struct {
	SrcPath string
	// OutDir receives RenditionFilename; it is created when missing.
	OutDir   string
	Settings Settings
	Step     LadderStep
	// DurationMs is the expected output duration (the trim length when Trim
	// is set). It sizes the timeout and maps progress.
	DurationMs int64
	Trim       *Trim
	// OnProgress receives 0..1.
	OnProgress func(fraction float64)
	// OnHardwareFailed runs when the hardware encode failed and the step
	// falls back to software, so the caller can skip hardware for the
	// remaining steps.
	OnHardwareFailed func()
}

func (t *Tools) encodeRendition(ctx context.Context, opts EncodeOptions, s Settings) (*EncodedRendition, error) {
	if err := checkVideoContainer(opts.SrcPath); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return nil, err
	}
	args, err := renditionArgs(s, t.Threads, opts.SrcPath, opts.Step, opts.Trim)
	if err != nil {
		return nil, err
	}
	durationSec := float64(opts.DurationMs) / 1000
	err = t.RunFFmpeg(ctx, FFmpegRun{
		Args:    args,
		Dir:     opts.OutDir,
		Timeout: TranscodeTimeout(opts.DurationMs),
		OnProgress: func(outTimeSec float64) {
			if durationSec <= 0 || opts.OnProgress == nil {
				return
			}
			opts.OnProgress(min(1, outTimeSec/durationSec))
		},
	})
	if err != nil {
		return nil, err
	}
	path := filepath.Join(opts.OutDir, RenditionFilename)
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	probed, err := t.ProbeMedia(ctx, path)
	if err != nil {
		return nil, err
	}
	if opts.Step.HDR && (!probed.HDR || !strings.Contains(probed.PixFmt, "10")) {
		return nil, errLostHDR
	}
	if opts.Step.ToneMap && probed.HDR {
		return nil, fmt.Errorf("tone-mapped output still signals HDR")
	}
	fps := float64(opts.Step.FPS)
	if probed.FPS != nil {
		fps = *probed.FPS
	}
	return &EncodedRendition{
		Path:       path,
		Width:      probed.Width,
		Height:     probed.Height,
		FPS:        int(math.Round(fps)),
		DurationMs: probed.DurationMs,
		Codecs:     probed.Codecs(),
		SizeBytes:  info.Size(),
	}, nil
}

var errLostHDR = errors.New("encoder did not preserve 10-bit HDR")

// EncodeRendition encodes one ladder step as a progressive (faststart) MP4.
// When a hardware encoder exits with an error, the step is retried once in
// software and OnHardwareFailed is called.
func (t *Tools) EncodeRendition(ctx context.Context, opts EncodeOptions) (*EncodedRendition, error) {
	out, err := t.encodeRendition(ctx, opts, opts.Settings)
	if err == nil {
		return out, nil
	}
	// Retry encoder failures and hardware that silently lost HDR. Cancellation, a timeout, a missing binary or a filesystem
	// error says nothing about the hardware, so it propagates instead of
	// starting a second encode and disabling hardware for the rest of the
	// run.
	if (Kind(err) != FailureExit && err != errLostHDR) || opts.Settings.HardwareAcceleration == AccelNone {
		return nil, err
	}
	t.logger().Warn("hardware encode failed; falling back to software",
		"acceleration", string(opts.Settings.HardwareAcceleration), "height", opts.Step.Height, "err", err)
	if opts.OnHardwareFailed != nil {
		opts.OnHardwareFailed()
	}
	software := opts.Settings
	software.HardwareAcceleration = AccelNone
	return t.encodeRendition(ctx, opts, software)
}

// EvenFloor rounds down to an even number.
func EvenFloor(v int) int { return v / 2 * 2 }

// jsNumber formats like JavaScript's String(number) for the values ffmpeg
// arguments use (no exponents).
func jsNumber(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
