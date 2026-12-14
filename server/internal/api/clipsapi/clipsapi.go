// Package clipsapi serves the clip resource operations of the clips tag
// outside the upload lifecycle: read, update, delete, trim, re-encode,
// reannounce, views, queue dismissal, and the upload-queue event stream.
package clipsapi

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/clipops"
	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/httpx"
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
	// Re-encoding queues real transcode work.
	reEncode := httpx.NewRateLimiter(time.Minute, 10).Limit(a.clientIP)
	reannounce := httpx.NewRateLimiter(time.Minute, 3).Limit(a.clientIP)
	streams := httpx.NewConcurrencyLimiter(a.MaxStreams, eventStreamRetryAfterSec).Limit(auth.ViewerID)
	require := httpx.Use(a.Sessions.Require())
	r.Handle("getClip", http.MethodGet, "/clips/{clipId}", httpx.WithUUID("clipId", a.getClip))
	r.Handle("updateClip", http.MethodPatch, "/clips/{clipId}", httpx.WithUUID("clipId", a.updateClip), require)
	r.Handle("deleteClip", http.MethodDelete, "/clips/{clipId}", httpx.WithUUID("clipId", a.deleteClip), require)
	r.Handle("trimClip", http.MethodPost, "/clips/{clipId}/trim", httpx.WithUUID("clipId", a.trimClip), require)
	r.Handle("reEncodeClip", http.MethodPost, "/clips/{clipId}/re-encode", httpx.WithUUID("clipId", a.reEncodeClip),
		require, httpx.Use(reEncode))
	r.Handle("reannounceClip", http.MethodPost, "/clips/{clipId}/reannounce", httpx.WithUUID("clipId", a.reannounceClip),
		httpx.Use(a.Sessions.RequireAdmin(), reannounce))
	r.Handle("recordClipView", http.MethodPost, "/clips/{clipId}/views", httpx.WithUUID("clipId", a.recordClipView))
	r.Handle("dismissClipFromQueue", http.MethodPost, "/clips/{clipId}/queue-dismissal", httpx.WithUUID("clipId", a.dismissClipFromQueue), require)
	r.Handle("streamClipQueueEvents", http.MethodGet, "/me/clip-queue/events", a.streamClipQueueEvents,
		require, httpx.Use(streams))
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
	viewer, err := a.Sessions.User(r)
	if err != nil {
		return err
	}
	c, _, err := a.Clips.Get(r.Context(), id, viewer, clips.PolicyMetadata)
	return httpx.OKResult(w, c, err)
}

func (a *API) updateClip(w http.ResponseWriter, r *http.Request, id string) error {
	var body clips.MetadataInput
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	c, err := a.Ops.Update(r.Context(), &auth.Viewer(r).User, id, body)
	return httpx.OKResult(w, c, err)
}

func (a *API) deleteClip(w http.ResponseWriter, r *http.Request, id string) error {
	return httpx.NoContentResult(w, a.Ops.Delete(r.Context(), &auth.Viewer(r).User, id))
}

func (a *API) trimClip(w http.ResponseWriter, r *http.Request, id string) error {
	var body clipops.TrimRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	c, err := a.Ops.Trim(r.Context(), &auth.Viewer(r).User, id, body)
	return httpx.OKResult(w, c, err)
}

func (a *API) reEncodeClip(w http.ResponseWriter, r *http.Request, id string) error {
	c, err := a.Ops.ReEncode(r.Context(), &auth.Viewer(r).User, id)
	return httpx.OKResult(w, c, err)
}

func (a *API) reannounceClip(w http.ResponseWriter, r *http.Request, id string) error {
	return httpx.NoContentResult(w, a.Ops.Reannounce(r.Context(), id))
}

func (a *API) recordClipView(w http.ResponseWriter, r *http.Request, id string) error {
	user, err := a.Sessions.User(r)
	if err != nil {
		return err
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
