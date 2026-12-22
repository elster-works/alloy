package discoveryapi

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/games/gamestest"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/ml"
	"github.com/elster-works/funkbild/server/internal/profiles"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

type fixture struct {
	testutil.Site
	config *config.Store
	sgdb   *gamestest.SteamGridDB
}

// setup builds the discovery routes on a fresh database. gated turns the
// instance's "require sign-in to browse" setting on.
func setup(t *testing.T, gated bool) *fixture {
	t.Helper()
	return setupWith(t, gated, "", 5*time.Second)
}

// setupWith is setup with FUNKBILD_ML_URL pointing at a game classifier ("" for
// none) that gets timeout to answer a classification.
func setupWith(t *testing.T, gated bool, classifierURL string, timeout time.Duration) *fixture {
	t.Helper()
	ctx := context.Background()
	pool := testutil.DB(t)
	vars := map[string]string{"FUNKBILD_REQUIRE_AUTH_TO_BROWSE": strconv.FormatBool(gated), "FUNKBILD_ML_URL": classifierURL}
	cfg, err := config.Load(ctx, pool, testutil.Env(t, pool.Config().ConnString(), vars), logx.Discard())
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.RequireAuthToBrowse() != gated {
		t.Fatalf("RequireAuthToBrowse = %v, want %v", cfg.RequireAuthToBrowse(), gated)
	}
	sessions := testutil.Sessions(pool)
	fake := gamestest.NewSteamGridDB(t)
	gameService := games.New(games.Options{
		Pool:        pool,
		SteamGridDB: games.NewClient(games.ClientOptions{APIKey: "test-key", BaseURL: fake.URL + "/api/v2"}),
		Logger:      logx.Discard(),
	})
	t.Cleanup(gameService.Close)
	router := httpx.NewRouter("/api/v1")
	API{
		Config:     cfg,
		Sessions:   sessions,
		Games:      gameService,
		Profiles:   profiles.New(pool, gameService, logx.Discard()),
		Classifier: ml.NewClient(ml.Options{PredictTimeout: timeout}),
	}.Register(router)
	return &fixture{Site: testutil.ServeSite(t, pool, sessions.Attach(router)), config: cfg, sgdb: fake}
}

// world is the seeded data most tests share.
type world struct {
	alice, bob, carol, dave, admin auth.User
	alpha, beta, gamma             string // game ids
	// alice's clips
	a1, a2, aPrivate, aPending, aImage, aNoGame string
	// bob's clips
	b1, bUnlisted string
}

type clipSpec struct {
	author      string
	title       string
	description *string
	privacy     string
	status      string
	media       string
	gameID      *string
	game        *string
	views       int
	published   *time.Time
	tags        []string
	mentions    []string
}

func insertClip(t *testing.T, pool *pgxpool.Pool, c clipSpec) string {
	t.Helper()
	if c.privacy == "" {
		c.privacy = "public"
	}
	if c.status == "" {
		c.status = "ready"
	}
	if c.media == "" {
		c.media = "video"
	}
	var duration *int32
	if c.media == "video" {
		duration = new(int32(30000))
	}
	var gameKey *string
	if c.gameID != nil && c.game != nil {
		gameKey = games.NameKey(c.game)
	}
	id := testutil.Value[string](t, pool, `
		insert into clip (author_id, title, description, privacy, status, media_kind, game_id, game, game_key,
			view_count, published_at, created_at, source_key, source_content_type, duration_ms)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, now() - interval '1 day',
			'clips/' || gen_random_uuid() || '/source', 'video/mp4', $12)
		returning id`,
		c.author, c.title, c.description, c.privacy, c.status, c.media, c.gameID, c.game, gameKey,
		c.views, c.published, duration)
	for _, tag := range c.tags {
		testutil.Exec(t, pool, `insert into clip_tag (clip_id, tag) values ($1, $2)`, id, tag)
	}
	for _, user := range c.mentions {
		testutil.Exec(t, pool, `insert into clip_mention (clip_id, mentioned_user_id) values ($1, $2)`, id, user)
	}
	return id
}

