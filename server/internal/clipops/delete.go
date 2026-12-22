package clipops

import (
	"context"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
)

// Delete deletes a clip as its author or an admin, in any status. A clip
// deleted concurrently by someone else counts as deleted. The deletion
// itself is uploads.Service.DeleteClipRowAndAssets.
func (s *Service) Delete(ctx context.Context, viewer *auth.User, clipID string) error {
	if _, err := clips.LoadMutable(ctx, s.Pool, clipID, viewer, clips.MutationRule{AllowAdmin: true}); err != nil {
		return err
	}
	_, err := s.Uploads.DeleteClipRowAndAssets(ctx, clipID)
	return err
}
