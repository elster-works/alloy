package games

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/blurhash"
	"github.com/elster-works/funkbild/server/internal/games/gamestest"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// testClock is a settable clock shared by the service and its client.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type testEnv struct {
	pool      *pgxpool.Pool
	fake      *gamestest.SteamGridDB
	clock     *testClock
	svc       *Service
	hashCalls atomic.Int32
	wakeups   atomic.Int32
}

var testBlurHash = func() string {
	rgba := make([]byte, 4*4*4)
	for i := range rgba {
		rgba[i] = byte(i * 7)
	}
	return blurhash.Encode(rgba, 4, 4, 4, 3)
}()

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	env := &testEnv{
		pool:  testutil.DB(t),
		fake:  gamestest.NewSteamGridDB(t),
		clock: &testClock{now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)},
	}
	env.svc = New(Options{
		Pool:        env.pool,
		SteamGridDB: fakeClient(env.fake, ClientOptions{Now: env.clock.Now}),
		BlurHash: func(ctx context.Context, imageURL string) (string, error) {
			env.hashCalls.Add(1)
			return testBlurHash, nil
		},
		Logger: logx.Discard(),
		Now:    env.clock.Now,
	})
	env.svc.wakeDeletions = func() { env.wakeups.Add(1) }
	t.Cleanup(env.svc.Close)
	return env
}

// sgdbGame scripts SteamGridDB's answers for one game: its detail and one
// asset per role (an empty URL means the role lists nothing).
func (e *testEnv) sgdbGame(id int32, name string, assetURLs map[string]string) {
	e.fake.Data(fmt.Sprintf("/games/id/%d", id), fmt.Sprintf(`{"id":%d,"name":%q,"release_date":1600000000}`, id, name))
	for _, role := range AssetRoles {
		path, _ := assetListing(role)
		listing := fmt.Sprintf("/%s/game/%d", path, id)
		if u := assetURLs[role]; u != "" {
			e.fake.Data(listing, fmt.Sprintf(`[{"id":1,"url":%q}]`, u))
		} else {
			e.fake.Data(listing, `[]`)
		}
	}
}

func gameCount(t *testing.T, pool *pgxpool.Pool, where string, args ...any) int {
	t.Helper()
	return testutil.Value[int](t, pool, `select count(*) from game where `+where, args...)
}

// pauseRequests lets a test wait for each handler to arrive and always
// releases them before the test server shuts down.
func pauseRequests(t *testing.T) (pause, wait, release func()) {
	started, done := make(chan struct{}), make(chan struct{})
	release = sync.OnceFunc(func() { close(done) })
	t.Cleanup(release)
	pause = func() {
		select {
		case started <- struct{}{}:
			<-done
		case <-done:
		}
	}
	wait = func() {
		t.Helper()
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("request did not arrive")
		}
	}
	return
}

