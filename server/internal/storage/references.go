package storage

import (
	"context"
	"fmt"

	"github.com/elster-works/funkbild/server/internal/db"
)

// reference is what keeps an object: a row that points at it, or a media run
// on its clip that may still attach it. A prewrite reservation is fulfilled
// by a row but has to wait out a run.
type reference int

const (
	referenceNone reference = iota
	referenceRow
	referenceRun
)

// Key comparisons are case-insensitive: a case alias counts as a reference,
// which keeps the same physical object safe on case-insensitive
// filesystems, while the ledger keeps the exact key so a case-sensitive one
// removes the object that was actually minted.
//
// The clip run check is $2/$3: the clip that owns the key's folder holds an
// encode run, and that run is not the one that produced the intent.
//
// A run attaches objects and gives up its clip in one transaction. The run
// and the rows are read by one statement, which sees one snapshot, so it
// observes either the run or the attachment and never neither.
const clipReferenceSQL = `
select
	exists (select 1 from clip where source_key is not null and lower(source_key) = lower($1))
	or exists (select 1 from clip where waveform_key is not null and lower(waveform_key) = lower($1))
	or exists (select 1 from clip where cut_key is not null and lower(cut_key) = lower($1))
	or exists (select 1 from clip_rendition where lower(storage_key) = lower($1))
	or exists (select 1 from upload_ticket where lower(storage_key) = lower($1)),
	exists (select 1 from clip where id = $2::uuid and encode_run_id is not null
		and ($3::text is null or encode_run_id::text <> $3))`

// A resized variant lives exactly as long as the thumbnail it was made from,
// which is the key clip rows point at; the caller passes that key.
const thumbnailReferenceSQL = `
select
	exists (select 1 from clip where thumb_key is not null and lower(thumb_key) = lower($1)),
	exists (select 1 from clip where id = $2::uuid and encode_run_id is not null
		and ($3::text is null or encode_run_id::text <> $3))`

// Internal asset URLs carry only a cache-busting query, so the base path is
// compared exactly; a substring or pattern match could hit external URLs.
const assetReferenceSQL = `
select
	exists (select 1 from "user" where image is not null and lower(split_part(coalesce(image, ''), '?', 1)) = lower($1))
	or exists (select 1 from "user" where banner is not null and lower(split_part(coalesce(banner, ''), '?', 1)) = lower($1))
	or exists (select 1 from game where hero_url is not null and lower(split_part(coalesce(hero_url, ''), '?', 1)) = lower($2))
	or exists (select 1 from game where grid_url is not null and lower(split_part(coalesce(grid_url, ''), '?', 1)) = lower($2))
	or exists (select 1 from game where logo_url is not null and lower(split_part(coalesce(logo_url, ''), '?', 1)) = lower($2))
	or exists (select 1 from game where icon_url is not null and lower(split_part(coalesce(icon_url, ''), '?', 1)) = lower($2))`

// checkReference looks up what still owns an object before it is deleted.
// Enqueueing and removing the last reference share a transaction, so a row
// found here was written after the intent. Writers must use versioned keys
// or coordinate key reuse with the deletion worker: this check cannot stop a
// write that happens after it.
func checkReference(ctx context.Context, q db.Querier, namespace Namespace, key string, source DeletionSource) (reference, error) {
	var (
		row, run bool
		err      error
	)
	switch namespace {
	case NamespaceClips:
		owner, runSource := runArgs(key, source)
		err = q.QueryRow(ctx, clipReferenceSQL, key, owner, runSource).Scan(&row, &run)
	case NamespaceThumbnails:
		thumbKey := key
		if base, ok := ThumbnailVariantBase(key); ok {
			thumbKey = base
		}
		owner, runSource := runArgs(thumbKey, source)
		err = q.QueryRow(ctx, thumbnailReferenceSQL, thumbKey, owner, runSource).Scan(&row, &run)
	case NamespaceAssets:
		err = q.QueryRow(ctx, assetReferenceSQL, UserAssetPathPrefix+key, GameAssetPathPrefix+key).Scan(&row)
	default:
		return referenceNone, fmt.Errorf("unknown storage namespace %q", namespace)
	}
	if err != nil {
		return referenceNone, fmt.Errorf("check storage references: %w", err)
	}
	switch {
	case row:
		return referenceRow, nil
	case run:
		return referenceRun, nil
	}
	return referenceNone, nil
}

// runArgs returns the clip that owns key's folder (nil when the key is not a
// single-file clip object) and the run that produced the intent (nil unless
// a media run did). Run ids come from the uuid column and are lowercase.
func runArgs(key string, source DeletionSource) (owner, runSource *string) {
	if id, ok := clipKeyClipID(key); ok {
		owner = &id
	}
	if source.Type == SourceMediaRun && source.ID != "" {
		id := source.ID
		runSource = &id
	}
	return owner, runSource
}
