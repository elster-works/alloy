package media

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// FramePick names a poster frame by its time in the source.
type FramePick struct {
	SourcePath string
	// CutPath is the clip's committed cut; empty when viewers play the
	// source itself.
	CutPath string
	// Trim is the source range the clip keeps, its end exclusive; nil keeps
	// everything.
	Trim *Trim
	AtMs int64
}

// PickedFrame is a frame the clip shows.
type PickedFrame struct {
	// Path is the file to grab the frame from.
	Path string
	// At is the frame's container timestamp in Path.
	At time.Duration
	// SourceMs is the frame's time in the source, rounded down. It lies
	// inside the kept range.
	SourceMs int64
}

// timestampSlack is how many microseconds a frame time computed from
// ffprobe's rounded timestamps may fall short of the real one.
const timestampSlack = 2

// PickFrame finds the frame on screen at AtMs: the last one that starts at
// or before it, or the clip's first when AtMs comes before that. It returns
// nil when the clip shows no frame.
//
// With a cut, the frame comes from the cut's own file. An encoder rounds
// timestamps to its frame rate, so a frame within half a frame of the range's
// end can miss the cut even though the source has it inside the range.
func (t *Tools) PickFrame(ctx context.Context, pick FramePick) (*PickedFrame, error) {
	picked, err := t.pickFrame(ctx, pick)
	if err != nil && ctx.Err() == nil && (errors.Is(err, ErrUnsupportedVideo) || Kind(err) == FailureExit) {
		t.logger().Warn("poster frame lookup failed", "path", pick.SourcePath, "reason", err.Error())
		return nil, nil
	}
	return picked, err
}

func (t *Tools) pickFrame(ctx context.Context, pick FramePick) (*PickedFrame, error) {
	lo, hi := int64(0), int64(math.MaxInt64/2)
	if pick.Trim != nil {
		lo, hi = pick.Trim.StartMs*1000, pick.Trim.EndMs*1000
	}
	// Through the end of its millisecond, so a time a player rounded down
	// still names the frame it was taken from.
	at := pick.AtMs*1000 + 999

	source, err := t.openFrameIndex(ctx, pick.SourcePath)
	if err != nil {
		return nil, err
	}
	// Source times count from the container's start time, as ffmpeg's -ss
	// does when it makes the cut.
	shown, ok, err := source.find(ctx, source.startTime+at, func(frames []int64) (int64, bool) {
		return frameShownAt(frames, source.startTime+at, source.startTime+lo-timestampSlack, source.startTime+hi-timestampSlack)
	})
	if err != nil || !ok {
		return nil, err
	}
	picked := &PickedFrame{Path: pick.SourcePath, At: micros(shown)}
	if pick.CutPath != "" {
		cut, err := t.openFrameIndex(ctx, pick.CutPath)
		if err != nil {
			return nil, err
		}
		// The cut's timeline starts at zero where the kept range starts. Its
		// encoder rounds a time halfway between two frames up, so on the way
		// there a tie goes to the later frame, and on the way back to the
		// earlier one.
		want := shown - source.startTime - lo + timestampSlack
		inCut, ok, err := cut.find(ctx, want, func(frames []int64) (int64, bool) { return nearestFrame(frames, want) })
		if err != nil || !ok {
			return nil, err
		}
		picked.Path, picked.At = pick.CutPath, micros(inCut)
		// This is the frame found above, or its neighbour when the encoder
		// left that one out.
		back := inCut + lo + source.startTime - timestampSlack
		if shown, _, err = source.find(ctx, back, func(frames []int64) (int64, bool) { return nearestFrame(frames, back) }); err != nil {
			return nil, err
		}
	}
	picked.SourceMs = (shown - source.startTime + timestampSlack) / 1000
	if pick.Trim != nil {
		picked.SourceMs = min(max(picked.SourceMs, pick.Trim.StartMs), pick.Trim.EndMs-1)
	}
	return picked, nil
}

// frameShownAt is the last frame in [lo, hi) that starts at or before at, or
// the first one when at comes before it. frames is sorted.
func frameShownAt(frames []int64, at, lo, hi int64) (int64, bool) {
	first, _ := slices.BinarySearch(frames, lo)
	end, _ := slices.BinarySearch(frames, hi)
	if first >= end {
		return 0, false
	}
	next, _ := slices.BinarySearch(frames, at+1)
	return frames[min(max(next-1, first), end-1)], true
}

