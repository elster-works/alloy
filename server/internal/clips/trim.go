package clips

// TrimMinRangeMs is the smallest media range a trim may keep.
const TrimMinRangeMs = 1000

// trimFullRangeToleranceMs is the slack when deciding whether a requested
// trim still covers the whole clip.
const trimFullRangeToleranceMs = 50

// TrimKind classifies a requested trim.
type TrimKind uint8

const (
	// TrimInvalid: the range is too short; TrimRange.Reason says so.
	TrimInvalid TrimKind = iota
	// TrimFull: the range covers the whole clip, so nothing is cut.
	TrimFull
	// TrimPartial: cut to [StartMs, EndMs).
	TrimPartial
)

// TrimRange is a resolved trim request.
type TrimRange struct {
	Kind    TrimKind
	StartMs int64
	EndMs   int64
	Reason  string
}

// ResolveTrimRange applies the shared semantics of ingest-time trims (clip
// creation) and re-trims, clamping the request into [0, durationMs]. The
// media run separately re-clamps against the probed duration as the
// backstop.
func ResolveTrimRange(startMs, endMs, durationMs int64) TrimRange {
	start := max(0, startMs)
	end := min(durationMs, endMs)
	// Client probes and packet math can disagree by a few ms, so a range that
	// legitimately reaches the media tail may overshoot durationMs slightly.
	// The requested range must meet the minimum, but the clamped range only
	// has to come within the full-range tolerance of it; otherwise a
	// minimum-length trim ending at the tail would be rejected.
	if endMs-startMs < TrimMinRangeMs || end-start < TrimMinRangeMs-trimFullRangeToleranceMs {
		return TrimRange{Kind: TrimInvalid, Reason: "The trimmed range is too short"}
	}
	if start <= trimFullRangeToleranceMs && end >= durationMs-trimFullRangeToleranceMs {
		return TrimRange{Kind: TrimFull}
	}
	return TrimRange{Kind: TrimPartial, StartMs: start, EndMs: end}
}

// TrimShowsFrame reports whether a clip cut to [startMs, endMs) (trimmed
// false: untrimmed, durationMs long) still shows the source frame at timeMs.
// The frame that starts at endMs is the first one the cut leaves out. An
// owner-picked poster stays only while this holds; the poster route picks
// frames from the same range.
func TrimShowsFrame(trimmed bool, startMs, endMs, timeMs, durationMs int64) bool {
	if !trimmed {
		// Nothing is left out, and a last frame without a duration starts
		// where the video ends.
		return timeMs >= 0 && timeMs <= durationMs
	}
	return timeMs >= startMs && timeMs < endMs
}
