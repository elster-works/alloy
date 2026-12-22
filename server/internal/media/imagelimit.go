package media

import (
	"context"
	"runtime"
	"sync/atomic"
)

// Image jobs (resizes, screenshots, thumbnail variants, BlurHash samples,
// poster frames) run ffmpeg on behalf of requests: avatar and banner
// uploads, screenshot edits, poster picks, OIDC avatar sync, game artwork.
// One decode of an image at the pixel cap costs well over 100 MB, so a burst
// of requests that each start one would exhaust memory. Every image job
// therefore takes a slot from the Tools' image limiter first:
//
//   - at most imageSlots jobs run at once, sized from the CPU count;
//   - up to imageMaxWaiting more wait, in arrival order, each until its
//     context ends;
//   - beyond that a job fails at once with ErrBusy, the same error the
//     poster route's KeyedWork returns, so handlers answer both alike.
//
// The media queue's runs bypass the limiter (WithoutImageLimit): their
// number is already bounded by FUNKBILD_TRANSCODE_CONCURRENCY, each runs one
// ffmpeg at a time, and a request burst must neither fail a clip's run
// with ErrBusy nor delay its transcode. Video encodes never take a slot.
const (
	imageSlotsMin = 2
	imageSlotsMax = 4
	// imageWaitingPerSlot sizes the wait queue. A capped job takes well
	// under a second, so a waiter at the back of a full queue waits a few
	// seconds, and a stuck one at most imageTimeout per job ahead of it.
	imageWaitingPerSlot = 4
)

// defaultImageSlots is half the CPUs, clamped to [imageSlotsMin,
// imageSlotsMax]: ffmpeg's image filters are mostly single-threaded, so
// more slots than that only add memory.
func defaultImageSlots() int {
	return min(max(runtime.NumCPU()/2, imageSlotsMin), imageSlotsMax)
}

// jobLimiter is a counting semaphore with a bounded wait queue. Blocked
// senders on a channel are served in arrival order and a freed slot goes
// straight to the oldest waiter, so newcomers cannot overtake the queue.
type jobLimiter struct {
	slots      chan struct{}
	waiting    atomic.Int64
	maxWaiting int64
}

func newJobLimiter(slots, maxWaiting int) *jobLimiter {
	return &jobLimiter{slots: make(chan struct{}, max(1, slots)), maxWaiting: int64(max(0, maxWaiting))}
}

// acquire takes a slot, waiting while ctx allows when none is free. It
// fails with ErrBusy when the wait queue is full and with ctx's error when
// ctx ends first. A nil error must be paired with one release.
func (l *jobLimiter) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case l.slots <- struct{}{}:
		return nil
	default:
	}
	if l.waiting.Add(1) > l.maxWaiting {
		l.waiting.Add(-1)
		return ErrBusy
	}
	defer l.waiting.Add(-1)
	select {
	case l.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *jobLimiter) release() { <-l.slots }

type imageLimitKey struct{}

// WithoutImageLimit marks ctx so image jobs started under it skip the image
// limiter. It is for background work that bounds its own concurrency, like
// the media queue; request handlers never use it.
func WithoutImageLimit(ctx context.Context) context.Context {
	return context.WithValue(ctx, imageLimitKey{}, true)
}

func imageLimitBypassed(ctx context.Context) bool {
	bypass, _ := ctx.Value(imageLimitKey{}).(bool)
	return bypass
}

// imageLimiter returns the Tools' limiter, built on first use so a Tools
// literal works too.
func (t *Tools) imageLimiter() *jobLimiter {
	t.imagesOnce.Do(func() {
		if t.images == nil {
			slots := defaultImageSlots()
			t.images = newJobLimiter(slots, slots*imageWaitingPerSlot)
		}
	})
	return t.images
}

// holdImageSlot takes an image slot for a job made of several ffmpeg runs
// and returns a context under which those runs do not take another, plus
// the release to defer. Under WithoutImageLimit it takes nothing.
func (t *Tools) holdImageSlot(ctx context.Context) (context.Context, func(), error) {
	if imageLimitBypassed(ctx) {
		return ctx, func() {}, nil
	}
	limiter := t.imageLimiter()
	if err := limiter.acquire(ctx); err != nil {
		return nil, nil, err
	}
	return WithoutImageLimit(ctx), limiter.release, nil
}
