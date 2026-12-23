package media

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	posterJPEGQuality = 82
	posterMaxWidth    = 1280
	posterTimeout     = 60 * time.Second

	// A frame is blank when, on a sample that fits inside
	// uniformSampleSize, every channel spans at most uniformChannelRange
	// and has a standard deviation of at most uniformMaxStdev.
	uniformSampleSize   = 64
	uniformChannelRange = 3
	uniformMaxStdev     = 1
)

// Poster is an extracted poster frame.
type Poster struct {
	// JPEGPath is the poster inside the work directory; the caller owns it.
	JPEGPath string
	BlurHash string
}

// PosterOptions configures ExtractPoster.
type PosterOptions struct {
	DurationMs int64
	// At is the container timestamp of the frame to grab, as PickFrame finds
	// it; nil tries the automatic candidates.
	At *time.Duration
	// Probe reuses an existing ffprobe result for videoPath when available.
	Probe *ProbeOutput
}

// ExtractPoster grabs the requested frame, or one of the automatic
// candidates, and returns it as a JPEG with its BlurHash:
//   - a candidate whose grab fails is skipped, since one seek can fail where
//     another works, e.g. past the end of a video stream the audio outlasts;
//   - the first blank frame is the fallback, so a clip that is black
//     throughout gets its earliest frame rather than no poster.
//
// It returns nil, nil only when no candidate yields a frame, the one
// terminal outcome. A timeout before any frame, an ffmpeg that cannot start
// or a filesystem failure is an error: it says nothing about the media, so
// callers retry.
func (t *Tools) ExtractPoster(ctx context.Context, videoPath, workDir string, opts PosterOptions) (*Poster, error) {
	// A file that is not an MP4 has no frame ffmpeg may read; it is the same
	// terminal outcome as a video without one.
	if err := checkVideoContainer(videoPath); err != nil {
		if errors.Is(err, ErrUnsupportedVideo) {
			t.logger().Warn("poster extraction produced no usable frame", "path", videoPath, "reason", err.Error())
			return nil, nil
		}
		return nil, err
	}
	// One image slot covers every candidate, so a poster never fails with
	// ErrBusy halfway through.
	ctx, release, err := t.holdImageSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	probe := opts.Probe
	if probe == nil {
		probe, err = t.probeInput(ctx, videoInput(videoPath), false)
		if err != nil {
			if Kind(err) == FailureExit && ctx.Err() == nil {
				t.logger().Warn("poster probe failed", "path", videoPath, "reason", err.Error())
				return nil, nil
			}
			return nil, err
		}
	}
	filter := posterFilter(probe)
	var blank *posterFrame
	var failure error
	defer func() {
		if blank != nil {
			blank.remove()
		}
	}()
candidates:
	for i, seek := range posterSeeks(opts, probe) {
		frame, err := t.grabPosterFrame(ctx, videoPath, workDir, filter, i, seek)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			switch {
			case Kind(err) == FailureExit:
				if failure == nil {
					failure = err
				}
				continue
			case Kind(err) == FailureTimeout && blank != nil:
				// Every later seek into a file this slow would take as
				// long, so settle for the blank frame an earlier candidate
				// found.
				break candidates
			default:
				return nil, err
			}
		}
		if frame == nil {
			continue
		}
		if !frame.uniform {
			return frame.keep(), nil
		}
		if blank == nil {
			blank = frame
		} else {
			frame.remove()
		}
	}
	if blank != nil {
		poster := blank.keep()
		blank = nil
		return poster, nil
	}
	reason := "ffmpeg wrote no frame"
	if failure != nil {
		reason = failure.Error()
	}
	t.logger().Warn("poster extraction produced no usable frame", "path", videoPath, "reason", reason)
	return nil, nil
}

// posterSeeks lists the seek times to try, counted from the container's start
// time like ffmpeg's -ss.
func posterSeeks(opts PosterOptions, probe *ProbeOutput) []time.Duration {
	if opts.At != nil {
		// A seek yields the first frame at or after it. Stop just short of the
		// frame, or rounding its timestamp up would land on the next one.
		return []time.Duration{max(0, *opts.At-micros(probe.StartTime)-100*time.Microsecond)}
	}
	// The opening frame first: it is the frame playback reveals, so any
	// later candidate makes the thumbnail and the starting picture two
	// different images. The rest are fallbacks for clips that open on a
	// blank frame.
	duration := float64(opts.DurationMs)
	return uniqueClampedTimes([]float64{0, 100, math.Min(1000, duration-100), duration * 0.1, duration * 0.5}, duration)
}

// uniqueClampedTimes keeps millisecond times inside the video.
func uniqueClampedTimes(times []float64, duration float64) []time.Duration {
	maxMs := math.Max(0, duration-50)
	var out []time.Duration
	for _, t := range times {
		if math.IsNaN(t) || math.IsInf(t, 0) {
			continue
		}
		clamped := time.Duration(math.Round(math.Min(math.Max(0, t), maxMs))) * time.Millisecond
		if !slices.Contains(out, clamped) {
			out = append(out, clamped)
		}
	}
	if len(out) == 0 {
		return []time.Duration{0}
	}
	return out
}

