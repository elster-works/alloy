package mediaqueue

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/migrations"
)

// The background repair of existing ready clips must leave current media
// alone: a server started on a database an earlier release wrote must not
// re-encode or delete what that release considered done. Each case takes a
// clip the pipeline made ready, rewrites its row into a shape old or seeded
// data can have, runs one repair at a time and checks for unexpected follow-up work.

// toolLog wraps ffmpeg and ffprobe in scripts that record every invocation.
type toolLog struct {
	dir string
}

func newToolLog(t *testing.T, real *media.Tools) (*toolLog, *media.Tools) {
	t.Helper()
	dir := t.TempDir()
	wrap := func(name, target string) string {
		path := filepath.Join(dir, name)
		script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + shellQuote(filepath.Join(dir, name+".log")) +
			"\nexec " + shellQuote(target) + " \"$@\"\n"
		testutil.NoError(t, os.WriteFile(path, []byte(script), 0o755))
		return path
	}
	tools := &media.Tools{
		FFmpeg:      wrap("ffmpeg", real.FFmpeg),
		FFprobe:     wrap("ffprobe", real.FFprobe),
		Concurrency: 1,
		Logger:      quietLog(),
	}
	return &toolLog{dir: dir}, tools
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (l *toolLog) runs(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(l.dir, name+".log"))
	if os.IsNotExist(err) {
		return nil
	}
	testutil.NoError(t, err)
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

// ffmpegKinds sorts ffmpeg runs into video encodes (renditions and cuts
// write media.mp4), waveform extractions and the rest (poster grabs,
// thumbnail variants, BlurHash samples).
func ffmpegKinds(runs []string) (encodes, waveforms, other int) {
	for _, run := range runs {
		switch {
		case strings.HasSuffix(run, " media.mp4") || strings.Contains(run, "/media.mp4"):
			encodes++
		case strings.Contains(run, "waveform.m4a"):
			waveforms++
		default:
			other++
		}
	}
	return
}

func fileHash(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	testutil.NoError(t, err)
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// repairSnapshot is everything a thumbnail-only run must leave alone.
type repairSnapshot struct {
	// row is the clip row minus the thumbnail, queue and timestamp columns.
	row string
	// renditions is every clip_rendition row, all columns.
	renditions string
	// files hashes the source, waveform and rendition files.
	files map[string]string
	// intents is the deletion ledger's entries for those files.
	intents string
}

// untouchedRowSQL selects the clip columns a thumbnail run must not write.
const untouchedRowSQL = `
select (to_jsonb(c) - array[
	'thumb_key', 'thumb_blur_hash', 'thumb_failed_at', 'updated_at', 'failure_reason',
	'encode_request_id', 'encode_request_force', 'encode_requested_at', 'encode_run_after',
	'encode_priority', 'encode_claimed_request_id', 'encode_run_id', 'encode_locked_at',
	'encode_attempt', 'encode_progress', 'encode_stage', 'encode_tier', 'encode_tier_index',
	'encode_tier_count', 'encode_generation', 'encode_failed_generation'])::text
from clip c where id = $1`

func (f *fixture) repairSnapshot(id string) repairSnapshot {
	f.t.Helper()
	var s repairSnapshot
	if err := f.pool.QueryRow(f.ctx, untouchedRowSQL, id).Scan(&s.row); err != nil {
		f.t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.ctx, `
		select coalesce(jsonb_agg(to_jsonb(r) order by r.name), '[]')::text
		from clip_rendition r where r.clip_id = $1`, id).Scan(&s.renditions); err != nil {
		f.t.Fatal(err)
	}
	var keys []string
	if err := f.pool.QueryRow(f.ctx, `
		select array_remove(array[c.source_key, c.waveform_key, c.cut_key], null)
			|| array(select storage_key from clip_rendition r where r.clip_id = c.id)
		from clip c where c.id = $1`, id).Scan(&keys); err != nil {
		f.t.Fatal(err)
	}
	s.files = map[string]string{}
	for _, key := range keys {
		path, err := f.storage.Clips.LocalPath(key)
		if err != nil {
			f.t.Fatal(err)
		}
		s.files[key] = fileHash(f.t, path)
	}
	if err := f.pool.QueryRow(f.ctx, `
		select coalesce(jsonb_agg(jsonb_build_array(storage_key, reason, source_id, revision) order by storage_key), '[]')::text
		from storage_deletion where storage_key = any($1)`, keys).Scan(&s.intents); err != nil {
		f.t.Fatal(err)
	}
	return s
}

// readyClipForRepair runs a clip through the pipeline and stops the queue,
// leaving a ready clip with source, waveform, thumbnail, two renditions and
// the current fingerprint.
func (f *fixture) readyClipForRepair() (string, clipState) {
	f.t.Helper()
	q := f.newQueue(1)
	f.start(q)
	id := f.insertClip(clipOptions{})
	q.Wake()
	s := f.waitIdle(id)
	q.Stop()
	if s.Status != "ready" || len(s.Renditions) != 2 || s.ThumbKey == nil || s.WaveformKey == nil || s.EncodeFingerprint == nil {
		f.t.Fatalf("base clip not ready: %+v", s)
	}
	// The staged upload's deletion is due now; settle it so only intents the
	// repair run queues are left.
	f.drainDeletions()
	return id, s
}

func qualityMigration(t *testing.T) string {
	t.Helper()
	names, err := fs.Glob(migrations.FS, "*_drop_transcoding_quality.sql")
	if err != nil || len(names) != 1 {
		t.Fatalf("migration = %v, %v", names, err)
	}
	sql, err := fs.ReadFile(migrations.FS, names[0])
	testutil.NoError(t, err)
	return string(sql)
}

func TestRepairMatchesLegacyPolicy(t *testing.T) {
	t.Parallel()
	staleSettings := func(f *fixture) string {
		s := Settings(f.config.Transcoding())
		s.Tiers[0].MaxrateKbps++
		return media.EncodeFingerprint(s, media.FingerprintFacts{Height: 144, SourceFPS: 10})
	}
	cases := []struct {
		name string
		// sql rewrites the ready clip ($1 is its id). The thumbnail file is
		// removed when removeThumb is set.
		sql           string
		args          func(f *fixture) []any
		removeThumb   bool
		want          action
		probeDuration bool
		// upgrade runs the migration that takes the quality out of stored
		// fingerprints after sql. The settings then have another signature,
		// so that starting the queue advances the generation.
		upgrade bool
	}{
		{name: "thumbnail key null", want: actionThumbnail, removeThumb: true,
			sql: `update clip set thumb_key = null, thumb_blur_hash = null where id = $1`},
		{name: "thumbnail key null, blurhash kept", want: actionThumbnail, removeThumb: true,
			sql: `update clip set thumb_key = null where id = $1`},
		{name: "thumbnail file missing, key set", want: noClaim, removeThumb: true,
			sql: `select $1::uuid`},
		{name: "thumbnail null, codec columns null", want: actionThumbnail, removeThumb: true,
			sql: `update clip set thumb_key = null, thumb_blur_hash = null, source_video_codec = null,
				source_audio_codec = null, source_codecs = null, cut_codecs = null where id = $1`},
		{name: "thumbnail null, waveform null", want: actionThumbnail, removeThumb: true,
			sql: `update clip set thumb_key = null, thumb_blur_hash = null, waveform_key = null where id = $1`},
		{name: "thumbnail null, durations null", want: actionThumbnail, removeThumb: true, probeDuration: true,
			sql: `update clip set thumb_key = null, thumb_blur_hash = null, duration_ms = null,
				source_duration_ms = null where id = $1`},
		{name: "thumbnail null, older generation", want: actionThumbnail, removeThumb: true,
			sql: `update clip set thumb_key = null, thumb_blur_hash = null, encode_generation = 0 where id = $1`},
		{name: "thumbnail null, extraction failed before", want: noClaim, removeThumb: true,
			sql: `update clip set thumb_key = null, thumb_blur_hash = null, thumb_failed_at = now() where id = $1`},
		// The claim leaves this clip alone instead of settling it as
		// quarantined on every pass.
		{name: "thumbnail null, same encode quarantined", want: noClaim, removeThumb: true,
			sql: `update clip set thumb_key = null, thumb_blur_hash = null,
				encode_failed_fingerprint = encode_fingerprint, encode_failed_generation = 1 where id = $1`},
		{name: "older generation, media current", want: actionSkip,
			sql: `update clip set encode_generation = 0 where id = $1`},
		// Clips from a release that still had a quality setting, at any value.
		{name: "encoded with a quality, media current", want: actionSkip, upgrade: true,
			sql: `update clip set encode_generation = 0,
				encode_fingerprint = replace(encode_fingerprint, '"a":', '"q":30,"a":') where id = $1`},
		// The new generation must not retry the encodes that failed for good.
		{name: "failed with a quality, same encode quarantined", want: actionQuarantine, removeThumb: true, upgrade: true,
			sql: `update clip set thumb_key = null, thumb_blur_hash = null, encode_failed_generation = 1,
				encode_fingerprint = replace(encode_fingerprint, '"a":', '"q":22,"a":'),
				encode_failed_fingerprint = replace(encode_fingerprint, '"a":', '"q":22,"a":') where id = $1`},
		{name: "failed with a quality, new ladder", want: actionFull, upgrade: true,
			sql: `update clip set encode_failed_generation = 1,
				encode_fingerprint = replace($2::text, '"a":', '"q":18,"a":'),
				encode_failed_fingerprint = replace($2::text, '"a":', '"q":22,"a":') where id = $1`,
			args: func(f *fixture) []any { return []any{staleSettings(f)} }},
		// A run a killed process left behind, out of attempts: recovery
		// requeues it at once, and the policy settles it as current media
		// before the attempt cap is looked at.
		{name: "orphaned lease, media current", want: actionSkip,
			sql: `update clip set encode_run_id = gen_random_uuid(), encode_locked_at = now() - interval '1 hour',
				encode_claimed_request_id = gen_random_uuid(), encode_attempt = 3 where id = $1`},
		// The policy compares the stored fingerprint with the expected one
		// before it looks at the thumbnail, so a null fingerprint is a full
		// run.
		{name: "thumbnail null, fingerprint null", want: actionFull, removeThumb: true,
			sql: `update clip set thumb_key = null, thumb_blur_hash = null, encode_fingerprint = null where id = $1`},
		{name: "thumbnail null, older ladder", want: actionFull, removeThumb: true,
			sql:  `update clip set thumb_key = null, thumb_blur_hash = null, encode_fingerprint = $2 where id = $1`,
			args: func(f *fixture) []any { return []any{staleSettings(f)} }},
		{name: "thumbnail null, frame rate unknown", want: actionFull, removeThumb: true,
			sql: `update clip set thumb_key = null, thumb_blur_hash = null, source_fps = null where id = $1`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			id, base := f.readyClipForRepair()

			if tc.removeThumb {
				testutil.NoError(t, f.storage.Thumbnails.Delete(*base.ThumbKey))
			}
			args := []any{id}
			if tc.args != nil {
				args = append(args, tc.args(f)...)
			}
			testutil.Exec(t, f.pool, tc.sql, args...)
			if tc.upgrade {
				if fp := *f.state(id).EncodeFingerprint; !strings.Contains(fp, `"q":`) {
					t.Fatalf("no quality in %s", fp)
				}
				testutil.Exec(t, f.pool, `update instance_setting set value = value || '{"signature":"old"}' where key = $1`, generationKey)
				testutil.Exec(t, f.pool, qualityMigration(t))
			}
			before := f.repairSnapshot(id)
			mutated := f.state(id)

			log, tools := newToolLog(t, f.tools)
			q := f.newQueue(1)
			q.tools = tools
			testutil.NoError(t, q.prepare(f.ctx))
			f.runNext(q, tc.want)
			if tc.want != noClaim {
				f.runNext(q, noClaim)
			}
			after := f.state(id)
			if after.EncodeRequestID != nil || after.EncodeRunID != nil {
				t.Fatalf("unsettled clip: %+v", after)
			}
			if after.Status != "ready" || after.FailureReason != nil {
				t.Fatalf("status = %s, reason = %v", after.Status, deref(after.FailureReason))
			}

			encodes, waveforms, other := ffmpegKinds(log.runs(t, "ffmpeg"))
			probes := len(log.runs(t, "ffprobe"))
			t.Logf("%s: ffmpeg encodes=%d waveforms=%d other=%d, ffprobe=%d", tc.want, encodes, waveforms, other, probes)

			afterSnap := f.repairSnapshot(id)
			untouched := func() {
				t.Helper()
				if afterSnap.row != before.row {
					t.Errorf("clip columns changed:\nbefore %s\nafter  %s", before.row, afterSnap.row)
				}
				if afterSnap.renditions != before.renditions {
					t.Errorf("renditions changed:\nbefore %s\nafter  %s", before.renditions, afterSnap.renditions)
				}
				for key, hash := range before.files {
					if afterSnap.files[key] != hash {
						t.Errorf("%s changed", key)
					}
				}
				if afterSnap.intents != before.intents {
					t.Errorf("deletion ledger changed for kept media:\nbefore %s\nafter  %s", before.intents, afterSnap.intents)
				}
				// Whatever the ledger holds, the deletion worker must keep
				// every file the row still references.
				testutil.Exec(t, f.pool, `update storage_deletion set next_attempt_at = now()`)
				f.drainDeletions()
				for key, hash := range before.files {
					path, err := f.storage.Clips.LocalPath(key)
					testutil.NoError(t, err)
					if _, err := os.Stat(path); err != nil {
						t.Errorf("%s deleted: %v", key, err)
					} else if fileHash(t, path) != hash {
						t.Errorf("%s changed after deletions", key)
					}
				}
			}

			switch tc.want {
			case noClaim, actionSkip, actionQuarantine:
				untouched()
				if encodes+waveforms+other+probes != 0 {
					t.Errorf("skip ran tools")
				}
				if deref(after.ThumbKey) != deref(mutated.ThumbKey) {
					t.Errorf("thumbnail changed")
				}
			case actionThumbnail:
				untouched()
				if encodes != 0 || waveforms != 0 || other == 0 {
					t.Errorf("thumbnail run: encodes=%d waveforms=%d other=%d", encodes, waveforms, other)
				}
				wantProbes := 1 // poster extraction checks the transfer function once per clip
				if tc.probeDuration {
					wantProbes++
				}
				if probes != wantProbes {
					t.Errorf("ffprobe runs = %d, want %d", probes, wantProbes)
				}
				if after.ThumbKey == nil || after.ThumbBlurHash == nil || !f.exists(f.storage.Thumbnails, *after.ThumbKey) {
					t.Errorf("no new thumbnail: %v", deref(after.ThumbKey))
				}
				if after.EncodeGeneration != 1 {
					t.Errorf("generation = %d", after.EncodeGeneration)
				}
			case actionFull:
				if encodes != 2 {
					t.Errorf("full run encoded %d renditions, want 2", encodes)
				}
				if slices.Equal(after.RenditionKeys, base.RenditionKeys) || len(after.Renditions) != 2 {
					t.Errorf("ladder not replaced: %v", after.RenditionKeys)
				}
				if deref(after.SourceKey) != deref(base.SourceKey) || after.ThumbKey == nil {
					t.Errorf("source %v thumb %v", deref(after.SourceKey), deref(after.ThumbKey))
				}
				if deref(after.EncodeFingerprint) != deref(base.EncodeFingerprint) {
					t.Errorf("fingerprint = %v", deref(after.EncodeFingerprint))
				}
			}
		})
	}
}
