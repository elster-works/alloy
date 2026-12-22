package accounts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/imageupload"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/users"
)

// assetColumn is the "user" column holding each role's public URL.
func assetColumn(role storage.AssetRole) string {
	if role == storage.AssetBanner {
		return "banner"
	}
	return "image"
}

func assetTransform(role storage.AssetRole) media.ImageTransform {
	if role == storage.AssetBanner {
		return media.UserBanner
	}
	return media.UserAvatar
}

// assetLimit is the upload limit of a role, with the label its errors use.
func (s *Service) assetLimit(role storage.AssetRole) (label string, maxBytes int64) {
	limits := s.deps.Settings.UploadLimits()
	if role == storage.AssetBanner {
		return "Banner", limits.BannerMaxBytes
	}
	return "Avatar", limits.AvatarMaxBytes
}

// PutUserAsset reads a bounded avatar or banner upload. Reject a known
// oversized body before reading and stop at the first excess byte otherwise.
func (s *Service) PutUserAsset(r *http.Request, userID string, role storage.AssetRole) (*users.Public, error) {
	label, maxBytes := s.assetLimit(role)
	if r.ContentLength > maxBytes {
		return nil, imageupload.TooLarge(label, maxBytes)
	}
	body := io.LimitReader(r.Body, maxBytes+1)
	image, err := imageupload.Spool(s.deps.TempDir, body, r.Header.Get("Content-Type"), maxBytes)
	if err != nil {
		return nil, err
	}
	defer image.Remove()
	if image.Size > maxBytes {
		return nil, imageupload.TooLarge(label, maxBytes)
	}
	return s.uploadUserAsset(r.Context(), userID, role, image, nil)
}

// assetExpectation makes an upload conditional: it only lands while the
// role's URL and the row's revision (updated_at as Postgres prints it) are
// still these.
type assetExpectation struct {
	CurrentURL *string
	Revision   string
}

// A conditional upload needs the same URL (including SQL NULL) and revision.
func (expected *assetExpectation) matches(currentURL *string, currentRevision string) bool {
	if expected == nil {
		return true
	}
	return deref(currentURL) == deref(expected.CurrentURL) &&
		(currentURL == nil) == (expected.CurrentURL == nil) &&
		currentRevision == expected.Revision
}

func userAssetDeletionIntents(userID string, input storage.ManagedAssetDeletion) []storage.DeletionInput {
	return storage.ManagedAssetDeletionIntents(storage.UserAssetPathPrefix, userID, input)
}

