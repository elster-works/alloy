package adminapi

import (
	"context"
	"net/http"

	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
)

// Request bodies here only shape the input; the config store validates the
// merged section, so cross-field rules see it as it would be saved.

func (a *API) getConfig(w http.ResponseWriter, r *http.Request) error {
	return httpx.OK(w, a.Config.AdminConfig())
}

// saveConfig decodes a body into Req and answers with what save returns.
func saveConfig[Req any](save func(context.Context, Req) (config.AdminConfig, error)) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var req Req
		if err := httpx.DecodeJSON(r, &req); err != nil {
			return err
		}
		out, err := save(r.Context(), req)
		return httpx.OKResult(w, out, err)
	}
}

// Both sign-in settings saves must check for lockout under the same lock as
// every user change that can remove admin access.
func saveSignInConfig[Req any](a *API, save func(context.Context, Req, config.LockoutCheck) (config.AdminConfig, error)) httpx.HandlerFunc {
	return saveConfig(func(ctx context.Context, req Req) (config.AdminConfig, error) {
		var out config.AdminConfig
		err := a.WithAdminAccess(ctx, func() error {
			var err error
			out, err = save(ctx, req, a.Lockout)
			return err
		})
		return out, err
	})
}

func (a *API) updateTranscoding(ctx context.Context, req config.TranscodingRequest) (config.AdminConfig, error) {
	return a.Config.UpdateTranscoding(ctx, req, a.TranscodingHook)
}

// transcodingCapabilities is the TranscodingCapabilities schema.
type transcodingCapabilities struct {
	FFmpegPath string               `json:"ffmpegPath"`
	Version    *string              `json:"version"`
	Jellyfin   bool                 `json:"jellyfin"`
	ProbedAt   httpx.Time           `json:"probedAt"`
	Encoders   []media.EncoderProbe `json:"encoders"`
}

// getTranscodingCapabilities probes against the configured VAAPI device;
// only refresh=true forces a new probe, any other value is ignored.
func (a *API) getTranscodingCapabilities(w http.ResponseWriter, r *http.Request) error {
	refresh := r.URL.Query().Get("refresh") == "true"
	caps, err := a.Media.ProbeCapabilities(r.Context(), a.Config.Transcoding().VAAPIDevice, refresh)
	if err != nil {
		return err
	}
	encoders := caps.Encoders
	if encoders == nil {
		encoders = []media.EncoderProbe{}
	}
	return httpx.OK(w, transcodingCapabilities{
		FFmpegPath: caps.FFmpegPath,
		Version:    caps.Version,
		Jellyfin:   caps.Jellyfin,
		ProbedAt:   httpx.Time(caps.ProbedAt),
		Encoders:   encoders,
	})
}