func TestGetBySteamGridDBIDCreatesExactlyOneRow(t *testing.T) {
	env := newTestEnv(t)
	env.sgdbGame(100, "Celeste", map[string]string{
		RoleHero: "https://cdn2.steamgriddb.com/hero/celeste.png",
		RoleGrid: "https://cdn2.steamgriddb.com/grid/celeste.png",
		RoleIcon: "https://cdn2.steamgriddb.com/icon/celeste.png",
	})
	// Start the callers together, then let the first upstream request finish.
	pause, wait, release := pauseRequests(t)
	env.fake.Handle("/games/id/100", func(w http.ResponseWriter, r *http.Request) {
		pause()
		fmt.Fprint(w, `{"success":true,"data":{"id":100,"name":"Celeste","release_date":1516752000}}`)
	})

	const callers = 16
	var wg sync.WaitGroup
	refs := make([]*Ref, callers)
	errs := make([]error, callers)
	for i := range callers {
		wg.Go(func() { refs[i], errs[i] = env.svc.GetBySteamGridDBID(context.Background(), 100) })
	}
	wait()
	release()
	wg.Wait()

	for i := range callers {
		if errs[i] != nil || refs[i] == nil {
			t.Fatalf("caller %d: %v, %v", i, refs[i], errs[i])
		}
		if refs[i].ID != refs[0].ID {
			t.Fatalf("callers got different rows: %s vs %s", refs[i].ID, refs[0].ID)
		}
	}
	// A caller can miss the row, then reach the shared load only after
	// it finished. The second lookup must not fetch or hash the art again.
	late, err := env.svc.insertFromSteamGridDB(t.Context(), 100)
	if err != nil || late == nil || late.ID != refs[0].ID {
		t.Fatalf("late load: %+v, %v", late, err)
	}
	if n := gameCount(t, env.pool, `steamgriddb_id = 100`); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
	if n := env.fake.Count("/games/id/100"); n != 1 {
		t.Fatalf("detail requests = %d, want 1", n)
	}

	ref := refs[0]
	if ref.Name != "Celeste" || ref.Slug != "celeste" || ref.Source != SourceSteamGridDB ||
		ref.SteamGridDBID == nil || *ref.SteamGridDBID != 100 ||
		ref.ReleaseDate == nil || time.Time(*ref.ReleaseDate).Unix() != 1516752000 ||
		ref.HeroURL == nil || ref.GridURL == nil || ref.LogoURL != nil || ref.IconURL == nil ||
		ref.HeroBlurHash == nil || *ref.HeroBlurHash != testBlurHash || ref.GridBlurHash == nil {
		t.Fatalf("ref = %+v", ref)
	}
	if env.hashCalls.Load() != 2 {
		t.Fatalf("blurhash calls = %d, want 2 (hero and grid)", env.hashCalls.Load())
	}
	var refreshAfter time.Time
	var failures int
	testutil.NoError(t, env.pool.QueryRow(context.Background(), `select refresh_after, refresh_failures from game where id = $1`, ref.ID).
		Scan(&refreshAfter, &failures))
	if !refreshAfter.Equal(env.clock.Now().Add(7*24*time.Hour)) || failures != 0 {
		t.Fatalf("refresh_after = %v, failures = %d", refreshAfter, failures)
	}

	// The existing row answers later calls without an upstream call.
	again, err := env.svc.GetBySteamGridDBID(context.Background(), 100)
	if err != nil || again == nil || again.ID != ref.ID || env.fake.Count("/games/id/100") != 1 {
		t.Fatalf("second call = %v, %v", again, err)
	}
}

func TestGetBySteamGridDBIDEdgeCases(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// Unknown to SteamGridDB: nil, and nothing inserted.
	ref, err := env.svc.GetBySteamGridDBID(ctx, 404)
	if err != nil || ref != nil {
		t.Fatalf("unknown id = %v, %v", ref, err)
	}

	// Upstream outage surfaces as an UpstreamError.
	env.fake.Handle("/games/id/500", statusHandler(http.StatusServiceUnavailable))
	_, err = env.svc.GetBySteamGridDBID(ctx, 500)
	var upstream *UpstreamError
	if !errors.As(err, &upstream) || !upstream.Unavailable {
		t.Fatalf("outage err = %v", err)
	}

	// A custom game holds the slug: the new row takes the first variant.
	testutil.Exec(t, env.pool, `insert into game (source, name, name_key, slug) values ('custom', 'Hades', 'hades', 'hades')`)
	env.sgdbGame(7, "Hades", nil)
	ref, err = env.svc.GetBySteamGridDBID(ctx, 7)
	if err != nil || ref.Slug != "hades-variant" {
		t.Fatalf("collision = %v, %v", ref, err)
	}

	// A lost insert race returns the winner's row.
	env.sgdbGame(8, "Hollow Knight", nil)
	testutil.Exec(t, env.pool, `insert into game (steamgriddb_id, source, name, name_key, slug) values (8, 'custom', 'HK (admin)', 'hk admin', 'hk-admin')`)
	ref, err = env.svc.insertFromSteamGridDB(ctx, 8)
	if err != nil || ref == nil || ref.Name != "HK (admin)" {
		t.Fatalf("lost race = %v, %v", ref, err)
	}

	// SteamGridDB artwork from another origin is stored but never fetched
	// for a BlurHash.
	env.sgdbGame(9, "Tunic", map[string]string{RoleHero: "https://evil.example/hero.png"})
	before := env.hashCalls.Load()
	ref, err = env.svc.GetBySteamGridDBID(ctx, 9)
	if err != nil || ref.HeroURL == nil || ref.HeroBlurHash != nil || env.hashCalls.Load() != before {
		t.Fatalf("foreign hero = %+v, %v", ref, err)
	}
}

