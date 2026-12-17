package games

import (
	"cmp"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/storage"
)

// Only queue objects owned by this game and role, excluding any retained
// by the new upload. External artwork URLs are left alone.
func assetDeletions(gameID, role string, previousURL *string, retainedKey, reason string) []storage.DeletionInput {
	return storage.ManagedAssetDeletionIntents(storage.GameAssetPathPrefix, gameID, storage.ManagedAssetDeletion{
		Role:        storage.AssetRole(role),
		PreviousURL: deref(previousURL),
		RetainedKey: retainedKey,
		Reason:      reason,
		Source:      storage.DeletionSource{Type: "game-asset", ID: gameID},
	})
}

// keyedMutex serialises artwork changes per game. An upload, URL edit or
// removal holds the lock from before its first write through commit so
// concurrent changes cannot orphan an object.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*keyedLock
}

type keyedLock struct {
	ch   chan struct{}
	refs int
}

func (k *keyedMutex) lock(ctx context.Context, key string) (func(), error) {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = make(map[string]*keyedLock)
	}
	entry := k.locks[key]
	if entry == nil {
		entry = &keyedLock{ch: make(chan struct{}, 1)}
		k.locks[key] = entry
	}
	entry.refs++
	k.mu.Unlock()

	release := func() {
		k.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
	select {
	case entry.ch <- struct{}{}:
		return func() {
			<-entry.ch
			release()
		}, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}

// lockRef locks the game row for update in tx and returns it, or nil. The
// row lock also blocks the foreign-key check of a clip being attached.
func lockRef(ctx context.Context, tx pgx.Tx, gameID string) (*RefRow, error) {
	if !httpx.IsUUID(gameID) {
		return nil, nil
	}
	var row RefRow
	err := tx.QueryRow(ctx, `select `+RefColumns+` from game g where g.id = $1 for update`, gameID).
		Scan(row.ScanTargets()...)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lock game: %w", err)
	}
	return &row, nil
}

// assetURL returns the stored URL of one artwork role.
func (r *Artwork) assetURL(role string) *string {
	switch role {
	case RoleHero:
		return r.HeroURL
	case RoleGrid:
		return r.GridURL
	case RoleLogo:
		return r.LogoURL
	case RoleIcon:
		return r.IconURL
	}
	return nil
}

func (a *Artwork) setAsset(role string, url, hash *string) {
	switch role {
	case RoleHero:
		a.HeroURL, a.HeroBlurHash = url, hash
	case RoleGrid:
		a.GridURL, a.GridBlurHash = url, hash
	case RoleLogo:
		a.LogoURL = url
	case RoleIcon:
		a.IconURL = url
	default:
		panic("games: unknown asset role " + role)
	}
}

// saveCustom writes the locked row. Untouched fields keep their raw database
// values, including placeholders that Ref would normalize for display.
func (r *RefRow) saveCustom(ctx context.Context, tx pgx.Tx, now time.Time) error {
	_, err := tx.Exec(ctx, `update game set source = 'custom', name = $2, slug = $3, release_date = $4,
		hero_url = $5, hero_blur_hash = $6, grid_url = $7, grid_blur_hash = $8,
		logo_url = $9, icon_url = $10, updated_at = $11 where id = $1`,
		r.ID, r.Name, r.Slug, r.ReleaseDate, r.HeroURL, r.HeroBlurHash,
		r.GridURL, r.GridBlurHash, r.LogoURL, r.IconURL, now)
	return err
}

// mutateGame locks the row through the entire change and only wakes the
// deletion worker once any queued artwork deletions have committed.
func (s *Service) mutateGame(ctx context.Context, gameID string, change func(pgx.Tx, *RefRow) (int, error)) error {
	queued, err := db.TxValue(ctx, s.pool, func(tx pgx.Tx) (int, error) {
		locked, err := lockRef(ctx, tx, gameID)
		if err != nil {
			return 0, err
		}
		if locked == nil {
			return 0, httpx.NotFound("Unknown game")
		}
		return change(tx, locked)
	})
	if err == nil {
		// A rename reorders the directory and a deletion removes a game.
		s.InvalidateClipCounts()
	}
	if err == nil && queued > 0 {
		s.wakeDeletions()
	}
	return err
}

// UpdateInput is an admin edit of a game. Absent fields are untouched; a
// null asset URL or release date clears it.
type UpdateInput struct {
	Name        *string
	Slug        *string
	ReleaseDate httpx.Optional[time.Time]
	Assets      []ArtworkURL
}

// ArtworkURL changes one role. A nil URL clears it.
type ArtworkURL struct {
	Role string
	URL  *string
}

