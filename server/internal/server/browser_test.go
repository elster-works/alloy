//go:build browser

package server_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

// TestBrowser runs the production web build against the same isolated
// application, database and media workers as TestEndToEnd.
func TestBrowser(t *testing.T) {
	// An explicit browser run should fail if the Go fixtures would skip.
	if os.Getenv("DATABASE_URL") == "" && os.Getenv("FUNKBILD_TEST_DATABASE_URL") == "" {
		t.Fatal("browser tests require PostgreSQL (run inside nix develop)")
	}
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Fatal(err)
		}
	}
	web, err := filepath.Abs("../../../web")
	testutil.NoError(t, err)
	x := newE2E(t, map[string]string{"WEB_DIST_DIR": filepath.Join(web, "dist")})
	owner := x.setupAdmin(t, "alice")
	seedLibrary(t, x, owner)

	cmd := exec.CommandContext(t.Context(), "pnpm", "exec", "playwright", "test", "--config=e2e/playwright.config.ts")
	cmd.Dir = web
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(),
		"FUNKBILD_E2E_URL="+x.base.BaseURL,
		"FUNKBILD_E2E_SESSION="+sessionCookieOf(t, owner.c).Value,
		"FUNKBILD_E2E_INPUTS="+inputs(t),
	)
	testutil.NoError(t, cmd.Run())
}

// The matching screenshots straddle an entire page of private uploads.
// Reuse the processed image for the intervening read-only cards.
func seedLibrary(t *testing.T, x *e2e, owner *account) {
	t.Helper()
	gameID, _ := createGame(t, owner.c, "Avalanche")
	shot := readInput(t, "shot.png")
	upload := func(title, game string) string {
		t.Helper()
		meta := map[string]any{"title": title}
		if game != "" {
			meta["gameId"] = game
		}
		clip := uploadClip(t, owner.c, shot, "image/png", meta)
		waitSettled(t, owner.c, clip.ID)
		return clip.ID
	}
	first := upload("Opening round", gameID)
	upload("Overtime", "")
	upload("Victory screen", gameID)

	_, err := x.app.DB.Exec(t.Context(), `
		with first as (
			update clip set published_at = now() - interval '1 day' where id = $1
			returning author_id, game_id, media_kind, source_key, source_content_type, thumb_key, width, height
		)
		insert into clip (author_id, title, game_id, privacy, status, media_kind,
			published_at, source_key, source_content_type, thumb_key, width, height)
		select author_id, 'Practice ' || n, game_id, 'private', 'ready', media_kind,
			now() - n * interval '1 minute', source_key, source_content_type, thumb_key, width, height
		from first cross join generate_series(1, 100) n`, first)
	testutil.NoError(t, err)
}