type refreshState struct {
	name         string
	slug         string
	iconURL      *string
	refreshAfter time.Time
	failures     int
}

func readRefreshState(t *testing.T, pool *pgxpool.Pool, id string) refreshState {
	t.Helper()
	var s refreshState
	err := pool.QueryRow(context.Background(),
		`select name, slug, icon_url, refresh_after, refresh_failures from game where id = $1`, id).
		Scan(&s.name, &s.slug, &s.iconURL, &s.refreshAfter, &s.failures)
	if err != nil {
		t.Fatalf("read game: %v", err)
	}
	return s
}

func TestRefreshPolicy(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	icon := "https://cdn2.steamgriddb.com/icon/v1.png"
	env.sgdbGame(200, "Celeste", map[string]string{RoleIcon: icon})
	ref, err := env.svc.GetBySteamGridDBID(ctx, 200)
	testutil.NoError(t, err)
	created := env.clock.Now()
	env.sgdbGame(200, "Celeste Deluxe", map[string]string{RoleIcon: "https://cdn2.steamgriddb.com/icon/v2.png"})
	read := func() {
		t.Helper()
		if _, err := env.svc.GetByID(ctx, ref.ID); err != nil {
			t.Fatal(err)
		}
		env.svc.refreshWG.Wait()
	}

	// Not due yet: nothing happens.
	env.clock.Advance(7*24*time.Hour - time.Second)
	read()
	if s := readRefreshState(t, env.pool, ref.ID); s.name != "Celeste" {
		t.Fatalf("refreshed early: %+v", s)
	}

	// Due: the read returns the stored row and refreshes in the background.
	env.clock.Advance(time.Second)
	got, err := env.svc.GetByID(ctx, ref.ID)
	if err != nil || got.Name != "Celeste" {
		t.Fatalf("due read = %v, %v", got, err)
	}
	env.svc.refreshWG.Wait()
	s := readRefreshState(t, env.pool, ref.ID)
	if s.name != "Celeste Deluxe" || s.slug != "celeste-deluxe" || s.iconURL == nil ||
		*s.iconURL != "https://cdn2.steamgriddb.com/icon/v2.png" || s.failures != 0 ||
		!s.refreshAfter.Equal(created.Add(14*24*time.Hour)) {
		t.Fatalf("after refresh: %+v", s)
	}

	// An upstream failure backs off from one hour, doubling.
	env.fake.Handle("/games/id/200", statusHandler(http.StatusInternalServerError))
	env.clock.Advance(7 * 24 * time.Hour)
	read()
	s = readRefreshState(t, env.pool, ref.ID)
	if s.failures != 1 || !s.refreshAfter.Equal(env.clock.Now().Add(time.Hour)) || s.name != "Celeste Deluxe" {
		t.Fatalf("after first failure: %+v", s)
	}
	env.clock.Advance(59 * time.Minute)
	requests := env.fake.Count("/games/id/200")
	read()
	if env.fake.Count("/games/id/200") != requests {
		t.Fatalf("retried before the backoff elapsed")
	}
	env.clock.Advance(time.Minute)
	read()
	s = readRefreshState(t, env.pool, ref.ID)
	if s.failures != 2 || !s.refreshAfter.Equal(env.clock.Now().Add(2*time.Hour)) {
		t.Fatalf("after second failure: %+v", s)
	}

	// A game SteamGridDB stopped listing counts as a failure too.
	env.fake.Handle("/games/id/200", statusHandler(http.StatusNotFound))
	env.clock.Advance(2 * time.Hour)
	read()
	if s = readRefreshState(t, env.pool, ref.ID); s.failures != 3 || !s.refreshAfter.Equal(env.clock.Now().Add(4*time.Hour)) {
		t.Fatalf("after vanished game: %+v", s)
	}

	// A failed artwork listing keeps the stored artwork and counts as a
	// failure, but the rest of the snapshot is written.
	env.sgdbGame(200, "Celeste DX", nil)
	env.fake.Handle("/icons/game/200", statusHandler(http.StatusInternalServerError))
	env.clock.Advance(4 * time.Hour)
	read()
	s = readRefreshState(t, env.pool, ref.ID)
	if s.name != "Celeste DX" || s.iconURL == nil || *s.iconURL != "https://cdn2.steamgriddb.com/icon/v2.png" ||
		s.failures != 4 || !s.refreshAfter.Equal(env.clock.Now().Add(8*time.Hour)) {
		t.Fatalf("after artwork failure: %+v", s)
	}

	// A clean refresh resets the count.
	env.sgdbGame(200, "Celeste DX", nil)
	env.clock.Advance(8 * time.Hour)
	read()
	if s = readRefreshState(t, env.pool, ref.ID); s.failures != 0 || s.iconURL != nil ||
		!s.refreshAfter.Equal(env.clock.Now().Add(7*24*time.Hour)) {
		t.Fatalf("after recovery: %+v", s)
	}
}

