package mediaqueue

import (
	"math"
	"sync"
	"time"

	"github.com/elster-works/funkbild/server/internal/media"
)

// Progress phases besides the ladder, in units of one tier's height*fps
// cost scale: publishing the source, the poster, and the final commit.
const (
	sourcePhaseCost   = 1
	posterPhaseCost   = 0.4
	finalizePhaseCost = 0.4
	basePhaseCost     = sourcePhaseCost + posterPhaseCost + finalizePhaseCost
)

// tierCost is a tier's share of the progress bar.
func tierCost(height, fps int) float64 { return float64(height * fps) }

// progressTracker maps phase progress onto the clip's 0-99 percentage. 100
// is written only by the ready commit.
type progressTracker struct {
	mu        sync.Mutex
	total     float64
	completed float64
	write     func(pct int)
}

func newProgressTracker(ladder []media.LadderStep, write func(pct int)) *progressTracker {
	total := float64(basePhaseCost)
	for _, step := range ladder {
		total += tierCost(step.Height, step.FPS)
	}
	return &progressTracker{total: total, write: write}
}

// writeAt reports fraction of the phase in progress, which costs phaseCost.
func (p *progressTracker) writeAt(phaseCost, fraction float64) {
	p.mu.Lock()
	completed := p.completed
	p.mu.Unlock()
	fraction = max(0, min(1, fraction))
	pct := int(math.Floor((completed + phaseCost*fraction) / p.total * 100))
	p.write(min(99, pct))
}

// complete closes a phase of phaseCost.
func (p *progressTracker) complete(phaseCost float64) {
	p.mu.Lock()
	p.completed += phaseCost
	p.mu.Unlock()
	p.writeAt(0, 0)
}

// progressWriter throttles progress writes to one every two seconds (always
// letting 99 through), never moves backwards, and announces a percentage
// only when the row actually advanced.
type progressWriter struct {
	mu          sync.Mutex
	lastPct     int
	lastWriteAt time.Time
	commit      func(pct int) (bool, error)
	onCommitted func(pct int)
	onError     func(err error)
}

func (w *progressWriter) write(pct int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	if pct <= w.lastPct {
		return
	}
	if now.Sub(w.lastWriteAt) < 2*time.Second && pct < 99 {
		return
	}
	w.lastPct = pct
	w.lastWriteAt = now
	advanced, err := w.commit(pct)
	if err != nil {
		w.onError(err)
		return
	}
	if advanced {
		w.onCommitted(pct)
	}
}
