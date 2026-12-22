package games

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// PreparedAsset is a WebP ready for storage. The caller owns the temporary file.
type PreparedAsset struct {
	Role     string
	Path     string
	BlurHash *string
}

// CustomGame is an admin-created game with at most one image per role.
type CustomGame struct {
	Name        string
	ReleaseDate *time.Time
	Assets      []PreparedAsset
}

// storeArtwork reserves every object before writing. The transaction that
// points the game at those objects adopts them. A crash or failed transaction
// leaves only objects the deletion ledger already knows about.
func (s *Service) storeArtwork(ctx context.Context, gameID string, assets []PreparedAsset, save func([]storage.ObjectRef, string) error) error {
	attemptID := httpx.NewUUID()
	writes := make([]storage.ObjectRef, len(assets))
	for i, asset := range assets {
		version := attemptID
		if len(assets) > 1 {
			version = httpx.NewUUID()
		}
		key, err := storage.VersionedAssetKey(gameID, storage.AssetRole(asset.Role), version)
		if err != nil {
			return err
		}
		writes[i] = storage.ObjectRef{Namespace: storage.NamespaceAssets, Key: key}
	}
	return s.storage.WithReservedWrites(ctx, writes, attemptID, func() error {
		for i, asset := range assets {
			if _, err := s.storage.Assets.UploadFromFile(asset.Path, writes[i].Key); err != nil {
				return fmt.Errorf("store %s image: %w", asset.Role, err)
			}
		}
		return save(writes, attemptID)
	})
}

// CreateCustom inserts the game and all of its artwork together.
func (s *Service) CreateCustom(ctx context.Context, game CustomGame) (*ListItem, error) {
	id := httpx.NewUUID()
	err := s.storeArtwork(ctx, id, game.Assets, func(writes []storage.ObjectRef, _ string) error {
		now := s.now()
		// If another create claims the slug first, retry only the transaction.
		return WithAvailableSlug(ctx, s.pool, game.Name, SlugExclude{}, func(slug string) error {
			return db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
				if err := game.insert(ctx, tx, id, slug, now, writes); err != nil {
					return err
				}
				return storage.AdoptWrites(ctx, tx, writes)
			})
		})
	})
	if err != nil {
		return nil, err
	}
	return s.adminGameAfterWrite(ctx, id)
}

func (game CustomGame) insert(ctx context.Context, tx pgx.Tx, id, slug string, now time.Time, writes []storage.ObjectRef) error {
	var art Artwork
	for i, asset := range game.Assets {
		url := storage.GameAssetURL(writes[i].Key, now)
		art.setAsset(asset.Role, &url, asset.BlurHash)
	}
	_, err := tx.Exec(ctx, `insert into game (id, source, name, slug, release_date,
		hero_url, hero_blur_hash, grid_url, grid_blur_hash, logo_url, icon_url, updated_at, name_key)
		values ($1, 'custom', $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		id, game.Name, slug, game.ReleaseDate, art.HeroURL, art.HeroBlurHash,
		art.GridURL, art.GridBlurHash, art.LogoURL, art.IconURL, now, NameKey(&game.Name))
	if err != nil {
		return fmt.Errorf("insert custom game: %w", err)
	}
	return nil
}

// UploadAsset replaces one role and retires the previous object in the same transaction.
func (s *Service) UploadAsset(ctx context.Context, gameID string, asset PreparedAsset) (*ListItem, error) {
	unlock, err := s.assetLocks.lock(ctx, gameID)
	if err != nil {
		return nil, err
	}
	defer unlock()

	var missing, queued bool
	err = s.storeArtwork(ctx, gameID, []PreparedAsset{asset}, func(writes []storage.ObjectRef, attemptID string) error {
		key := writes[0].Key
		return db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
			now := s.now()
			locked, err := lockRef(ctx, tx, gameID)
			if err != nil {
				return err
			}
			if locked == nil {
				// The row vanished while the upload was being prepared. Make
				// its reservation due now so the new object is cleaned up.
				missing = true
				intent := storage.PrewriteAssetDeletionIntent(key, attemptID, "game row missing after asset upload")
				intent.RunAt = now
				_, err := storage.EnqueueDeletion(ctx, tx, intent)
				return err
			}
			url := storage.GameAssetURL(key, now)
			deletions := assetDeletions(gameID, asset.Role, locked.assetURL(asset.Role), key, asset.Role+" replaced")
			locked.setAsset(asset.Role, &url, asset.BlurHash)
			if err := locked.saveCustom(ctx, tx, now); err != nil {
				return fmt.Errorf("set game asset: %w", err)
			}
			if err := s.enqueueDeletions(ctx, tx, deletions); err != nil {
				return err
			}
			queued = len(deletions) > 0
			return storage.AdoptWrites(ctx, tx, writes)
		})
	})
	if err != nil {
		return nil, err
	}
	// The worker must only wake after the storage write fence is released.
	if missing || queued {
		s.wakeDeletions()
	}
	if missing {
		return nil, httpx.NotFound("Unknown game")
	}
	return s.adminGameAfterWrite(ctx, gameID)
}
