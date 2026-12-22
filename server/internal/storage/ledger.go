package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elster-works/funkbild/server/internal/db"
)

const (
	retryBase = 5 * time.Second
	retryMax  = time.Hour
	// LiveReferenceRecheck is how long a deletion waits after finding its
	// object still referenced.
	LiveReferenceRecheck = 5 * time.Minute
)

// Source types the deletion logic itself branches on.
const (
	// SourcePrewrite marks a reservation made before an object's bytes are
	// written. A row that comes to point at the object fulfils it.
	SourcePrewrite = "storage-prewrite"
	// SourceMediaRun marks an intent produced by a media run; that run's
	// own hold on the clip does not block it.
	SourceMediaRun = "media-run"
)

// DeletionSource says who asked for a deletion. ID "" means none.
type DeletionSource struct {
	Type string
	ID   string
}

// DeletionInput is a durable intent to remove one physical object.
type DeletionInput struct {
	Namespace Namespace
	Key       string
	// AbortUpload also removes resumable-upload state, which can outlive
	// the published object, before the ordinary object delete.
	AbortUpload bool
	Reason      string
	Source      DeletionSource
	// RunAt delays the first attempt; zero means now.
	RunAt time.Time
}

// ErrInvalidDeletion is returned for a deletion intent that fails
// validation.
var ErrInvalidDeletion = errors.New("invalid storage deletion")

type validDeletion struct {
	namespace   string
	key         string
	abortUpload bool
	reason      string
	sourceType  string
	sourceID    *string
	runAt       time.Time
}

func validateDeletion(input DeletionInput, now time.Time) (validDeletion, error) {
	if !input.Namespace.valid() {
		return validDeletion{}, fmt.Errorf("%w: unknown namespace %q", ErrInvalidDeletion, input.Namespace)
	}
	if err := ValidateKey(input.Key); err != nil {
		return validDeletion{}, fmt.Errorf("%w: %w", ErrInvalidDeletion, err)
	}
	reason, err := boundedLabel(input.Reason, "reason", 500)
	if err != nil {
		return validDeletion{}, err
	}
	sourceType, err := boundedLabel(input.Source.Type, "source type", 100)
	if err != nil {
		return validDeletion{}, err
	}
	var sourceID *string
	if input.Source.ID != "" {
		id, err := boundedLabel(input.Source.ID, "source id", 500)
		if err != nil {
			return validDeletion{}, err
		}
		sourceID = &id
	}
	runAt := input.RunAt
	if runAt.IsZero() {
		runAt = now
	}
	return validDeletion{
		namespace:   string(input.Namespace),
		key:         input.Key,
		abortUpload: input.AbortUpload,
		reason:      reason,
		sourceType:  sourceType,
		sourceID:    sourceID,
		runAt:       runAt,
	}, nil
}

func boundedLabel(value, label string, limit int) (string, error) {
	trimmed := strings.TrimSpace(value)
	if n := utf8.RuneCountInString(trimmed); n == 0 || n > limit {
		return "", fmt.Errorf("%w: %s must be between 1 and %d characters", ErrInvalidDeletion, label, limit)
	}
	return trimmed, nil
}

// retryAt is when a deletion that failed after previousAttempts earlier
// failures is tried again: exponential from 5 s, capped at one hour, and
// never terminal.
func retryAt(previousAttempts int, attemptedAt time.Time) time.Time {
	exponent := min(max(0, previousAttempts), 10)
	delay := min(retryBase<<exponent, retryMax)
	return attemptedAt.Add(delay)
}

// The namespace/key pair is the identity, which makes producer retries
// idempotent. When two cleanup paths find the same object, the merge keeps
// the stronger semantics (abort_upload is sticky) and the earliest deadline,
// and advances the revision so a worker that inspected the older intent can
// no longer complete or defer it.
const enqueueSQL = `
insert into storage_deletion as d
	(namespace, storage_key, abort_upload, reason, source_type, source_id, next_attempt_at, updated_at)
select i.namespace, i.storage_key, i.abort_upload, i.reason, i.source_type, i.source_id, i.run_at, $8
from unnest($1::text[], $2::text[], $3::bool[], $4::text[], $5::text[], $6::text[], $7::timestamptz[])
	as i(namespace, storage_key, abort_upload, reason, source_type, source_id, run_at)
on conflict (namespace, storage_key) do update set
	abort_upload = d.abort_upload or excluded.abort_upload,
	reason = excluded.reason,
	source_type = excluded.source_type,
	source_id = excluded.source_id,
	next_attempt_at = least(d.next_attempt_at, excluded.next_attempt_at),
	revision = d.revision + 1,
	updated_at = excluded.updated_at
returning id`

