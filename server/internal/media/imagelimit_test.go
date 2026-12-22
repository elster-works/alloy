package media

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

// largePNG writes a PNG of w×h that compresses to almost nothing, like the
// small file with a huge canvas a hostile upload would send.
func largePNG(t *testing.T, tools *Tools, dir string, w, h int) string {
	t.Helper()
	path := filepath.Join(dir, "large.png")
	generate(t, tools, "-f", "lavfi", "-i", "color=c=gray:s="+strconv.Itoa(w)+"x"+strconv.Itoa(h), "-frames:v", "1", "-update", "1", path)
	return path
}

// liveChildren counts this process's running child processes.
func liveChildren(t *testing.T) int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Error(err)
		return 0
	}
	self := strconv.Itoa(os.Getpid())
	n := 0
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		// pid (comm) state ppid ...; comm may hold spaces or parentheses.
		rest := stat[bytes.LastIndexByte(stat, ')')+1:]
		fields := strings.Fields(string(rest))
		if len(fields) > 1 && fields[1] == self && fields[0] != "Z" {
			n++
		}
	}
	return n
}

func TestImageJobsNeverExceedTheLimit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("counts children through /proc")
	}
	tools := testTools(t)
	dir := t.TempDir()
	in := largePNG(t, tools, dir, 4000, 4000)
	header, err := ValidateImageFile(in, ContentTypePNG, 0)
	testutil.NoError(t, err)
	const slots, jobs = 2, 6
	tools.images = newJobLimiter(slots, jobs)

	var peak atomic.Int64
	stop := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if n := int64(liveChildren(t)); n > peak.Load() {
				peak.Store(n)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()

	errs := testutil.Concurrent(jobs, func(i int) error {
		return tools.TransformImage(t.Context(), in, header, filepath.Join(dir, "out-"+strconv.Itoa(i)+".webp"), UserAvatar)
	})
	close(stop)
	<-sampled
	for i, err := range errs {
		if err != nil {
			t.Errorf("job %d: %v", i, err)
		}
	}
	if got := peak.Load(); got != slots {
		t.Fatalf("peak live ffmpeg children = %d, want exactly %d", got, slots)
	}
	if tools.images.running() != 0 || tools.images.queued() != 0 {
		t.Fatalf("limiter not drained: %d running, %d queued", tools.images.running(), tools.images.queued())
	}
}

// fullLimiter gives tools a limiter whose every slot the test holds.
func fullLimiter(t *testing.T, tools *Tools, slots, maxWaiting int) {
	t.Helper()
	tools.images = newJobLimiter(slots, maxWaiting)
	for range slots {
		testutil.NoError(t, tools.images.acquire(context.Background()))
	}
}

func waitQueued(t *testing.T, l *jobLimiter, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for l.queued() != n {
		if time.Now().After(deadline) {
			t.Fatalf("queued = %d, want %d", l.queued(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestFullImageQueueFailsFast(t *testing.T) {
	tools := testTools(t)
	dir := t.TempDir()
	in := largePNG(t, tools, dir, 64, 64)
	header, err := ValidateImageFile(in, ContentTypePNG, 0)
	testutil.NoError(t, err)
	fullLimiter(t, tools, 1, 1)

	// A cancelled job leaves no file and immediately frees its waiting place.
	ctx, cancel := context.WithCancel(context.Background())
	out := filepath.Join(dir, "cancelled.webp")
	done := make(chan error, 1)
	go func() { done <- tools.TransformImage(ctx, in, header, out, UserAvatar) }()
	waitQueued(t, tools.images, 1)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled waiter is still waiting")
	}
	if tools.images.queued() != 0 || tools.images.running() != 1 {
		t.Fatalf("after cancel: %d queued, %d running", tools.images.queued(), tools.images.running())
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("the cancelled job ran ffmpeg")
	}

	waiter := make(chan error, 1)
	go func() {
		waiter <- tools.TransformImage(t.Context(), in, header, filepath.Join(dir, "waiter.webp"), UserAvatar)
	}()
	waitQueued(t, tools.images, 1)

	start := time.Now()
	err = tools.TransformImage(context.Background(), in, header, filepath.Join(dir, "refused.webp"), UserAvatar)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("refusal took %v", elapsed)
	}
	// The other image entry points refuse the same way.
	if _, err := tools.ImageBlurHash(context.Background(), in); !errors.Is(err, ErrBusy) {
		t.Errorf("blurhash: %v", err)
	}
	if _, err := tools.ThumbnailVariants(context.Background(), largeJPEG(t, tools, dir), dir); !errors.Is(err, ErrBusy) {
		t.Errorf("thumbnail variants: %v", err)
	}

	// Released, the queued job runs.
	tools.images.release()
	testutil.NoError(t, <-waiter)
}

func largeJPEG(t *testing.T, tools *Tools, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "thumb.jpg")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	// generate bypasses the full limiter: it is test setup, not a job.
	ctx, cancel := context.WithTimeout(WithoutImageLimit(context.Background()), time.Minute)
	defer cancel()
	testutil.NoError(t, tools.runFFmpegQuiet(ctx, []string{"-f", "lavfi", "-i", "testsrc2=s=320x180", "-frames:v", "1", "-update", "1", path}, time.Minute, Process{}))
	return path
}

func TestPosterHoldsOneImageSlotAndBypassSkipsTheLimit(t *testing.T) {
	tools := testTools(t)
	dir := t.TempDir()
	src := testVideo(t, tools, dir, "testsrc2=s=320x240:r=30:d=3")
	fullLimiter(t, tools, 1, 0)

	// A full limiter refuses a request's poster before any frame grab...
	if _, err := tools.ExtractPoster(context.Background(), src, dir, PosterOptions{DurationMs: 3000}); !errors.Is(err, ErrBusy) {
		t.Fatalf("poster with no slot: %v, want ErrBusy", err)
	}
	// ...while the media queue's runs, marked WithoutImageLimit, go ahead.
	poster, err := tools.ExtractPoster(WithoutImageLimit(context.Background()), src, dir, PosterOptions{DurationMs: 3000})
	if err != nil || poster == nil {
		t.Fatalf("bypassed poster: %v %v", poster, err)
	}

	// With one free slot, a poster that tries several candidates takes it
	// once and never queues behind itself.
	tools.images.release()
	black := testVideo(t, tools, t.TempDir(), "color=c=black:s=320x240:r=30:d=3")
	if poster, err := tools.ExtractPoster(context.Background(), black, dir, PosterOptions{DurationMs: 3000}); err != nil || poster == nil {
		t.Fatalf("multi-candidate poster: %v %v", poster, err)
	}
	if tools.images.running() != 0 {
		t.Fatal("poster kept its slot")
	}
}

func (l *jobLimiter) running() int { return len(l.slots) }
func (l *jobLimiter) queued() int  { return int(l.waiting.Load()) }
