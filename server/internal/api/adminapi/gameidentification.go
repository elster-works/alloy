package adminapi

import (
	"cmp"
	"errors"
	"net/http"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/ml"
)

// States of the GameIdentificationStatus schema.
const (
	identificationDisabled     = "disabled"
	identificationUnconfigured = "unconfigured"
	identificationUnreachable  = "unreachable"
	identificationDownloading  = "downloading"
	identificationCached       = "cached"
	identificationReady        = "ready"
	identificationFailed       = "failed"
)

// gameIdentificationStatus is the GameIdentificationStatus schema.
type gameIdentificationStatus struct {
	State          string                       `json:"state"`
	Model          string                       `json:"model"`
	ServiceVersion *string                      `json:"serviceVersion"`
	Message        *string                      `json:"message"`
	ModelInfo      *gameIdentificationModelInfo `json:"modelInfo"`
}

// gameIdentificationModelInfo is the GameIdentificationModelInfo schema.
type gameIdentificationModelInfo struct {
	Name      string      `json:"name"`
	Classes   int         `json:"classes"`
	TrainedAt *httpx.Time `json:"trainedAt"`
}

// getGameIdentificationStatus asks the classifier to prepare the configured
// model and reports its answer. Asking is also what makes the classifier
// fetch a newly chosen model. A classifier failure is a state of the answer,
// never a 502 or 503: the admin page shows it next to the settings.
func (a *API) getGameIdentificationStatus(w http.ResponseWriter, r *http.Request) error {
	settings := a.Config.GameIdentification()
	out := gameIdentificationStatus{State: identificationDisabled, Model: settings.Model}
	switch {
	case !settings.Enabled:
	case settings.URL == nil:
		out.State = identificationUnconfigured
	default:
		model, err := a.Classifier.PrepareModel(r.Context(), *settings.URL, settings.Model)
		if err != nil {
			// The admin went away; there is nobody to report to.
			if r.Context().Err() != nil {
				return err
			}
			a.Logger.Warn("game classifier status check failed", "url", *settings.URL, "model", settings.Model, "err", err)
			out.State = identificationUnreachable
			out.Message = new(unreachableMessage(err))
			break
		}
		if model.ServiceVersion != "" {
			out.ServiceVersion = new(model.ServiceVersion)
		}
		switch model.State {
		case ml.ModelLoaded, ml.ModelCached:
			// Files on disk do not prove that the model works. Only a loaded
			// one is ready.
			out.State = identificationReady
			if model.State == ml.ModelCached {
				out.State = identificationCached
			}
			if info := model.Info; info != nil {
				out.ModelInfo = &gameIdentificationModelInfo{
					Name:      info.Name,
					Classes:   info.Classes,
					TrainedAt: httpx.TimePtr(info.TrainedAt),
				}
			}
		case ml.ModelDownloading:
			out.State = identificationDownloading
		default:
			out.State = identificationFailed
			out.Message = new(cmp.Or(model.Reason, "The classifier could not provide the model and gave no reason"))
		}
	}
	return httpx.OK(w, out)
}

// unreachableMessage says what went wrong with a classifier call, with the
// classifier's own explanation of an error response when it gave one. The
// response body itself stays in the log.
func unreachableMessage(err error) string {
	var failure *ml.Error
	if !errors.As(err, &failure) {
		return "Game identification service is unavailable"
	}
	if failure.Detail != "" {
		return failure.Message + ": " + failure.Detail
	}
	return failure.Message
}
