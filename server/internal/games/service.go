package games

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
)

const (
	// SteamGridDB rows are re-read from upstream once a week.
	refreshInterval = 7 * 24 * time.Hour
	// Failed refreshes back off exponentially from one hour to the regular
	// interval, so a game SteamGridDB no longer knows costs one round-trip a
	// week instead of one per read. A snapshot with a failed asset listing
	// counts as a failure too: missing artwork is retried within the hour, but
	// an endpoint that keeps failing is not retried hourly forever.
	refreshFailureBackoff    = time.Hour
	refreshFailureBackoffMax = refreshInterval
	// Background refreshes beyond this many are skipped, not queued: a search
	// listing many stale games must not start a refresh for each. A skipped
	// game is still due and refreshes on a later read.
	maxBackgroundRefreshes = 4
)

// Sources of a game's metadata.
const (
	SourceSteamGridDB = "steamgriddb"
	SourceCustom      = "custom"
)

// BlurHashFunc computes the BlurHash of a remote image. The media package
// provides it (download, then an ffmpeg-decoded sample).
type BlurHashFunc func(ctx context.Context, imageURL string) (string, error)

// Options are the dependencies of a Service.
type Options struct {
	Pool        *pgxpool.Pool
	SteamGridDB *Client
	// BlurHash computes hero and grid placeholders for SteamGridDB artwork
	// and admin-supplied artwork URLs. Nil stores no placeholder.
	BlurHash BlurHashFunc
	// Deletions queues storage deletions for replaced or removed uploaded
	// artwork. Required by the admin mutations (Update, Delete, RemoveAsset,
	// SetUploadedAsset); the read paths never use it.
	Deletions DeletionQueue
	Logger    *slog.Logger
	// Now is the clock for refresh deadlines and updated_at stamps.
	Now func() time.Time
}

// Service is the game catalogue. Create one per process with New and stop it
// with Close, which waits for background refreshes and lazy loads.
type Service struct {
	pool      *pgxpool.Pool
	sgdb      *Client
	blurHash  BlurHashFunc
	deletions DeletionQueue
	log       *slog.Logger
	now       func() time.Time

	// Concurrent first uses of one SteamGridDB id share one upstream load
	// and one insert.
	loads flight[int32, *Ref]

	background context.Context
	stop       context.CancelFunc
	refreshMu  sync.Mutex
	refreshing map[string]struct{}
	closed     bool
	refreshWG  sync.WaitGroup

	assetLocks keyedMutex
}

// New builds the catalogue. Nothing runs until a read finds a stale row.
func New(opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	background, stop := context.WithCancel(context.Background())
	return &Service{
		pool:       opts.Pool,
		sgdb:       opts.SteamGridDB,
		blurHash:   opts.BlurHash,
		deletions:  opts.Deletions,
		log:        opts.Logger.With("scope", "games"),
		now:        opts.Now,
		background: background,
		stop:       stop,
		refreshing: make(map[string]struct{}),
	}
}

// Close stops starting refreshes, cancels the running ones and waits for
// them and for lazy loads in flight.
func (s *Service) Close() {
	s.refreshMu.Lock()
	s.closed = true
	s.refreshMu.Unlock()
	s.stop()
	s.refreshWG.Wait()
	s.loads.wait()
}

// cachedRow is a game row with its refresh bookkeeping.
type cachedRow struct {
	row             RefRow
	refreshAfter    *time.Time
	refreshFailures int32
}

const cachedColumns = RefColumns + `, g.refresh_after, g.refresh_failures`

func (c *cachedRow) scanTargets() []any {
	return append(c.row.ScanTargets(), &c.refreshAfter, &c.refreshFailures)
}

func (s *Service) selectCached(ctx context.Context, where string, arg any) (*cachedRow, error) {
	var c cachedRow
	err := s.pool.QueryRow(ctx, `select `+cachedColumns+` from game g where `+where+` limit 1`, arg).
		Scan(c.scanTargets()...)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load game: %w", err)
	}
	return &c, nil
}

