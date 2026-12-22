// Package clipsapi serves the clip resource operations of the clips tag
// outside the upload lifecycle: read, update, delete, trim, re-encode,
// reannounce, views, queue dismissal, and the upload-queue event stream.
package clipsapi

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clipops"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// HeartbeatInterval is how long an idle event stream waits before sending a
// heartbeat, and how often a stream re-checks its session.
const HeartbeatInterval = 25 * time.Second

// API holds the handlers.
type API struct {
	Pool     *pgxpool.Pool
	Sessions *auth.Sessions
	Clips    *clips.Store
	Hub      *clips.Hub
	Ops      *clipops.Service
	// Shutdown is closed when the server starts shutting down. Open event
	// streams end then; http.Server.Shutdown does not cancel the contexts
	// of requests in flight, so without it a stream would hold shutdown
	// until the grace period runs out.
	Shutdown <-chan struct{}
	// Heartbeat overrides HeartbeatInterval; zero means the default. Tests
	// set it.
	Heartbeat time.Duration
	// MaxStreams overrides MaxEventStreamsPerUser; zero means the default.
	// Tests set it.
	MaxStreams int
	Log        *slog.Logger

	viewLimit *httpx.RateLimiter
}

// Register adds the operations to r.
func (a API) Register(r *httpx.Router) {
	if a.Heartbeat <= 0 {
		a.Heartbeat = HeartbeatInterval
	}
	if a.MaxStreams <= 0 {
		a.MaxStreams = MaxEventStreamsPerUser
	}
	a.Log = a.Log.With("scope", "clips")
	a.viewLimit = httpx.NewRateLimiter(clipops.AnonymousViewWindow, clipops.AnonymousViewMax)
	// Re-encoding queues real transcode work; key authenticated routes per user.
	reEncode := httpx.NewRateLimiter(time.Minute, 10).Limit(auth.ViewerID)
	reannounce := httpx.NewRateLimiter(time.Minute, 3).Limit(auth.ViewerID)
	streams := httpx.NewConcurrencyLimiter(a.MaxStreams, eventStreamRetryAfterSec).Limit(auth.ViewerID)
	writeOrMod := httpx.Use(a.Sessions.RequireAnyPerm(auth.PermClipsWrite, auth.PermClipsModerate))
	deleteOrMod := httpx.Use(a.Sessions.RequireAnyPerm(auth.PermClipsDelete, auth.PermClipsModerate))
	writeOwn := httpx.Use(a.Sessions.RequirePerm(auth.PermClipsWrite))
	queueRead := httpx.Use(a.Sessions.RequireAnyPerm(auth.PermClipsRead, auth.PermClipsUploadDraft))
	moderate := a.Sessions.RequirePerm(auth.PermClipsModerate)
	optional := httpx.Use(a.Sessions.Optional())
	r.Handle("batchUpdateClips", http.MethodPost, "/clips/batch-update", a.batchUpdateClips, writeOrMod)
	r.Handle("batchDeleteClips", http.MethodPost, "/clips/batch-delete", a.batchDeleteClips, deleteOrMod)
	r.Handle("getClip", http.MethodGet, "/clips/{clipId}", httpx.WithUUID("clipId", a.getClip), optional)
	r.Handle("updateClip", http.MethodPatch, "/clips/{clipId}", httpx.WithUUID("clipId", a.updateClip), writeOrMod)
	r.Handle("deleteClip", http.MethodDelete, "/clips/{clipId}", httpx.WithUUID("clipId", a.deleteClip), deleteOrMod)
	r.Handle("trimClip", http.MethodPost, "/clips/{clipId}/trim", httpx.WithUUID("clipId", a.trimClip), writeOwn)
	r.Handle("reEncodeClip", http.MethodPost, "/clips/{clipId}/re-encode", httpx.WithUUID("clipId", a.reEncodeClip),
		writeOrMod, httpx.Use(reEncode))
	r.Handle("reannounceClip", http.MethodPost, "/clips/{clipId}/reannounce", httpx.WithUUID("clipId", a.reannounceClip),
		httpx.Use(moderate, reannounce))
	r.Handle("recordClipView", http.MethodPost, "/clips/{clipId}/views", httpx.WithUUID("clipId", a.recordClipView), optional)
	r.Handle("dismissClipFromQueue", http.MethodPost, "/clips/{clipId}/queue-dismissal", httpx.WithUUID("clipId", a.dismissClipFromQueue), writeOwn)
	r.Handle("getMyClipQueue", http.MethodGet, "/me/clip-queue", a.getMyClipQueue, queueRead)
	r.Handle("streamClipQueueEvents", http.MethodGet, "/me/clip-queue/events", a.streamClipQueueEvents,
		queueRead, httpx.Use(streams))
}