// EnqueueDeletion records one deletion intent through q and returns its row
// id. Call it in the same transaction that removes the object's last
// reference, then wake the deletion worker after the commit; the worker's
// periodic pass is only a backstop.
func EnqueueDeletion(ctx context.Context, q db.Querier, input DeletionInput) (string, error) {
	ids, err := enqueue(ctx, q, []DeletionInput{input})
	if err != nil {
		return "", err
	}
	return ids[0], nil
}

// EnqueueDeletions records several intents in one statement. Intents for the
// same object are merged first, the way consecutive upserts would merge
// them. Like EnqueueDeletion it does not wake the worker.
func EnqueueDeletions(ctx context.Context, q db.Querier, inputs []DeletionInput) error {
	_, err := enqueue(ctx, q, inputs)
	return err
}

func enqueue(ctx context.Context, q db.Querier, inputs []DeletionInput) ([]string, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	now := time.Now()
	merged := make([]validDeletion, 0, len(inputs))
	index := make(map[string]int, len(inputs))
	for _, input := range inputs {
		v, err := validateDeletion(input, now)
		if err != nil {
			return nil, err
		}
		identity := v.namespace + "\x00" + v.key
		if i, ok := index[identity]; ok {
			prev := merged[i]
			v.abortUpload = v.abortUpload || prev.abortUpload
			if prev.runAt.Before(v.runAt) {
				v.runAt = prev.runAt
			}
			merged[i] = v
			continue
		}
		index[identity] = len(merged)
		merged = append(merged, v)
	}

	n := len(merged)
	namespaces, keys := make([]string, n), make([]string, n)
	aborts := make([]bool, n)
	reasons, sourceTypes := make([]string, n), make([]string, n)
	sourceIDs := make([]*string, n)
	runAts := make([]time.Time, n)
	for i, v := range merged {
		namespaces[i], keys[i], aborts[i] = v.namespace, v.key, v.abortUpload
		reasons[i], sourceTypes[i], sourceIDs[i], runAts[i] = v.reason, v.sourceType, v.sourceID, v.runAt
	}
	ids := make([]string, 0, n)
	var id string
	err := db.ForEach(ctx, q, []any{&id}, func() {
		ids = append(ids, id)
	}, enqueueSQL, namespaces, keys, aborts, reasons, sourceTypes, sourceIDs, runAts, now)
	if err != nil {
		return nil, fmt.Errorf("enqueue storage deletion: %w", err)
	}
	if len(ids) != n {
		return nil, errors.New("could not enqueue storage deletion")
	}
	return ids, nil
}

// ObjectRef names one object in one store.
type ObjectRef struct {
	Namespace Namespace
	Key       string
}

// CancelDeletions removes the pending intents for several objects in one
// statement.
func CancelDeletions(ctx context.Context, q db.Querier, objects []ObjectRef) error {
	if len(objects) == 0 {
		return nil
	}
	namespaces, keys := make([]string, len(objects)), make([]string, len(objects))
	for i, object := range objects {
		if err := ValidateKey(object.Key); err != nil {
			return err
		}
		namespaces[i], keys[i] = string(object.Namespace), object.Key
	}
	_, err := q.Exec(ctx,
		`delete from storage_deletion d
		 using unnest($1::text[], $2::text[]) as o(namespace, storage_key)
		 where d.namespace = o.namespace and d.storage_key = o.storage_key`,
		namespaces, keys)
	if err != nil {
		return fmt.Errorf("cancel storage deletion: %w", err)
	}
	return nil
}

// ---- Producers: which objects lose their owner when a row changes. ----

// ClipDeletionSnapshot is the storage a clip row owns at the moment it is
// deleted.
type ClipDeletionSnapshot struct {
	ClipID        string
	SourceKey     string // "" means none, for every key field
	WaveformKey   string
	CutKey        string
	ThumbKey      string
	RenditionKeys []string
	// StoredObjects is everything found in the clip's storage folders,
	// attached or not.
	StoredObjects []ObjectRef
}

// ClipDeletionIntents classifies every object whose ownership disappears
// with a clip row.
func ClipDeletionIntents(snapshot ClipDeletionSnapshot) []DeletionInput {
	source := DeletionSource{Type: "clip", ID: snapshot.ClipID}
	var intents []DeletionInput
	add := func(namespace Namespace, key string) {
		if key != "" {
			intents = append(intents, DeletionInput{Namespace: namespace, Key: key, Reason: "clip deleted", Source: source})
		}
	}
	add(NamespaceClips, snapshot.SourceKey)
	add(NamespaceClips, snapshot.WaveformKey)
	add(NamespaceClips, snapshot.CutKey)
	for _, key := range snapshot.RenditionKeys {
		add(NamespaceClips, key)
	}
	add(NamespaceThumbnails, snapshot.ThumbKey)
	for _, object := range snapshot.StoredObjects {
		add(object.Namespace, object.Key)
	}
	return dedupeIntents(intents)
}