// GetByID returns the game with this id, or nil. It is the read behind
// attaching a game (SteamGridDB or custom) to a clip; a due refresh of a
// SteamGridDB row starts in the background.
func (s *Service) GetByID(ctx context.Context, id string) (*Ref, error) {
	if !httpx.IsUUID(id) {
		return nil, nil
	}
	c, err := s.selectCached(ctx, `g.id = $1`, id)
	if c == nil || err != nil {
		return nil, err
	}
	s.maybeRefresh(c)
	return c.row.Ref(), nil
}

// GetByIDs returns the games among ids, keyed by id, in one query.
func (s *Service) GetByIDs(ctx context.Context, ids []string) (map[string]Ref, error) {
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		if httpx.IsUUID(id) {
			valid = append(valid, id)
		}
	}
	refs := make(map[string]Ref, len(valid))
	if len(valid) == 0 {
		return refs, nil
	}
	rows, err := s.pool.Query(ctx, `select `+cachedColumns+` from game g where g.id = any($1::uuid[])`, valid)
	if err != nil {
		return nil, fmt.Errorf("load games: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var c cachedRow
		if err := rows.Scan(c.scanTargets()...); err != nil {
			return nil, fmt.Errorf("scan game: %w", err)
		}
		s.maybeRefresh(&c)
		refs[*c.row.ID] = *c.row.Ref()
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load games: %w", err)
	}
	return refs, nil
}

// GetBySlug returns the game with this slug, or nil. It never calls
// SteamGridDB in the request.
func (s *Service) GetBySlug(ctx context.Context, slug string) (*Ref, error) {
	c, err := s.selectCached(ctx, `g.slug = $1`, slug)
	if c == nil || err != nil {
		return nil, err
	}
	s.maybeRefresh(c)
	return c.row.Ref(), nil
}

// ResolveSlug is GetBySlug for the public game pages: the slug
// "uncategorised" or the placeholder id yields the Uncategorised game.
func (s *Service) ResolveSlug(ctx context.Context, slug string) (*Ref, error) {
	if IsUncategorised(slug) {
		ref := UncategorisedRef()
		return &ref, nil
	}
	return s.GetBySlug(ctx, slug)
}

// GetBySteamGridDBID returns the catalogue row for a SteamGridDB game,
// creating it from upstream when missing; nil when SteamGridDB does not know
// the id. This is the write path behind picking a game or matching a library
// name. Concurrent calls for one id share one load, and a lost insert race
// returns the winner's row. Upstream failures are *UpstreamError.
func (s *Service) GetBySteamGridDBID(ctx context.Context, steamgriddbID int32) (*Ref, error) {
	c, err := s.selectCached(ctx, `g.steamgriddb_id = $1`, steamgriddbID)
	if err != nil {
		return nil, err
	}
	if c != nil {
		s.maybeRefresh(c)
		return c.row.Ref(), nil
	}
	return s.loads.do(ctx, steamgriddbID, func(ctx context.Context) (*Ref, error) {
		return s.insertFromSteamGridDB(ctx, steamgriddbID)
	})
}