// clientIP keys the per-IP limiters. Peers without a usable address share
// one bucket rather than going unlimited.
func (a *API) clientIP(r *http.Request) string {
	if ip := a.Sessions.ClientIP(r); ip != "" {
		return ip
	}
	return "unknown"
}

func (a *API) getClip(w http.ResponseWriter, r *http.Request, id string) error {
	viewer, err := a.Sessions.ReadViewer(r)
	if err != nil {
		return err
	}
	// A Bearer token must be valid and able to read or upload. An upload-only
	// token reads its own clips, to follow the uploads it made.
	ownerOnly := false
	if viewer == nil && r.Header.Get("Authorization") != "" {
		data, err := a.Sessions.GetBearer(r)
		if err != nil {
			return err
		}
		if data == nil {
			return auth.UnauthorizedBearer(r)
		}
		if err := data.Require(auth.PermClipsRead, auth.PermClipsModerate, auth.PermClipsUploadDraft); err != nil {
			return err
		}
		viewer, ownerOnly = data.EffectiveUser(), true
	}
	c, decision, err := a.Clips.Get(r.Context(), id, viewer, clips.PolicyMetadata)
	if err != nil {
		return err
	}
	if ownerOnly && !decision.IsOwner {
		return httpx.NotFound()
	}
	etag := `W/"clip-` + c.ID + `-` + strconv.FormatInt(time.Time(c.UpdatedAt).UnixMicro(), 36) + `-` + strconv.FormatInt(int64(c.ViewCount), 36) + `"`
	return httpx.OKWithETag(w, r, etag, c)
}

const maxBatchClips = 100