// Update applies an admin edit and returns the game as the admin list shows
// it. Any edit moves the row to source custom, which stops SteamGridDB
// refreshes from overwriting it (the SteamGridDB id is kept). A slug is
// re-slugified and made unique ignoring this game's own. Hero and grid URLs
// get a BlurHash fetched before the row is locked; a failed fetch stores
// none. An uploaded object a URL replaces is queued for deletion. An unknown
// game is a 404 *httpx.Error.
func (s *Service) Update(ctx context.Context, gameID string, in UpdateInput) (*ListItem, error) {
	now := s.now()
	hashes := make(map[string]*string)
	for _, asset := range in.Assets {
		if asset.Role == RoleHero || asset.Role == RoleGrid {
			hashes[asset.Role] = s.urlBlurHash(ctx, asset.URL)
		}
	}
	if in.Slug != nil {
		slug, err := AvailableSlug(ctx, s.pool, *in.Slug, SlugExclude{GameID: gameID})
		if err != nil {
			return nil, err
		}
		in.Slug = &slug
	}
	if len(in.Assets) > 0 {
		unlock, err := s.assetLocks.lock(ctx, gameID)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}

	err := s.mutateGame(ctx, gameID, func(tx pgx.Tx, locked *RefRow) (int, error) {
		locked.Name = cmp.Or(in.Name, locked.Name)
		locked.Slug = cmp.Or(in.Slug, locked.Slug)
		if in.ReleaseDate.Set {
			locked.ReleaseDate = in.ReleaseDate.Ptr()
		}
		var deletions []storage.DeletionInput
		for _, asset := range in.Assets {
			role := asset.Role
			deletions = append(deletions, assetDeletions(gameID, role, locked.assetURL(role), "", role+" URL replaced")...)
			locked.setAsset(role, asset.URL, hashes[role])
		}
		if err := locked.saveCustom(ctx, tx, now); err != nil {
			return 0, fmt.Errorf("update game: %w", err)
		}
		return len(deletions), s.enqueueDeletions(ctx, tx, deletions)
	})
	if err != nil {
		return nil, err
	}
	return s.adminGameAfterWrite(ctx, gameID)
}

// Delete removes a game no clip references (in any status) and queues its
// uploaded artwork for deletion: 404 for an unknown game, 409 game_has_clips
// otherwise. The check and the delete share one transaction with the row
// locked, which also blocks clips from being attached meanwhile.
func (s *Service) Delete(ctx context.Context, gameID string) error {
	unlock, err := s.assetLocks.lock(ctx, gameID)
	if err != nil {
		return err
	}
	defer unlock()

	return s.mutateGame(ctx, gameID, func(tx pgx.Tx, locked *RefRow) (int, error) {
		var used bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from clip where game_id = $1)`, gameID).Scan(&used); err != nil {
			return 0, fmt.Errorf("check game clips: %w", err)
		}
		if used {
			return 0, httpx.Conflict("Only games without clips can be deleted.").WithCode("game_has_clips")
		}
		var deletions []storage.DeletionInput
		for _, role := range AssetRoles {
			deletions = append(deletions, assetDeletions(gameID, role, locked.assetURL(role), "", "game deleted")...)
		}
		if err := s.enqueueDeletions(ctx, tx, deletions); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `delete from game where id = $1`, gameID); err != nil {
			return 0, fmt.Errorf("delete game: %w", err)
		}
		return len(deletions), nil
	})
}

// RemoveAsset clears one artwork role (moving the game to source custom)
// and queues the uploaded object it pointed at for deletion.
func (s *Service) RemoveAsset(ctx context.Context, gameID, role string) error {
	unlock, err := s.assetLocks.lock(ctx, gameID)
	if err != nil {
		return err
	}
	defer unlock()
	return s.mutateGame(ctx, gameID, func(tx pgx.Tx, locked *RefRow) (int, error) {
		deletions := assetDeletions(gameID, role, locked.assetURL(role), "", role+" removed")
		locked.setAsset(role, nil, nil)
		if err := locked.saveCustom(ctx, tx, s.now()); err != nil {
			return 0, fmt.Errorf("clear game asset: %w", err)
		}
		return len(deletions), s.enqueueDeletions(ctx, tx, deletions)
	})
}

func (s *Service) enqueueDeletions(ctx context.Context, tx pgx.Tx, deletions []storage.DeletionInput) error {
	if len(deletions) == 0 {
		return nil
	}
	if s.wakeDeletions == nil {
		return fmt.Errorf("games: no deletion queue configured")
	}
	if err := storage.EnqueueDeletions(ctx, tx, deletions); err != nil {
		return fmt.Errorf("enqueue game asset deletions: %w", err)
	}
	return nil
}

func (s *Service) adminGameAfterWrite(ctx context.Context, gameID string) (*ListItem, error) {
	item, err := s.AdminGame(ctx, gameID)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, fmt.Errorf("game %s did not persist", gameID)
	}
	return item, nil
}

// urlBlurHash computes the placeholder of an admin-supplied artwork URL.
// The admin chose the URL, so any http(s) origin is fetched; a failure
// stores none.
func (s *Service) urlBlurHash(ctx context.Context, imageURL *string) *string {
	if imageURL == nil || *imageURL == "" || s.blurHash == nil {
		return nil
	}
	hash, err := s.blurHash(ctx, *imageURL)
	if err != nil {
		s.log.Warn("failed to compute blurhash", "url", *imageURL, "err", err)
		return nil
	}
	return &hash
}