func (s *Service) insertFromSteamGridDB(ctx context.Context, steamgriddbID int32) (*Ref, error) {
	// A caller that missed the row and reached loads only after the load that
	// inserted it had finished starts a load of its own. Look again before
	// asking SteamGridDB for everything a second time.
	c, err := s.selectCached(ctx, `g.steamgriddb_id = $1`, steamgriddbID)
	if err != nil {
		return nil, err
	}
	if c != nil {
		return c.row.Ref(), nil
	}
	snap, err := s.fetchSnapshot(ctx, steamgriddbID, nil)
	if err != nil || snap == nil {
		return nil, err
	}
	var inserted *Ref
	err = WithAvailableSlug(ctx, s.pool, snap.detail.Name, SlugExclude{SteamGridDBID: &steamgriddbID}, func(slug string) error {
		cols := s.snapshotColumns(snap, slug, nil)
		var row RefRow
		err := s.pool.QueryRow(ctx,
			`insert into game as g (steamgriddb_id, source, name, slug, release_date,
				hero_url, hero_blur_hash, grid_url, grid_blur_hash, logo_url, icon_url,
				updated_at, refresh_after, refresh_failures)
			 values ($1, 'steamgriddb', $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			 on conflict (steamgriddb_id) do nothing
			 returning `+RefColumns,
			cols.args()...,
		).Scan(row.ScanTargets()...)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		inserted = row.Ref()
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("insert game: %w", err)
	}
	if inserted != nil {
		return inserted, nil
	}
	// Someone else inserted this id first.
	c, err = s.selectCached(ctx, `g.steamgriddb_id = $1`, steamgriddbID)
	if c == nil || err != nil {
		return nil, err
	}
	return c.row.Ref(), nil
}

// snapshot is what SteamGridDB says about a game: its record and the first
// asset per role, each role telling "lists none" from "listing failed".
type snapshot struct {
	detail                 *GameDetail
	hero, grid, logo, icon assetFetch
	heroBlurHash           *string
	gridBlurHash           *string
}

func (s *snapshot) artworkFailed() bool {
	return s.hero.err != nil || s.grid.err != nil || s.logo.err != nil || s.icon.err != nil
}

// fetchSnapshot reads a game from SteamGridDB. The detail lookup goes first:
// an id SteamGridDB does not know costs one request, not five. Artwork
// failures are recorded in the snapshot, not returned.
func (s *Service) fetchSnapshot(ctx context.Context, steamgriddbID int32, previous *RefRow) (*snapshot, error) {
	detail, err := s.sgdb.Game(ctx, steamgriddbID)
	if err != nil || detail == nil {
		return nil, err
	}
	snap := &snapshot{detail: detail}
	var wg sync.WaitGroup
	for role, dst := range map[string]*assetFetch{RoleHero: &snap.hero, RoleGrid: &snap.grid, RoleLogo: &snap.logo, RoleIcon: &snap.icon} {
		wg.Go(func() {
			*dst = s.sgdb.firstAsset(ctx, steamgriddbID, role)
			if dst.err != nil {
				s.log.Warn("failed to fetch "+role, "steamgriddbId", steamgriddbID, "err", dst.err)
			}
		})
	}
	wg.Wait()

	var knownHero, knownHeroHash, knownGrid, knownGridHash *string
	if previous != nil {
		knownHero, knownHeroHash = previous.HeroURL, previous.HeroBlurHash
		knownGrid, knownGridHash = previous.GridURL, previous.GridBlurHash
	}
	wg.Go(func() {
		snap.heroBlurHash = s.assetBlurHash(ctx, RoleHero, steamgriddbID, snap.hero.url(), knownHero, knownHeroHash)
	})
	wg.Go(func() {
		snap.gridBlurHash = s.assetBlurHash(ctx, RoleGrid, steamgriddbID, snap.grid.url(), knownGrid, knownGridHash)
	})
	wg.Wait()
	return snap, nil
}

func (s *Service) assetBlurHash(ctx context.Context, role string, steamgriddbID int32, assetURL, knownURL, knownHash *string) *string {
	if assetURL == nil {
		return nil
	}
	// Downloading the image again would only reproduce the stored hash.
	if knownURL != nil && *knownURL == *assetURL && knownHash != nil && *knownHash != "" {
		return knownHash
	}
	if !isSteamGridDBAssetURL(*assetURL) {
		s.log.Warn("rejected "+role+" blurhash URL: unexpected origin", "steamgriddbId", steamgriddbID)
		return nil
	}
	if s.blurHash == nil {
		return nil
	}
	hash, err := s.blurHash(ctx, *assetURL)
	if err != nil {
		s.log.Warn("failed to compute "+role+" blurhash", "steamgriddbId", steamgriddbID, "err", err)
		return nil
	}
	return &hash
}

// isSteamGridDBAssetURL keeps the BlurHash download on SteamGridDB's own
// HTTPS hosts, whatever URL an asset listing returned.
func isSteamGridDBAssetURL(value string) bool {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := u.Hostname()
	return host == "steamgriddb.com" || strings.HasSuffix(host, ".steamgriddb.com")
}

// gameColumns are the values a snapshot writes into a SteamGridDB row.
type gameColumns struct {
	steamgriddbID   int32
	name, slug      string
	releaseDate     *time.Time
	heroURL         *string
	heroBlurHash    *string
	gridURL         *string
	gridBlurHash    *string
	logoURL         *string
	iconURL         *string
	updatedAt       time.Time
	refreshAfter    time.Time
	refreshFailures int32
}

// args lists the columns in the order the insert and update statements use.
func (c *gameColumns) args() []any {
	return []any{
		c.steamgriddbID, c.name, c.slug, c.releaseDate,
		c.heroURL, c.heroBlurHash, c.gridURL, c.gridBlurHash, c.logoURL, c.iconURL,
		c.updatedAt, c.refreshAfter, c.refreshFailures,
	}
}

func (s *Service) snapshotColumns(snap *snapshot, slug string, previous *cachedRow) gameColumns {
	var prev *RefRow
	var prevFailures int32
	if previous != nil {
		prev = &previous.row
		prevFailures = previous.refreshFailures
	}
	// A failed listing keeps the stored artwork; only "SteamGridDB lists
	// nothing" clears it.
	pick := func(fetched assetFetch, stored func(*RefRow) *string) *string {
		if fetched.err != nil {
			if prev == nil {
				return nil
			}
			return stored(prev)
		}
		return fetched.url()
	}
	heroURL := pick(snap.hero, func(r *RefRow) *string { return r.HeroURL })
	gridURL := pick(snap.grid, func(r *RefRow) *string { return r.GridURL })
	logoURL := pick(snap.logo, func(r *RefRow) *string { return r.LogoURL })
	iconURL := pick(snap.icon, func(r *RefRow) *string { return r.IconURL })

	// While the URL is unchanged, a hash that could not be computed this time
	// falls back to the stored one.
	heroBlurHash, gridBlurHash := snap.heroBlurHash, snap.gridBlurHash
	if prev != nil && equalPtr(heroURL, prev.HeroURL) && heroBlurHash == nil {
		heroBlurHash = prev.HeroBlurHash
	}
	if prev != nil && equalPtr(gridURL, prev.GridURL) && gridBlurHash == nil {
		gridBlurHash = prev.GridBlurHash
	}

	var failures int32
	if snap.artworkFailed() {
		failures = prevFailures + 1
	}
	now := s.now()
	next := refreshInterval
	if failures > 0 {
		next = refreshBackoff(failures)
	}
	var releaseDate *time.Time
	if snap.detail.ReleaseDate != nil {
		t := time.Unix(*snap.detail.ReleaseDate, 0).UTC()
		releaseDate = &t
	}
	return gameColumns{
		steamgriddbID:   snap.detail.ID,
		name:            snap.detail.Name,
		slug:            slug,
		releaseDate:     releaseDate,
		heroURL:         heroURL,
		heroBlurHash:    heroBlurHash,
		gridURL:         gridURL,
		gridBlurHash:    gridBlurHash,
		logoURL:         logoURL,
		iconURL:         iconURL,
		updatedAt:       now,
		refreshAfter:    now.Add(next),
		refreshFailures: failures,
	}
}

func refreshBackoff(failures int32) time.Duration {
	exponent := min(max(failures-1, 0), 30)
	backoff := refreshFailureBackoff
	for range exponent {
		backoff *= 2
		if backoff >= refreshFailureBackoffMax {
			return refreshFailureBackoffMax
		}
	}
	return min(backoff, refreshFailureBackoffMax)
}

func (s *Service) refreshDue(c *cachedRow) bool {
	return c.refreshAfter != nil && !s.now().Before(*c.refreshAfter)
}

// maybeRefresh starts a background refresh of a due SteamGridDB row. Custom
// rows are never refreshed.
func (s *Service) maybeRefresh(c *cachedRow) {
	if c.row.Source == nil || *c.row.Source != SourceSteamGridDB || c.row.SteamGridDBID == nil || !s.refreshDue(c) {
		return
	}
	s.startRefresh(*c.row.ID, *c.row.SteamGridDBID)
}

func (s *Service) startRefresh(gameID string, steamgriddbID int32) {
	if s.sgdb == nil || s.sgdb.apiKey == "" {
		return
	}
	s.refreshMu.Lock()
	if _, running := s.refreshing[gameID]; running || s.closed || len(s.refreshing) >= maxBackgroundRefreshes {
		s.refreshMu.Unlock()
		return
	}
	s.refreshing[gameID] = struct{}{}
	s.refreshWG.Add(1)
	s.refreshMu.Unlock()

	go func() {
		defer s.refreshWG.Done()
		defer func() {
			s.refreshMu.Lock()
			delete(s.refreshing, gameID)
			s.refreshMu.Unlock()
		}()
		if err := s.refresh(s.background, gameID, steamgriddbID); err != nil && s.background.Err() == nil {
			s.log.Warn("failed to refresh game", "gameId", gameID, "err", err)
		}
	}()
}

// refresh updates only the original row: an in-flight fetch must neither
// recreate a deleted game nor overwrite a row an admin has customized, so
// every write is conditional on source = 'steamgriddb'. Failures stamp a
// backoff on the row so the next read does not try again at once.
func (s *Service) refresh(ctx context.Context, gameID string, steamgriddbID int32) error {
	previous, err := s.selectCached(ctx, `g.id = $1`, gameID)
	if err != nil {
		return err
	}
	if previous == nil || previous.row.Source == nil || *previous.row.Source != SourceSteamGridDB {
		return nil
	}
	snap, err := s.fetchSnapshot(ctx, steamgriddbID, &previous.row)
	if err != nil {
		return s.recordRefreshFailure(ctx, gameID, previous.refreshFailures, err.Error())
	}
	if snap == nil {
		return s.recordRefreshFailure(ctx, gameID, previous.refreshFailures, "SteamGridDB no longer lists this game")
	}
	return WithAvailableSlug(ctx, s.pool, snap.detail.Name,
		SlugExclude{GameID: gameID, SteamGridDBID: &snap.detail.ID},
		func(slug string) error {
			cols := s.snapshotColumns(snap, slug, previous)
			_, err := s.pool.Exec(ctx,
				`update game set steamgriddb_id = $1, source = 'steamgriddb', name = $2, slug = $3,
					release_date = $4, hero_url = $5, hero_blur_hash = $6, grid_url = $7,
					grid_blur_hash = $8, logo_url = $9, icon_url = $10, updated_at = $11,
					refresh_after = $12, refresh_failures = $13
				 where id = $14 and source = 'steamgriddb'`,
				append(cols.args(), gameID)...,
			)
			return err
		})
}

func (s *Service) recordRefreshFailure(ctx context.Context, gameID string, previousFailures int32, cause string) error {
	failures := previousFailures + 1
	backoff := refreshBackoff(failures)
	s.log.Warn("game refresh failed", "gameId", gameID, "cause", cause, "retryInMin", int(backoff.Round(time.Minute).Minutes()))
	_, err := s.pool.Exec(ctx,
		`update game set refresh_failures = $1, refresh_after = $2 where id = $3 and source = 'steamgriddb'`,
		failures, s.now().Add(backoff), gameID)
	if err != nil {
		return fmt.Errorf("record refresh failure: %w", err)
	}
	return nil
}

func equalPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