// Names from SteamGridDB hold what Postgres text cannot, and a snapshot that
// cannot be stored for another reason backs off like one that cannot be read.
func TestUnstorableSnapshot(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	env.sgdbGame(300, "Celeste", nil)
	env.fake.Data("/games/id/300", `{"id":300,"name":"Cel\u0000este\ud800","release_date":1600000000}`)
	ref, err := env.svc.GetBySteamGridDBID(ctx, 300)
	if err != nil || ref.Name != "Celeste\uFFFD" {
		t.Fatalf("game with NUL in its name: %+v, %v", ref, err)
	}

	env.sgdbGame(300, "Celeste Deluxe", nil)
	testutil.Exec(t, env.pool, `alter table game add constraint refuse check (name <> 'Celeste Deluxe')`)
	env.clock.Advance(refreshInterval)
	for range 3 {
		if _, err := env.svc.GetByID(ctx, ref.ID); err != nil {
			t.Fatal(err)
		}
		env.svc.refreshWG.Wait()
	}
	s := readRefreshState(t, env.pool, ref.ID)
	if s.failures != 1 || !s.refreshAfter.Equal(env.clock.Now().Add(time.Hour)) {
		t.Fatalf("after a snapshot that cannot be stored: %+v", s)
	}
}

func TestRefreshBackoff(t *testing.T) {
	tests := map[int32]time.Duration{
		0: time.Hour, 1: time.Hour, 2: 2 * time.Hour, 3: 4 * time.Hour, 8: 128 * time.Hour,
		9: 7 * 24 * time.Hour, 40: 7 * 24 * time.Hour,
	}
	for failures, want := range tests {
		if got := refreshBackoff(failures); got != want {
			t.Errorf("refreshBackoff(%d) = %v, want %v", failures, got, want)
		}
	}
}

func TestCustomGamesNeverRefresh(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.sgdbGame(300, "Upstream Name", nil)
	id := testutil.Value[string](t, env.pool,
		`insert into game (steamgriddb_id, source, name, name_key, slug, refresh_after)
		 values (300, 'custom', 'Admin Name', 'admin name', 'admin-name', $1) returning id`,
		env.clock.Now().Add(-time.Hour))

	author := testutil.CreateUser(t, env.pool, testutil.UserOptions{Username: "uploader"})
	insertClip(t, env.pool, clipSpec{author: author.ID, game: id})
	for _, read := range []func() error{
		func() error { _, err := env.svc.GetByID(ctx, id); return err },
		func() error { _, err := env.svc.GetBySlug(ctx, "admin-name"); return err },
		func() error { _, err := env.svc.GetBySteamGridDBID(ctx, 300); return err },
		func() error { _, err := env.svc.ListedBySteamGridDBIDs(ctx, []int32{300}); return err },
		func() error { _, err := env.svc.GameDetail(ctx, "admin-name", MediaVideo); return err },
	} {
		testutil.NoError(t, read())
	}
	env.svc.refreshWG.Wait()
	if n := env.fake.Count("/games/id/300"); n != 0 {
		t.Fatalf("custom game refreshed (%d requests)", n)
	}

	// A refresh that started before an admin edit does not overwrite it.
	testutil.Exec(t, env.pool, `update game set source = 'steamgriddb' where id = $1`, id)
	pause, wait, release := pauseRequests(t)
	env.fake.Handle("/games/id/300", func(w http.ResponseWriter, r *http.Request) {
		pause()
		fmt.Fprint(w, `{"success":true,"data":{"id":300,"name":"Upstream Name"}}`)
	})
	if _, err := env.svc.GetByID(ctx, id); err != nil {
		t.Fatal(err)
	}
	wait()
	testutil.Exec(t, env.pool, `update game set source = 'custom' where id = $1`, id)
	release()
	env.svc.refreshWG.Wait()
	if s := readRefreshState(t, env.pool, id); s.name != "Admin Name" {
		t.Fatalf("refresh overwrote an admin edit: %+v", s)
	}
}