// StagedUploadDeletionIntent removes an upload's object and its staged
// parts.
func StagedUploadDeletionIntent(key, reason string, source DeletionSource) DeletionInput {
	return DeletionInput{Namespace: NamespaceClips, Key: key, AbortUpload: true, Reason: reason, Source: source}
}

// PrewriteDeletionIntent is the reservation for an object about to be
// written by attempt attemptID. reason "" means "pending upload".
func PrewriteDeletionIntent(namespace Namespace, key, attemptID, reason string) DeletionInput {
	if reason == "" {
		reason = "pending upload"
	}
	return DeletionInput{
		Namespace: namespace,
		Key:       key,
		Reason:    reason,
		Source:    DeletionSource{Type: SourcePrewrite, ID: attemptID},
	}
}

// PrewriteAssetDeletionIntent is PrewriteDeletionIntent for the assets store;
// reason "" means "pending asset upload".
func PrewriteAssetDeletionIntent(key, attemptID, reason string) DeletionInput {
	if reason == "" {
		reason = "pending asset upload"
	}
	return PrewriteDeletionIntent(NamespaceAssets, key, attemptID, reason)
}

// MediaAssetDeletionIntents claims clip media objects (in clips or
// thumbnails, by key shape) except those in retained, compared without case.
// Empty keys are skipped.
func MediaAssetDeletionIntents(keys, retained []string, reason string, source DeletionSource) []DeletionInput {
	keep := make(map[string]bool, len(retained))
	for _, key := range retained {
		if key != "" {
			keep[strings.ToLower(key)] = true
		}
	}
	var intents []DeletionInput
	for _, key := range keys {
		if key == "" || keep[strings.ToLower(key)] {
			continue
		}
		intents = append(intents, DeletionInput{Namespace: ClipKeyNamespace(key), Key: key, Reason: reason, Source: source})
	}
	return dedupeIntents(intents)
}

// ManagedAssetDeletion describes an asset URL being replaced or cleared.
type ManagedAssetDeletion struct {
	Role        AssetRole
	PreviousURL string // "" means none
	RetainedKey string // "" means none
	Reason      string
	Source      DeletionSource
}

// ManagedAssetDeletionIntents yields the intent for the versioned asset
// object PreviousURL names, unless it is RetainedKey. URLs outside
// pathPrefix (UserAssetPathPrefix or GameAssetPathPrefix), keys of another
// owner or role, and keys that are not <role>-<32 hex>.webp yield none.
func ManagedAssetDeletionIntents(pathPrefix, ownerID string, input ManagedAssetDeletion) []DeletionInput {
	key, ok := managedAssetKey(input.PreviousURL, pathPrefix, ownerID, input.Role)
	if !ok || (input.RetainedKey != "" && strings.EqualFold(key, input.RetainedKey)) {
		return nil
	}
	return []DeletionInput{{Namespace: NamespaceAssets, Key: key, Reason: input.Reason, Source: input.Source}}
}

func managedAssetKey(publicURL, pathPrefix, ownerID string, role AssetRole) (string, bool) {
	if publicURL == "" {
		return "", false
	}
	base, _, _ := strings.Cut(publicURL, "?")
	key, ok := strings.CutPrefix(base, pathPrefix)
	if !ok {
		return "", false
	}
	roleBase := strings.ToLower(AssetRoleKeyBase(ownerID, role)) + "-"
	rest, ok := strings.CutPrefix(strings.ToLower(key), roleBase)
	if !ok {
		return "", false
	}
	version, ok := strings.CutSuffix(rest, ".webp")
	if !ok || !isHex(version, 32) {
		return "", false
	}
	return key, true
}

// PosterDeletionIntents settles a poster replacement: an accepted poster
// displaces the previous one, a rejected one is itself discarded.
func PosterDeletionIntents(previousKey, uploadedKey string, accepted bool, attemptID string) []DeletionInput {
	source := DeletionSource{Type: "poster-request", ID: attemptID}
	if accepted {
		return MediaAssetDeletionIntents([]string{previousKey}, []string{uploadedKey}, "poster replaced", source)
	}
	return MediaAssetDeletionIntents([]string{uploadedKey}, nil, "poster update rejected", source)
}

// dedupeIntents keeps one intent per object, the last one given, in the
// position of the first.
func dedupeIntents(intents []DeletionInput) []DeletionInput {
	index := make(map[string]int, len(intents))
	out := intents[:0:0]
	for _, intent := range intents {
		identity := string(intent.Namespace) + "\x00" + intent.Key
		if i, ok := index[identity]; ok {
			out[i] = intent
			continue
		}
		index[identity] = len(out)
		out = append(out, intent)
	}
	return out
}
