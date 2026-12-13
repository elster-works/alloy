package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/media"
	"github.com/zekurio/alloy/server/internal/storage"
)

// StorageUsage is the StorageUsage schema.
type StorageUsage struct {
	UsedBytes  int64  `json:"usedBytes"`
	QuotaBytes *int64 `json:"quotaBytes"`
}

// StorageUsage reads the bytes counted against the user's quota. quota is
// the quota on the session's user row.
func (s *Service) StorageUsage(ctx context.Context, userID string, quota *int64) (StorageUsage, error) {
	used, err := storage.SourceStorageUsedBytes(ctx, s.pool, userID)
	if err != nil {
		return StorageUsage{}, err
	}
	return StorageUsage{UsedBytes: used, QuotaBytes: quota}, nil
}

// DeletedClips is the DeleteMyClipsResponse schema.
type DeletedClips struct {
	Deleted int  `json:"deleted"`
	HasMore bool `json:"hasMore"`
}

// DeleteClips deletes up to limit of the user's clips, oldest first, one
// after another through ClipDeleter. A clip deleted concurrently by someone
// else still counts. HasMore says whether more clips existed beyond the
// batch when it started.
func (s *Service) DeleteClips(ctx context.Context, userID string, limit int) (DeletedClips, error) {
	rows, err := s.pool.Query(ctx,
		`select id from clip where author_id = $1 order by created_at, id limit $2`, userID, limit+1)
	if err != nil {
		return DeletedClips{}, fmt.Errorf("select clips: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return DeletedClips{}, fmt.Errorf("select clips: %w", err)
	}
	batch := ids[:min(limit, len(ids))]
	for _, id := range batch {
		if _, err := s.clips.DeleteClipRowAndAssets(ctx, id); err != nil {
			return DeletedClips{}, fmt.Errorf("delete clip %s: %w", id, err)
		}
	}
	return DeletedClips{Deleted: len(batch), HasMore: len(ids) > limit}, nil
}

// archiveEntry is one clip in the archive listing.
type archiveEntry struct {
	id, title         string
	sourceKey         *string
	sourceContentType *string
}

// WriteClipsArchive streams a zip of the source file of every clip the user
// authored, any status or privacy, oldest first, into w. Entries are stored
// uncompressed with ZIP64 data descriptors, so the archive is written as the
// files are read, through one small buffer. Entry names are NNN-<title>.<ext>
// where NNN is the clip's position in the full list; a clip without a
// stored source, or whose object is missing, is skipped and leaves a gap.
//
// It stops at the first failed write (the client went away) or when ctx
// ends; the archive is then truncated, and the error is returned for the
// log.
func (s *Service) WriteClipsArchive(ctx context.Context, userID string, w io.Writer) error {
	rows, err := s.pool.Query(ctx,
		`select id, title, source_key, source_content_type from clip
		 where author_id = $1 order by created_at, id`, userID)
	if err != nil {
		return fmt.Errorf("select clips: %w", err)
	}
	entries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (archiveEntry, error) {
		var e archiveEntry
		err := row.Scan(&e.id, &e.title, &e.sourceKey, &e.sourceContentType)
		return e, err
	})
	if err != nil {
		return fmt.Errorf("select clips: %w", err)
	}

	zw := newZipStream(w)
	for i, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.sourceKey == nil || *entry.sourceKey == "" {
			continue
		}
		object, err := s.storage.ForClipKey(*entry.sourceKey).Open(*entry.sourceKey)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("open clip %s source: %w", entry.id, err)
		}
		name := fmt.Sprintf("%03d-%s", i+1, ArchiveEntryName(entry.id, entry.title, deref(entry.sourceContentType)))
		err = zw.writeEntry(name, contextReader{ctx: ctx, r: object.File})
		object.File.Close()
		if err != nil {
			return err
		}
	}
	return zw.close()
}

// ArchiveEntryName is <title>.<ext> for one clip, before the position
// prefix: the trimmed title with each run of / \ ? % * : | " < > replaced by
// a single "-", the clip id for an empty title, and the extension of the
// source content type.
func ArchiveEntryName(clipID, title, contentType string) string {
	base := replaceUnsafeRuns(strings.TrimSpace(title))
	if base == "" {
		base = clipID
	}
	return base + cmp.Or(media.SourceExtension(contentType), ".bin")
}

func replaceUnsafeRuns(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inRun := false
	for _, r := range s {
		if strings.ContainsRune(`/\?%*:|"<>`, r) {
			if !inRun {
				b.WriteByte('-')
			}
			inRun = true
			continue
		}
		inRun = false
		b.WriteRune(r)
	}
	return b.String()
}

// ArchiveFilename is the download name for the archive on a UTC date.
func ArchiveFilename(date string) string {
	return "alloy-clips-" + date + ".zip"
}

// contextReader stops a copy once ctx ends, between reads.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