func TestBackgroundRefreshCap(t *testing.T) {
	env := newTestEnv(t)
	// A wider client window than the cap, so the cap is what limits.
	env.svc.sgdb = fakeClient(env.fake, ClientOptions{Now: env.clock.Now, MaxConcurrent: 16})
	ctx := context.Background()
	pause, wait, release := pauseRequests(t)
	author := testutil.CreateUser(t, env.pool, testutil.UserOptions{Username: "uploader"})
	var ids []int32
	for i := range 6 {
		sgdbID := int32(400 + i)
		env.sgdbGame(sgdbID, fmt.Sprintf("Game %d", i), nil)
		env.fake.Handle(fmt.Sprintf("/games/id/%d", sgdbID), func(w http.ResponseWriter, r *http.Request) {
			pause()
			fmt.Fprintf(w, `{"success":true,"data":{"id":%d,"name":"Fresh %d"}}`, sgdbID, i)
		})
		id := testutil.Value[string](t, env.pool,
			`insert into game (steamgriddb_id, name, name_key, slug, refresh_after) values ($1, $2, $3, $4, $5) returning id`,
			sgdbID, fmt.Sprintf("Game %d", i), fmt.Sprintf("game %d", i), fmt.Sprintf("game-%d", i), env.clock.Now().Add(-time.Minute))
		insertClip(t, env.pool, clipSpec{author: author.ID, game: id})
		ids = append(ids, sgdbID)
	}
	refs, err := env.svc.ListedBySteamGridDBIDs(ctx, ids)
	if err != nil || len(refs) != 6 {
		t.Fatalf("got %d listed games, want 6: %v", len(refs), err)
	}
	total := func() int {
		n := 0
		for i := range 6 {
			n += env.fake.Count(fmt.Sprintf("/games/id/%d", 400+i))
		}
		return n
	}
	for range maxBackgroundRefreshes {
		wait()
	}
	// Reading again while they run starts nothing new.
	if _, err := env.svc.ListedBySteamGridDBIDs(ctx, ids); err != nil {
		t.Fatal(err)
	}
	release()
	env.svc.refreshWG.Wait()
	if total() != maxBackgroundRefreshes {
		t.Fatalf("refreshes = %d, want %d", total(), maxBackgroundRefreshes)
	}
	if n := gameCount(t, env.pool, `name like 'Fresh %'`); n != maxBackgroundRefreshes {
		t.Fatalf("refreshed rows = %d", n)
	}
	// The skipped games are still due and refresh on a later read.
	if _, err := env.svc.ListedBySteamGridDBIDs(ctx, ids); err != nil {
		t.Fatal(err)
	}
	env.svc.refreshWG.Wait()
	if n := gameCount(t, env.pool, `name like 'Fresh %'`); n != 6 {
		t.Fatalf("refreshed rows after second read = %d", n)
	}
}

func TestResolveSlugAndLookups(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	for _, slug := range []string{UncategorisedSlug, UncategorisedID} {
		ref, err := env.svc.ResolveSlug(ctx, slug)
		if err != nil || ref.ID != UncategorisedID || ref.Name != "Uncategorised" || ref.Source != SourceCustom {
			t.Fatalf("ResolveSlug(%s) = %+v, %v", slug, ref, err)
		}
	}
	if ref, err := env.svc.ResolveSlug(ctx, "nope"); err != nil || ref != nil {
		t.Fatalf("unknown slug = %v, %v", ref, err)
	}
	if ref, err := env.svc.GetByID(ctx, "not-a-uuid"); err != nil || ref != nil {
		t.Fatalf("bad id = %v, %v", ref, err)
	}
	// A local row without public video should never appear among the hits.
	insertGame(t, env.pool, "No clips", "no-clips", new(int32(188)))
	if hits, err := env.svc.ListedBySteamGridDBIDs(ctx, []int32{188, 999}); err != nil || len(hits) != 0 {
		t.Fatalf("unlisted games = %v, %v", hits, err)
	}
}