type batchClipFailure struct {
	ClipID  string `json:"clipId"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type batchUpdateClipsRequest struct {
	ClipIDs []string                 `json:"clipIds"`
	Privacy httpx.Optional[string]   `json:"privacy"`
	GameID  httpx.Optional[string]   `json:"gameId"`
	Tags    httpx.Optional[[]string] `json:"tags"`
}

type batchUpdateClipsResponse struct {
	UpdatedIDs []string           `json:"updatedIds"`
	Failed     []batchClipFailure `json:"failed"`
}

type batchDeleteClipsRequest struct {
	ClipIDs []string `json:"clipIds"`
}

type batchDeleteClipsResponse struct {
	DeletedIDs []string           `json:"deletedIds"`
	Failed     []batchClipFailure `json:"failed"`
}

func validateBatchClipIDs(v *httpx.Validator, raw []string) []string {
	if len(raw) == 0 {
		v.Add("clipIds", "Must have at least 1 item")
		return nil
	}
	if len(raw) > maxBatchClips {
		v.Add("clipIds", "Must have at most "+strconv.Itoa(maxBatchClips)+" items")
		return nil
	}
	seen := make(map[string]struct{}, len(raw))
	ids := make([]string, 0, len(raw))
	for i, id := range raw {
		if !v.Check(httpx.IsUUID(id), "clipIds."+strconv.Itoa(i), "Expected a UUID") {
			continue
		}
		lower := strings.ToLower(id)
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		ids = append(ids, lower)
	}
	return ids
}

func batchError(clipID string, err error) batchClipFailure {
	if httpErr, ok := errors.AsType[*httpx.Error](err); ok {
		return batchClipFailure{ClipID: clipID, Code: httpErr.Code, Message: httpErr.Message}
	}
	return batchClipFailure{ClipID: clipID, Code: "internal", Message: "Unexpected error"}
}

func (a *API) batchUpdateClips(w http.ResponseWriter, r *http.Request) error {
	var body batchUpdateClipsRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	ids := validateBatchClipIDs(v, body.ClipIDs)
	patch := clips.MetadataInput{
		Privacy: body.Privacy,
		GameID:  body.GameID,
		Tags:    body.Tags,
	}
	patch.Validate(v, false)
	if err := v.Err(); err != nil {
		return err
	}
	viewer := auth.EffectiveUser(r)
	out := batchUpdateClipsResponse{
		UpdatedIDs: make([]string, 0, len(ids)),
		Failed:     []batchClipFailure{},
	}
	for _, id := range ids {
		if _, err := a.Ops.Update(r.Context(), viewer, id, patch); err != nil {
			out.Failed = append(out.Failed, batchError(id, err))
			continue
		}
		out.UpdatedIDs = append(out.UpdatedIDs, id)
	}
	return httpx.OK(w, out)
}

func (a *API) batchDeleteClips(w http.ResponseWriter, r *http.Request) error {
	var body batchDeleteClipsRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	ids := validateBatchClipIDs(v, body.ClipIDs)
	if err := v.Err(); err != nil {
		return err
	}
	viewer := auth.EffectiveUser(r)
	out := batchDeleteClipsResponse{
		DeletedIDs: make([]string, 0, len(ids)),
		Failed:     []batchClipFailure{},
	}
	for _, id := range ids {
		if err := a.Ops.Delete(r.Context(), viewer, id); err != nil {
			out.Failed = append(out.Failed, batchError(id, err))
			continue
		}
		out.DeletedIDs = append(out.DeletedIDs, id)
	}
	return httpx.OK(w, out)
}

func (a *API) getMyClipQueue(w http.ResponseWriter, r *http.Request) error {
	snapshot, err := clips.QueueSnapshot(r.Context(), a.Pool, auth.ViewerID(r))
	return httpx.OKResult(w, httpx.NewItems(snapshot), err)
}

func (a *API) updateClip(w http.ResponseWriter, r *http.Request, id string) error {
	var body clips.MetadataInput
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	c, err := a.Ops.Update(r.Context(), auth.EffectiveUser(r), id, body)
	return httpx.OKResult(w, c, err)
}

func (a *API) deleteClip(w http.ResponseWriter, r *http.Request, id string) error {
	return httpx.NoContentResult(w, a.Ops.Delete(r.Context(), auth.EffectiveUser(r), id))
}

func (a *API) trimClip(w http.ResponseWriter, r *http.Request, id string) error {
	var body clipops.TrimRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	c, err := a.Ops.Trim(r.Context(), auth.EffectiveUser(r), id, body)
	return httpx.OKResult(w, c, err)
}

func (a *API) reEncodeClip(w http.ResponseWriter, r *http.Request, id string) error {
	c, err := a.Ops.ReEncode(r.Context(), auth.EffectiveUser(r), id)
	return httpx.OKResult(w, c, err)
}

func (a *API) reannounceClip(w http.ResponseWriter, r *http.Request, id string) error {
	return httpx.NoContentResult(w, a.Ops.Reannounce(r.Context(), id))
}

func (a *API) recordClipView(w http.ResponseWriter, r *http.Request, id string) error {
	// Any session names the viewer here, a disabled account's included: the
	// account only keys the count, so each account counts once.
	data, err := a.Sessions.Get(r)
	if err != nil {
		return err
	}
	var user *auth.User
	if data != nil {
		user = data.EffectiveUser()
	}
	var cookie string
	if c, err := r.Cookie(clipops.ViewerCookie); err == nil {
		cookie = c.Value
	}
	viewer := clipops.ResolveViewer(user, cookie)
	// Counted before the access check, so a 404 still uses up the budget.
	if user == nil {
		if ok, retryAfter := a.viewLimit.Allow(a.clientIP(r)); !ok {
			return httpx.TooManyRequests(retryAfter)
		}
	}
	if err := a.Ops.RecordView(r.Context(), id, viewer); err != nil {
		return err
	}
	if viewer.CookieToSet != "" {
		http.SetCookie(w, &http.Cookie{
			Name:     clipops.ViewerCookie,
			Value:    viewer.CookieToSet,
			Path:     "/",
			MaxAge:   int(clipops.ViewerCookieMaxAge / time.Second),
			HttpOnly: true,
			Secure:   a.Sessions.Cookies().Secure,
			SameSite: http.SameSiteLaxMode,
		})
	}
	return httpx.NoContent(w)
}

func (a *API) dismissClipFromQueue(w http.ResponseWriter, r *http.Request, id string) error {
	return httpx.NoContentResult(w, a.Ops.DismissFromQueue(r.Context(), auth.ViewerID(r), id))
}
