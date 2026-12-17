// Package clipops changes clips after they exist: metadata updates, trims,
// re-encodes, deletion, views, webhook re-announcements and upload-queue
// dismissal. Reads stay in internal/clips; the upload lifecycle (create,
// upload, finalize) and the clip deletion itself live in internal/uploads.
//
// Every operation that answers with a clip returns it through clips.Load,
// after its own transaction commits, and publishes a queue event to the
// author's open streams.
package clipops

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/games"
	"github.com/zekurio/alloy/server/internal/storage"
	"github.com/zekurio/alloy/server/internal/uploads"
	"github.com/zekurio/alloy/server/internal/webhooks"
)

// Service runs the clip operations. It is safe for concurrent use.
type Service struct {
	Pool     *pgxpool.Pool
	Storage  *storage.Storage
	Games    *games.Service
	Hub      *clips.Hub
	Media    uploads.MediaQueue
	Uploads  *uploads.Service
	Webhooks webhooks.Publisher

	// views gathers counted views until the next flush (viewcounts.go).
	views viewCounts
}

// publishUpsert sends the clip to its author's queue streams. Callers fire
// and forget, so the request's cancellation must not cut the read short.
func (s *Service) publishUpsert(ctx context.Context, authorID, clipID string) {
	s.Hub.PublishUpsert(context.WithoutCancel(ctx), authorID, clipID)
}

// updatedClip publishes the committed change and reads the response.
func (s *Service) updatedClip(ctx context.Context, authorID, clipID string) (*clips.Clip, error) {
	s.publishUpsert(ctx, authorID, clipID)
	return clips.LoadUpdated(ctx, s.Pool, clipID)
}