// nearestFrame is the frame closest to at. frames is sorted.
func nearestFrame(frames []int64, at int64) (int64, bool) {
	if len(frames) == 0 {
		return 0, false
	}
	next, _ := slices.BinarySearch(frames, at)
	if next == len(frames) || next > 0 && at-frames[next-1] <= frames[next]-at {
		next--
	}
	return frames[next], true
}

// frameIndex looks up frame times in a video file by its packets, without
// decoding. Times are container timestamps in microseconds.
type frameIndex struct {
	tools *Tools
	input []string
	// startTime and endTime are the container's; endTime is the largest
	// int64 when the duration is unknown.
	startTime, endTime int64
}

func (t *Tools) openFrameIndex(ctx context.Context, path string) (*frameIndex, error) {
	input, err := videoInputArgs(path)
	if err != nil {
		return nil, err
	}
	probe, err := t.probeInput(ctx, input)
	if err != nil {
		return nil, err
	}
	index := &frameIndex{tools: t, input: input, startTime: probe.StartTime, endTime: math.MaxInt64}
	if duration, ok := parseMicros(probe.FormatDuration); ok {
		index.endTime = probe.StartTime + duration
	}
	return index, nil
}

// frameReach is how far around a wanted time the timestamps are read at
// first. Reading them all would read a long recording from end to end.
const frameReach = int64(3_000_000)

// find applies choose to the sorted times of the frames around at, and
// widens the search until more frames cannot change the answer.
func (f *frameIndex) find(ctx context.Context, at int64, choose func(frames []int64) (int64, bool)) (int64, bool, error) {
	for _, reach := range []int64{frameReach, 10 * frameReach} {
		// A side that reaches the file's own bound is read to its end.
		from, to := int64(math.MinInt64), int64(math.MaxInt64)
		if at-reach > f.startTime {
			from = at - reach
		}
		if at+reach < f.endTime {
			to = at + reach
		}
		window, err := f.read(ctx, from, to)
		if err != nil {
			return 0, false, err
		}
		frame, ok := choose(window.times)
		if ok && window.from <= at && max(at, frame) <= window.to {
			return frame, true, nil
		}
	}
	window, err := f.read(ctx, math.MinInt64, math.MaxInt64)
	if err != nil {
		return 0, false, err
	}
	frame, ok := choose(window.times)
	return frame, ok, nil
}

// frameWindow is a stretch of a file's frame times, sorted. No frame between
// from and to is missing.
type frameWindow struct {
	times    []int64
	from, to int64
}

// read lists the frames between from and to; the extreme int64 values leave
// a side open.
//
// Packets come in decode order, so a listing can end before a frame that is
// shown earlier but stored later. No packet is shown before its decode time,
// though, so nothing up to the last decode time seen is missing. At the other
// side ffprobe seeks to a keyframe, and frames stored before a keyframe are
// shown before it.
func (f *frameIndex) read(ctx context.Context, from, to int64) (*frameWindow, error) {
	args := []string{"-v", "quiet", "-select_streams", "v:0", "-show_entries", "packet=pts_time,dts_time,flags", "-of", "csv=p=0"}
	interval := "%"
	if from != math.MinInt64 {
		interval = microsArg(from) + interval
	}
	if to != math.MaxInt64 {
		interval += microsArg(to)
	}
	if interval != "%" {
		args = append(args, "-read_intervals", interval)
	}
	window := &frameWindow{from: from, to: to}
	started := from == math.MinInt64
	lastDecode := int64(math.MinInt64)
	err := Run(ctx, Process{
		Name:    "ffprobe",
		Command: f.tools.FFprobe,
		Args:    append(args, f.input...),
		Timeout: probeTimeout,
		OnStdoutLine: func(line string) {
			fields := strings.Split(line, ",")
			if len(fields) < 3 {
				return
			}
			if decode, ok := parseMicros(fields[1]); ok {
				lastDecode = max(lastDecode, decode)
			}
			shown, ok := parseMicros(fields[0])
			if !ok {
				return
			}
			if !started {
				started, window.from = true, shown
			}
			// D marks a packet the file's edit list hides.
			if !strings.Contains(fields[2], "D") {
				window.times = append(window.times, shown)
			}
		},
	})
	if err != nil {
		return nil, err
	}
	if !started {
		window.from = math.MaxInt64
	}
	if to != math.MaxInt64 {
		window.to = lastDecode
	}
	slices.Sort(window.times)
	return window, nil
}

func micros(us int64) time.Duration { return time.Duration(us) * time.Microsecond }

// microsArg formats microseconds as ffmpeg's time in seconds.
func microsArg(us int64) string {
	return strconv.FormatFloat(float64(us)/1e6, 'f', 6, 64)
}
