package accounts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/imageupload"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/oidc"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// syncOAuthAvatar copies a provider avatar to an account that has none. It
// skips an account that already has an avatar, downloads the URL through the
// SSRF-guarded fetcher (at most the avatar upload limit), and stores it like
// an upload, conditional on the account still having no avatar at the
// revision read first, so an avatar the user uploaded meanwhile is never
// overwritten.
//
// A non-public address and an image that is not JPEG, PNG or WebP are
// skipped and logged, not errors. Any other failure is returned; the
// sign-in that triggered the sync must not fail over it (see SyncAvatar).
func (s *Service) syncOAuthAvatar(ctx context.Context, userID, avatarURL string) error {
	if avatarURL == "" || s.deps.Avatars == nil {
		return nil
	}
	var (
		image    *string
		revision string
	)
	err := s.deps.Pool.QueryRow(ctx,
		`select image, updated_at::text from "user" where id = $1`, userID,
	).Scan(&image, &revision)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read user avatar: %w", err)
	}
	if image != nil && strings.TrimSpace(*image) != "" {
		return nil
	}

	file, err := os.CreateTemp(s.deps.TempDir, "funkbild-oauth-avatar-*")
	if err != nil {
		return fmt.Errorf("create avatar file: %w", err)
	}
	defer os.Remove(file.Name())
	_, maxBytes := s.assetLimit(storage.AssetAvatar)
	info, err := s.deps.Avatars.Fetch(ctx, avatarURL, file, maxBytes)
	if err != nil {
		file.Close()
		if errors.Is(err, oidc.ErrNonPublicAddress) {
			s.deps.Log.Warn("skipped OAuth avatar: URL resolves to a non-public address", "user", userID)
			return nil
		}
		return err
	}
	header, ok := media.ParseImageHeader(file, info.Size)
	if err := file.Close(); err != nil {
		return fmt.Errorf("write avatar file: %w", err)
	}
	if !ok {
		s.deps.Log.Warn("skipped unsupported OAuth avatar", "user", userID)
		return nil
	}
	spooled := &imageupload.File{Path: file.Name(), Size: info.Size, ContentType: header.ContentType}
	_, err = s.uploadUserAsset(ctx, userID, storage.AssetAvatar, spooled,
		&assetExpectation{CurrentURL: image, Revision: revision})
	if err != nil {
		return fmt.Errorf("oauth avatar upload: %w", err)
	}
	return nil
}

// SyncAvatar logs download failures so an OAuth sign-in can still succeed.
func (s *Service) SyncAvatar(ctx context.Context, userID, avatarURL string) {
	if err := s.syncOAuthAvatar(ctx, userID, avatarURL); err != nil {
		s.deps.Log.Warn("avatar sync failed", "user", userID, "err", err)
	}
}
