// Package media wraps ffmpeg and ffprobe and does all image and video
// processing: probing uploads, the rendition ladder and its encodes, exact
// cuts, poster frames, screenshots, thumbnail variants, BlurHashes, encoder
// capability probes and safe remote image fetches.
//
// Pixels never enter the Go heap: every decode, resize and encode runs in an
// ffmpeg child process that reads and writes files. The only pixel data Go
// sees is the small raw sample behind a BlurHash or a blank-frame check.
// Image headers are parsed in Go before any decode, so dimensions and type
// are checked without trusting the decoder.
package media

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elster-works/funkbild/server/internal/env"
)

// Tools runs the media binaries. Build one with NewTools at startup and
// share it; it is safe for concurrent use.
type Tools struct {
	// FFmpeg and FFprobe are the binaries to run.
	FFmpeg  string
	FFprobe string
	// Threads caps software encoder threads; 0 lets ffmpeg pick.
	Threads int
	// Concurrency is how many encodes the media queue may run at once.
	// Tools itself does not enforce it.
	Concurrency int
	// Logger receives warnings; nil uses slog.Default().
	Logger *slog.Logger

	capabilities capabilityCache
	// images bounds image jobs; see imagelimit.go.
	images     *jobLimiter
	imagesOnce sync.Once
}

// NewTools resolves the binaries from the deploy-time settings: an explicit
// path wins, then a jellyfin-ffmpeg install, then ffmpeg on PATH. ffprobe
// defaults to the sibling of the resolved ffmpeg.
func NewTools(cfg env.Transcode) *Tools {
	ffmpeg := ResolveFFmpegPath(cfg.FfmpegPath)
	return &Tools{
		FFmpeg:      ffmpeg,
		FFprobe:     ResolveFFprobePath(cfg.FfprobePath, ffmpeg),
		Threads:     cfg.Threads,
		Concurrency: max(1, cfg.Concurrency),
		Logger:      slog.Default().With("scope", "media"),
	}
}

func (t *Tools) logger() *slog.Logger {
	if t.Logger != nil {
		return t.Logger
	}
	return slog.Default().With("scope", "media")
}

var jellyfinFFmpegPaths = []string{
	"/usr/lib/jellyfin-ffmpeg/ffmpeg",
	"/usr/share/jellyfin-ffmpeg/ffmpeg",
	"/opt/homebrew/opt/jellyfin-ffmpeg/bin/ffmpeg",
	"/usr/local/opt/jellyfin-ffmpeg/bin/ffmpeg",
}

// ResolveFFmpegPath returns configured when set, else the first installed
// jellyfin-ffmpeg, else "ffmpeg".
func ResolveFFmpegPath(configured string) string {
	if configured != "" {
		return configured
	}
	for _, candidate := range jellyfinFFmpegPaths {
		if fileExists(candidate) {
			return candidate
		}
	}
	return "ffmpeg"
}

// ResolveFFprobePath returns configured when set. ffprobe ships next to
// ffmpeg in every supported install (Jellyfin bundles, Nix, distro
// packages), so a resolved ffmpeg path implies its sibling; otherwise
// "ffprobe" from PATH.
func ResolveFFprobePath(configured, ffmpegPath string) string {
	if configured != "" {
		return configured
	}
	if strings.HasSuffix(ffmpegPath, "/ffmpeg") {
		sibling := strings.TrimSuffix(ffmpegPath, "ffmpeg") + "ffprobe"
		if fileExists(sibling) {
			return sibling
		}
	}
	return "ffprobe"
}

// batchArgs go first on every unattended ffmpeg run: no banner, never read
// stdin.
var batchArgs = []string{"-hide_banner", "-nostdin"}

const (
	minTranscodeTimeout = 5 * time.Minute
	maxTranscodeTimeout = 2 * time.Hour
	stderrTailLines     = 100
	// encodePriority deprioritises encoding, which is background work, so
	// it never starves request handling or other services on small hosts.
	encodePriority = 10
)

// TranscodeTimeout is the timeout for a transcode of media with the given
// duration: generous enough for slow CPU encodes (~30x realtime worst case),
// clamped so very short clips still get a workable window and a wedged
// process cannot run for hours.
func TranscodeTimeout(durationMs int64) time.Duration {
	d := time.Duration(durationMs) * time.Millisecond * 30
	return min(max(d, minTranscodeTimeout), maxTranscodeTimeout)
}

// FFmpegRun is one ffmpeg invocation through RunFFmpeg.
type FFmpegRun struct {
	// Args are the input and output arguments; RunFFmpeg adds the logging,
	// overwrite and progress flags in front.
	Args    []string
	Timeout time.Duration
	Dir     string
	// OnProgress receives the seconds of media written so far, so callers
	// can turn it into a fraction of a known duration.
	OnProgress func(outTimeSec float64)
}

// RunFFmpeg runs ffmpeg logging errors only, overwriting outputs, at a low
// scheduling priority. Progress comes from `-progress pipe:1`. The last
// stderr lines are attached to a failure for diagnosis.
func (t *Tools) RunFFmpeg(ctx context.Context, run FFmpegRun) error {
	args := make([]string, 0, len(batchArgs)+6+len(run.Args))
	args = append(args, batchArgs...)
	args = append(args, "-v", "error", "-y", "-progress", "pipe:1")
	args = append(args, run.Args...)
	tail := &tailLines{n: stderrTailLines}
	return Run(ctx, Process{
		Name:     "ffmpeg",
		Command:  t.FFmpeg,
		Args:     args,
		Timeout:  run.Timeout,
		Dir:      run.Dir,
		Priority: encodePriority,
		OnStdoutLine: func(line string) {
			if run.OnProgress == nil {
				return
			}
			key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok || key != "out_time_us" {
				return
			}
			us, err := strconv.ParseFloat(value, 64)
			if err == nil && us >= 0 {
				run.OnProgress(us / 1e6)
			}
		},
		OnStderrLine:  tail.add,
		FailureDetail: tail.String,
	})
}

// runFFmpegQuiet runs ffmpeg without progress output, for image work whose
// outputs may use stdout. Each run takes an image slot first (see
// imagelimit.go) unless ctx already holds one or bypasses the limit.
func (t *Tools) runFFmpegQuiet(ctx context.Context, args []string, timeout time.Duration, p Process) error {
	ctx, release, err := t.holdImageSlot(ctx)
	if err != nil {
		return err
	}
	defer release()
	full := make([]string, 0, len(batchArgs)+3+len(args))
	full = append(full, batchArgs...)
	full = append(full, "-v", "error", "-y")
	full = append(full, args...)
	tail := &tailLines{n: stderrTailLines}
	p.Name = "ffmpeg"
	p.Command = t.FFmpeg
	p.Args = full
	p.Timeout = timeout
	p.OnStderrLine = tail.add
	p.FailureDetail = tail.String
	return Run(ctx, p)
}
