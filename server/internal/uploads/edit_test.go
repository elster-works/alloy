package uploads

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/media/mediatest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// A poster is grabbed before the clip is locked. A trim that ran meanwhile
// may have cut its frame.
func TestPosterOfAnEarlierCutIsRefused(t *testing.T) {
	pool := testutil.DB(t)
	testutil.FFmpegTools(t)
	cfg, st, tools := mediatest.Setup(t, pool, nil)
	s := New(Options{Pool: pool, Storage: st, Config: cfg, Tools: tools, Hub: clips.NewHub(pool, logx.Discard()), Media: &stopMedia{}, Logger: logx.Discard()})
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	jpeg := filepath.Join(t.TempDir(), "poster.jpg")
	testutil.NoError(t, os.WriteFile(jpeg, mediatest.JPEG(t, 64, 36), 0o644))
	rule := clips.MutationRule{Statuses: []string{clips.StatusReady}}

	for name, change := range map[string]string{
		"unchanged":      `update clip set title = 'new' where id = $1`,
		"new cut":        `update clip set cut_key = 'aa/bb/cut-2.mp4' where id = $1`,
		"trim removed":   `update clip set cut_key = null, trim_start_ms = null, trim_end_ms = null where id = $1`,
		"other start":    `update clip set trim_start_ms = 0 where id = $1`,
		"other end":      `update clip set trim_end_ms = 1400 where id = $1`,
		"encode running": `update clip set encode_run_id = gen_random_uuid() where id = $1`,
	} {
		t.Run(name, func(t *testing.T) {
			id := testutil.Value[string](t, pool, `
				insert into clip (author_id, title, status, source_key, cut_key, trim_start_ms, trim_end_ms, thumb_key, thumb_time_ms)
				values ($1, 'c', 'ready', 'aa/bb/source.mp4', 'aa/bb/cut-1.mp4', 500, 1500, 'aa/bb/old.jpg', 600) returning id`, author.ID)
			row, err := clips.LoadMutable(t.Context(), pool, id, &author, rule)
			testutil.NoError(t, err)
			testutil.Exec(t, pool, change, id)
			// A grab that failed because its cut was retired is no error.
			if replaced, err := s.cutReplaced(t.Context(), row); err != nil || replaced != (name == "new cut" || name == "trim removed") {
				t.Fatalf("cut replaced = %v, %v", replaced, err)
			}
			_, err = s.publishEdit(t.Context(), row, mediaEdit{jpegPath: jpeg, blurHash: "x", timeMs: 1480})
			timeMs := testutil.Value[int](t, pool, `select thumb_time_ms from clip where id = $1`, id)
			if name == "unchanged" {
				if err != nil || timeMs != 1480 {
					t.Fatalf("poster of the current cut: %v, stored %d", err, timeMs)
				}
				return
			}
			if apiErr, ok := httpx.AsError(err); !ok || apiErr.Code != "clip_busy" {
				t.Fatalf("error = %v", err)
			}
			orphans := testutil.Value[int](t, pool, `select count(*) from storage_deletion where storage_key like $1`, storage.ClipAssetDir(id)+"/%")
			if timeMs != 600 || orphans == 0 {
				t.Fatalf("clip keeps time %d, %d deletions queued", timeMs, orphans)
			}
		})
	}
}