// uploadUserAsset replaces the user's avatar or banner with the image at
// image.Path. The image is validated against its declared type, oriented,
// resized to the role's exact size and encoded as WebP by ffmpeg, then
// stored under a new key and swapped in.
//
// The order keeps every object known to the deletion ledger: the new key is
// reserved (a delayed deletion intent) and fenced before its bytes are
// written; the row swap, the adoption of the reservation and the deletion
// intent for the displaced object commit together; a rejected swap queues
// the new object instead. A crash anywhere in between leaves at most a
// reservation the worker deletes later.
//
// With expected set, the swap only happens while the row still matches it;
// otherwise the current profile is returned unchanged.
func (s *Service) uploadUserAsset(ctx context.Context, userID string, role storage.AssetRole, image *imageupload.File, expected *assetExpectation) (*users.Public, error) {
	label, maxBytes := s.assetLimit(role)
	if image.Size > maxBytes {
		return nil, imageupload.TooLarge(label, maxBytes)
	}
	resizedPath, err := image.Transform(ctx, s.deps.Media, s.deps.TempDir, assetTransform(role), s.deps.Log.With("role", string(role)))
	switch {
	case errors.Is(err, media.ErrImageTooLarge):
		return nil, httpx.BadRequest(media.ErrImageTooLarge.Error()).WithCode("image_dimensions_too_large")
	case errors.Is(err, media.ErrEmptyImage):
		return nil, httpx.BadRequest(media.ErrEmptyImage.Error()).WithCode("empty_image")
	case err != nil:
		return nil, err
	}
	defer os.Remove(resizedPath) //nolint:errcheck

	attemptID := httpx.NewUUID()
	key, err := storage.VersionedAssetKey(userID, role, attemptID)
	if err != nil {
		return nil, err
	}
	writes := []storage.ObjectRef{{Namespace: storage.NamespaceAssets, Key: key}}
	var (
		user   *users.Public
		queued int
	)
	// Reserved before the write and fenced until the swap commits. If either
	// fails, or the process dies in between, the reservation deletes the
	// object unless a row points at it.
	err = s.deps.Storage.WithReservedWrites(ctx, writes, attemptID, func() error {
		if _, err := s.deps.Storage.Assets.PutFile(key, resizedPath); err != nil {
			return fmt.Errorf("store %s: %w", role, err)
		}
		return db.Tx(ctx, s.deps.Pool, func(tx pgx.Tx) error {
			var err error
			user, queued, err = swapUserAsset(ctx, tx, userID, role, key, attemptID, expected)
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	// Woken only once the fence is gone, which would otherwise just defer
	// the deletions just queued.
	if queued > 0 {
		s.deps.Storage.Deletions.Wake()
	}
	if user == nil {
		return nil, errUserNotPersisted()
	}
	if s.deps.Identity != nil {
		s.deps.Identity.InvalidateUserSessions(userID)
	}
	return user, nil
}

func errUserNotPersisted() error {
	return httpx.Internal(errors.New("user update did not persist"))
}

// swapUserAsset replaces the asset and queues its predecessor in the same
// transaction. An empty key clears the asset without adopting a new object.
func swapUserAsset(ctx context.Context, tx pgx.Tx, userID string, role storage.AssetRole, key, attemptID string, expected *assetExpectation) (*users.Public, int, error) {
	column := assetColumn(role)
	reject := func(reason string) error {
		_, err := storage.EnqueueDeletion(ctx, tx, storage.PrewriteAssetDeletionIntent(key, attemptID, reason))
		return err
	}

	var (
		current  users.Public
		revision string
	)
	err := tx.QueryRow(ctx,
		`select `+users.PublicColumns+`, u.updated_at::text from "user" as u where u.id = $1 for update`, userID,
	).Scan(append(current.ScanTargets(), &revision)...)
	if db.IsNoRows(err) {
		if key == "" {
			return nil, 0, errUserNotPersisted()
		}
		if err := reject("user row missing after asset upload"); err != nil {
			return nil, 0, err
		}
		// The rejection must commit, so the error goes out after it.
		return nil, 1, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("lock user: %w", err)
	}

	previous := current.Image
	if role == storage.AssetBanner {
		previous = current.Banner
	}
	if !expected.matches(previous, revision) {
		if err := reject("conditional user asset upload rejected"); err != nil {
			return nil, 0, err
		}
		return &current, 1, nil
	}

	now := time.Now()
	var url *string
	reason := string(role) + " removed"
	if key != "" {
		url = new(storage.UserAssetURL(key, now))
		reason = string(role) + " replaced"
	}
	var updated users.Public
	err = tx.QueryRow(ctx,
		`update "user" as u set `+column+` = $2, updated_at = $3 where u.id = $1 returning `+users.PublicColumns,
		userID, url, now,
	).Scan(updated.ScanTargets()...)
	if err != nil {
		if key == "" {
			return nil, 0, fmt.Errorf("clear user %s: %w", role, err)
		}
		return nil, 0, fmt.Errorf("update user %s: %w", role, err)
	}

	if key != "" {
		// Commit the new URL and cancel its reservation atomically.
		if err := storage.AdoptWrites(ctx, tx, []storage.ObjectRef{{Namespace: storage.NamespaceAssets, Key: key}}); err != nil {
			return nil, 0, err
		}
	}
	displaced := userAssetDeletionIntents(userID, storage.ManagedAssetDeletion{
		Role:        role,
		PreviousURL: deref(previous),
		RetainedKey: key,
		Reason:      reason,
		Source:      storage.DeletionSource{Type: "user-asset", ID: userID},
	})
	if err := storage.EnqueueDeletions(ctx, tx, displaced); err != nil {
		return nil, 0, err
	}
	return &updated, len(displaced), nil
}

// RemoveUserAsset clears the user's avatar or banner, bumps updated_at and
// queues the stored object for deletion, in one transaction. Clearing an
// absent asset still bumps updated_at.
func (s *Service) RemoveUserAsset(ctx context.Context, userID string, role storage.AssetRole) (*users.Public, error) {
	var queued int
	user, err := db.TxValue(ctx, s.deps.Pool, func(tx pgx.Tx) (*users.Public, error) {
		updated, n, err := swapUserAsset(ctx, tx, userID, role, "", "", nil)
		queued = n
		return updated, err
	})
	if err != nil {
		return nil, err
	}
	if queued > 0 {
		s.deps.Storage.Deletions.Wake()
	}
	if s.deps.Identity != nil {
		s.deps.Identity.InvalidateUserSessions(userID)
	}
	return user, nil
}