// posterFrame is one grabbed candidate, already encoded.
type posterFrame struct {
	jpegPath string
	blurHash string
	uniform  bool
}

func (f *posterFrame) keep() *Poster { return &Poster{JPEGPath: f.jpegPath, BlurHash: f.blurHash} }
func (f *posterFrame) remove()       { _ = os.Remove(f.jpegPath) }

// posterFilter converts HDR to SDR before splitting off the blank and
// BlurHash samples. Match [0:v] by inspecting only the first video stream.
func posterFilter(probe *ProbeOutput) string {
	scale := fmt.Sprintf("scale='min(%d,iw)':-2", posterMaxWidth)
	for _, stream := range probe.Streams {
		if stream.CodecType != "video" {
			continue
		}
		if stream.isHDR() {
			// Tone map in linear RGB, then encode sRGB with JPEG's full-range YCbCr matrix.
			return scale + "," + toneMapFilter + ",zscale=t=iec61966-2-1:m=470bg:r=full,format=yuvj420p"
		}
		break
	}
	return scale
}

// grabPosterFrame runs one ffmpeg that seeks, decodes a single frame, and
// writes the poster JPEG plus the two small samples the blank check and the
// BlurHash need. It returns nil when ffmpeg exits cleanly without a frame,
// as it does for a seek past the last frame.
func (t *Tools) grabPosterFrame(ctx context.Context, videoPath, workDir, filter string, index int, seek time.Duration) (*posterFrame, error) {
	base := filepath.Join(workDir, fmt.Sprintf("poster-%d", index))
	jpegPath, uniformPath, blurPath := base+".jpg", base+".uniform.pam", base+".blur.pam"
	cleanupSamples := func() {
		_ = os.Remove(uniformPath)
		_ = os.Remove(blurPath)
	}
	defer cleanupSamples()

	graph := fmt.Sprintf("[0:v]%s,split=3[poster][u][b];[u]%s,format=rgb24[uniform];[b]%s[blur]",
		filter, insideFilter(uniformSampleSize, uniformSampleSize), blurHashSampleChain())
	jpeg := ImageTransform{Format: FormatJPEG, Quality: posterJPEGQuality}
	args := []string{
		// -ss before -i uses the fast keyframe seek, which is reliable even
		// for large high-bitrate sources.
		"-ss", microsArg(seek.Microseconds()),
	}
	args = append(args, videoInput(videoPath)...)
	args = append(args,
		"-filter_complex", graph,
		"-map", "[poster]", "-frames:v", "1",
	)
	args = append(args, jpeg.encoderArgs()...)
	args = append(args, jpegPath,
		"-map", "[uniform]", "-frames:v", "1", "-c:v", "pam", "-f", "image2", "-update", "1", uniformPath,
		"-map", "[blur]", "-frames:v", "1", "-c:v", "pam", "-f", "image2", "-update", "1", blurPath,
	)
	if err := t.runFFmpegQuiet(ctx, args, posterTimeout, Process{Priority: encodePriority}); err != nil {
		_ = os.Remove(jpegPath)
		return nil, err
	}

	if _, err := os.Stat(jpegPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	frame, err := readPosterSamples(jpegPath, uniformPath, blurPath)
	if err != nil {
		_ = os.Remove(jpegPath)
		return nil, err
	}
	return frame, nil
}

func readPosterSamples(jpegPath, uniformPath, blurPath string) (*posterFrame, error) {
	uniformSample, err := readPAMFile(uniformPath)
	if err != nil {
		return nil, fmt.Errorf("poster sample: %w", err)
	}
	blurSample, err := readPAMFile(blurPath)
	if err != nil {
		return nil, fmt.Errorf("poster blurhash sample: %w", err)
	}
	hash, err := blurHashFromSample(blurSample)
	if err != nil {
		return nil, err
	}
	return &posterFrame{jpegPath: jpegPath, blurHash: hash, uniform: isUniform(uniformSample)}, nil
}

// isUniform reports whether every channel of a sample is nearly constant.
// The standard deviation is the sample one, as libvips' stats computed it.
func isUniform(img rawImage) bool {
	n := img.Width * img.Height
	if n == 0 {
		return true
	}
	for c := range img.Depth {
		lo, hi := 255, 0
		var sum, sum2 float64
		for i := c; i < len(img.Pixels); i += img.Depth {
			v := int(img.Pixels[i])
			lo, hi = min(lo, v), max(hi, v)
			sum += float64(v)
			sum2 += float64(v * v)
		}
		if hi-lo > uniformChannelRange {
			return false
		}
		if n > 1 {
			variance := (sum2 - sum*sum/float64(n)) / float64(n-1)
			if math.Sqrt(math.Max(0, variance)) > uniformMaxStdev {
				return false
			}
		}
	}
	return true
}
