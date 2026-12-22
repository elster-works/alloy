// Package uploadsapi serves the clip upload lifecycle of the clips tag:
// createClip, the part/complete/cancel protocol, finalize, discard, fail, and
// the two in-request media edits (screenshot replacement and poster pick).
package uploadsapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/uploads"
)

// API serves the upload operations.
type API struct {
	Sessions *auth.Sessions
	Uploads  *uploads.Service
}

// Register adds the operations to r.
func (a API) Register(r *httpx.Router) {
	requireWrite := a.Sessions.RequirePerm(auth.PermClipsWrite)
	requireUpload := a.Sessions.RequirePerm(auth.PermClipsUploadDraft)
	// Each creation reserves quota and stages a new upload until expiry.
	byUser := httpx.NewRateLimiter(10*time.Minute, 120).Limit(auth.ViewerID)
	// Poster grabs run ffmpeg in the request, with a separate server-wide ceiling.
	posterByUser := httpx.NewRateLimiter(time.Minute, 20).Limit(auth.ViewerID)

	r.Handle("createClip", "POST", "/clips", a.createClip, httpx.Use(requireUpload, byUser))
	// Parts are raw bodies of up to one part size; the storage write bounds
	// the read to the part's exact size, and this caps the route as a whole.
	r.Handle("uploadClipPart", "PUT", "/clips/{clipId}/upload/parts/{partNumber}", httpx.WithUUID("clipId", a.uploadPart),
		httpx.Use(requireUpload), httpx.MaxBody(storage.UploadPartSize+1))
	r.Handle("completeClipUpload", "POST", "/clips/{clipId}/upload/complete", httpx.WithUUID("clipId", a.completeUpload), httpx.Use(requireUpload))
	r.Handle("getClipUploadStatus", "GET", "/clips/{clipId}/upload", httpx.WithUUID("clipId", a.getUploadStatus), httpx.Use(requireUpload))
	r.Handle("cancelClipUpload", "DELETE", "/clips/{clipId}/upload", httpx.WithUUID("clipId", a.cancelUpload), httpx.Use(requireUpload))
	r.Handle("finalizeClip", "POST", "/clips/{clipId}/finalize", httpx.WithUUID("clipId", a.finalize), httpx.Use(requireUpload))
	r.Handle("discardClipUpload", "POST", "/clips/{clipId}/discard", httpx.WithUUID("clipId", a.discard), httpx.Use(requireUpload))
	r.Handle("failClipUpload", "POST", "/clips/{clipId}/fail", httpx.WithUUID("clipId", a.fail), httpx.Use(requireUpload))
	// The screenshot limit is an admin setting, so the body is bounded at
	// request time by the handler rather than by a fixed route limit.
	r.Handle("replaceClipImage", "PUT", "/clips/{clipId}/image", httpx.WithUUID("clipId", a.replaceImage),
		httpx.Use(requireWrite), httpx.MaxBody(0))
	r.Handle("setClipPoster", "POST", "/clips/{clipId}/poster", httpx.WithUUID("clipId", a.setPoster), httpx.Use(requireWrite, posterByUser))
}

func (a *API) createClip(w http.ResponseWriter, r *http.Request) error {
	var body uploads.InitiateRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	result, err := a.Uploads.Initiate(r.Context(), auth.ViewerID(r), &body, uploads.InitiateOptions{
		PrivateOnly: !auth.EffectivePerms(r).Has(auth.PermClipsUpload),
	})
	if err != nil {
		return err
	}
	if result.Reused {
		return httpx.OK(w, result)
	}
	return httpx.Created(w, result)
}

func (a *API) uploadPart(w http.ResponseWriter, r *http.Request, clipID string) error {
	partNumber, err := strconv.ParseInt(r.PathValue("partNumber"), 10, 64)
	if err != nil || partNumber < 1 || partNumber > 1<<53-1 {
		return httpx.ValidationFailed("path parameters", httpx.Issue{Path: "partNumber", Message: "Expected a positive integer"})
	}
	var body = r.Body
	if body == http.NoBody {
		body = nil
	}
	return httpx.NoContentResult(w, a.Uploads.WritePart(r.Context(), clipID, auth.ViewerID(r), partNumber, r.ContentLength, body))
}

func (a *API) completeUpload(w http.ResponseWriter, r *http.Request, clipID string) error {
	return httpx.NoContentResult(w, a.Uploads.CompleteUpload(r.Context(), clipID, auth.ViewerID(r)))
}

func (a *API) getUploadStatus(w http.ResponseWriter, r *http.Request, clipID string) error {
	status, err := a.Uploads.GetUploadStatus(r.Context(), clipID, auth.ViewerID(r))
	return httpx.OKResult(w, status, err)
}

func (a *API) cancelUpload(w http.ResponseWriter, r *http.Request, clipID string) error {
	return httpx.NoContentResult(w, a.Uploads.CancelUpload(r.Context(), clipID, auth.ViewerID(r)))
}

func (a *API) finalize(w http.ResponseWriter, r *http.Request, clipID string) error {
	clip, err := a.Uploads.Finalize(r.Context(), clipID, auth.EffectiveUser(r))
	return httpx.OKResult(w, clip, err)
}

func (a *API) discard(w http.ResponseWriter, r *http.Request, clipID string) error {
	return httpx.NoContentResult(w, a.Uploads.Discard(r.Context(), clipID, auth.EffectiveUser(r)))
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, clipID string) error {
	return httpx.NoContentResult(w, a.Uploads.Fail(r.Context(), clipID, auth.EffectiveUser(r)))
}

func (a *API) replaceImage(w http.ResponseWriter, r *http.Request, clipID string) error {
	q := httpx.NewQuery(r)
	sourceVersion := q.Required("sourceVersion")
	q.Check(len(sourceVersion) <= 128, "sourceVersion", "Must be at most 128 characters")
	if err := q.Err(); err != nil {
		return err
	}
	var body = r.Body
	if body == http.NoBody {
		body = nil
	}
	clip, err := a.Uploads.ReplaceImage(r.Context(), clipID, auth.EffectiveUser(r), uploads.ImageEdit{
		SourceVersion: sourceVersion,
		ContentType:   r.Header.Get("Content-Type"),
		ContentLength: r.ContentLength,
		Body:          body,
	})
	return httpx.OKResult(w, clip, err)
}

type posterRequest struct {
	TimeMs httpx.Optional[int64] `json:"timeMs"`
}

func (a *API) setPoster(w http.ResponseWriter, r *http.Request, clipID string) error {
	var body posterRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	if v.Check(body.TimeMs.Set && !body.TimeMs.Null, "timeMs", "Required") {
		v.Check(body.TimeMs.Value >= 0, "timeMs", "Must be at least 0")
	}
	if err := v.Err(); err != nil {
		return err
	}
	clip, err := a.Uploads.SetPoster(r.Context(), clipID, auth.EffectiveUser(r), body.TimeMs.Value)
	return httpx.OKResult(w, clip, err)
}