func insertGame(t *testing.T, pool *pgxpool.Pool, steamgriddbID *int32, source, name, slug string) string {
	t.Helper()
	return testutil.Value[string](t, pool, `
		insert into game (steamgriddb_id, source, name, name_key, slug, icon_url, refresh_after)
		values ($1, $2, $3, $4, $5, 'https://cdn.example/' || $5 || '.png', now() + interval '7 days')
		returning id`, steamgriddbID, source, name, *games.NameKey(&name), slug)
}

func ago(d time.Duration) *time.Time {
	at := time.Now().Add(-d).UTC().Truncate(time.Millisecond)
	return &at
}

func seed(t *testing.T, pool *pgxpool.Pool) *world {
	t.Helper()
	w := &world{
		alice: testutil.CreateUser(t, pool, testutil.UserOptions{Username: "alice", DisplayName: "Alice"}),
		bob:   testutil.CreateUser(t, pool, testutil.UserOptions{Username: "bob"}),
		carol: testutil.CreateUser(t, pool, testutil.UserOptions{Username: "carol"}),
		dave:  testutil.CreateUser(t, pool, testutil.UserOptions{Username: "dave", Status: "disabled"}),
		admin: testutil.CreateUser(t, pool, testutil.UserOptions{Username: "root", Role: "admin"}),
	}
	w.alpha = insertGame(t, pool, new(int32(101)), "steamgriddb", "Alpha Strike", "alpha-strike")
	w.beta = insertGame(t, pool, new(int32(102)), "steamgriddb", "Beta Quest", "beta-quest")
	w.gamma = insertGame(t, pool, nil, "custom", "Gamma", "gamma")

	w.a1 = insertClip(t, pool, clipSpec{author: w.alice.ID, title: "Ace clutch", gameID: &w.alpha, game: new("Alpha Strike"),
		views: 10, published: ago(time.Hour), tags: []string{"ace", "clutch"}})
	w.a2 = insertClip(t, pool, clipSpec{author: w.alice.ID, title: "Long shot", gameID: &w.beta, game: new("Beta Quest"),
		views: 50, published: ago(2 * time.Hour), tags: []string{"ace"}})
	w.aPrivate = insertClip(t, pool, clipSpec{author: w.alice.ID, title: "Secret", privacy: "private", gameID: &w.alpha,
		published: ago(90 * time.Minute)})
	w.aPending = insertClip(t, pool, clipSpec{author: w.alice.ID, title: "Uploading", status: "pending"})
	w.aImage = insertClip(t, pool, clipSpec{author: w.alice.ID, title: "Screenshot", media: "image", gameID: &w.alpha,
		published: ago(4 * time.Hour)})
	w.aNoGame = insertClip(t, pool, clipSpec{author: w.alice.ID, title: "Wild", description: new("an ace moment"),
		game: new("Mystery Game"), published: ago(3 * time.Hour), tags: []string{"ace"}})
	w.b1 = insertClip(t, pool, clipSpec{author: w.bob.ID, title: "Bob plays", gameID: &w.alpha, views: 5,
		published: ago(30 * time.Minute), mentions: []string{w.alice.ID}})
	w.bUnlisted = insertClip(t, pool, clipSpec{author: w.bob.ID, title: "Bob unlisted", privacy: "unlisted", gameID: &w.alpha,
		published: ago(20 * time.Minute), mentions: []string{w.alice.ID}})
	insertClip(t, pool, clipSpec{author: w.dave.ID, title: "Ace from dave", gameID: &w.alpha, views: 1000,
		published: ago(10 * time.Minute), tags: []string{"ace"}})
	return w
}

func nextCursor(t *testing.T, res *testutil.Response) string {
	t.Helper()
	return testutil.ReadJSON[struct{ NextCursor string }](t, res).NextCursor
}

func equalIDs(t *testing.T, label string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: ids = %v, want %v", label, got, want)
	}
}
