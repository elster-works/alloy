package discoveryapi

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/ml"
)

const (
	identifyMaxFrames      = 5
	identifyMaxFrameBytes  = 2 << 20
	identifyMaxFramePixels = 4_194_304
	identifyMaxBodyBytes   = 10 << 20
	identifyMaxSuggestions = 5
)

// identifySuggestion is the GameIdentifySuggestion schema.
type identifySuggestion struct {
	Name         string                     `json:"name"`
	Slug         string                     `json:"slug"`
	Confidence   float64                    `json:"confidence"`
	SteamAppID   *int64                     `json:"steamAppId"`
	Game         *games.Ref                 `json:"game"`
	CatalogMatch *games.CatalogSearchResult `json:"catalogMatch"`
}

// identifyResponse is the IdentifyGameResponse schema.
type identifyResponse struct {
	ModelName           string               `json:"modelName"`
	IsOutOfDistribution bool                 `json:"isOutOfDistribution"`
	Items               []identifySuggestion `json:"items"`
}

func (a *API) identifyGame(w http.ResponseWriter, r *http.Request) error {
	// Read once per request: an admin may change the classifier or its
	// model at any time, and one request must see one pair of them.
	settings := a.Config.GameIdentification()
	if !settings.Active() {
		return httpx.NewError(http.StatusServiceUnavailable, "game_identification_disabled",
			"Game identification is not configured")
	}
	frames, err := readIdentifyFrames(r)
	if err != nil {
		return err
	}
	classification, err := a.Classifier.Predict(r.Context(), *settings.URL, settings.Model, frames)
	if err != nil {
		return ml.HTTPError(err)
	}
	out := identifyResponse{
		ModelName:           classification.ModelName,
		IsOutOfDistribution: classification.IsOutOfDistribution,
		Items:               []identifySuggestion{},
	}
	if classification.IsOutOfDistribution {
		return httpx.OK(w, out)
	}

	seen := map[string]bool{}
	var queries []games.NameQuery
	for _, prediction := range classification.Predictions {
		if seen[prediction.Slug] {
			continue
		}
		seen[prediction.Slug] = true
		out.Items = append(out.Items, identifySuggestion{
			Name:       prediction.Name,
			Slug:       prediction.Slug,
			Confidence: prediction.Score,
			SteamAppID: prediction.SteamAppID,
		})
		queries = append(queries, games.NameQuery{Name: prediction.Name, Aliases: prediction.Aliases})
		if len(out.Items) == identifyMaxSuggestions {
			break
		}
	}
	matches, err := a.Games.MatchNames(r.Context(), queries, auth.ViewerID(r))
	if err != nil {
		return err
	}
	for i, match := range matches {
		out.Items[i].Game, out.Items[i].CatalogMatch = match.Game, match.CatalogMatch
	}
	return httpx.OK(w, out)
}

// readIdentifyFrames reads the `frames` parts of the form into memory, at
// most identifyMaxFrames of identifyMaxFrameBytes each, and checks every one.
// Other parts are skipped. After the first bad frame the rest of the body is
// still read, discarded, so the client gets its answer on a connection the
// server did not cut mid-upload, and a body over the route's limit is a 413
// whatever it contains.
func readIdentifyFrames(r *http.Request) ([]ml.Frame, error) {
	var frames []ml.Frame
	var invalid error
	err := httpx.ReadMultipart(r, func(part *multipart.Part) error {
		if part.FormName() != "frames" || invalid != nil {
			return nil
		}
		if len(frames) == identifyMaxFrames {
			invalid = httpx.ValidationFailed("request body",
				httpx.Issue{Path: "frames", Message: "Must have at most " + strconv.Itoa(identifyMaxFrames) + " items"})
			return nil
		}
		frame, err := readIdentifyFrame(part, len(frames))
		if err != nil {
			if _, ok := httpx.AsError(err); !ok {
				return httpx.MultipartReadError(err)
			}
			invalid = err
			return nil
		}
		frames = append(frames, frame)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if invalid != nil {
		return nil, invalid
	}
	if len(frames) == 0 {
		return nil, httpx.ValidationFailed("request body", httpx.Issue{Path: "frames", Message: "Must have at least 1 item"})
	}
	return frames, nil
}

// readIdentifyFrame reads one frame and checks it against the limits and its
// declared type. An *httpx.Error says the frame is bad; any other error is a
// failed read.
func readIdentifyFrame(part *multipart.Part, index int) (ml.Frame, error) {
	path := "frames." + strconv.Itoa(index)
	if part.FileName() == "" {
		return ml.Frame{}, httpx.ValidationFailed("request body", httpx.Issue{Path: path, Message: "Expected an uploaded image file"})
	}
	invalid := func(message string) error {
		return httpx.BadRequest(path + ": " + message).WithCode("invalid_image")
	}
	data, err := io.ReadAll(io.LimitReader(part, identifyMaxFrameBytes+1))
	if err != nil {
		return ml.Frame{}, err
	}
	if len(data) > identifyMaxFrameBytes {
		return ml.Frame{}, invalid("Image too large. Max " + strconv.Itoa(identifyMaxFrameBytes>>20) + " MB")
	}
	contentType, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
	switch contentType {
	case media.ContentTypeJPEG, media.ContentTypePNG, media.ContentTypeWebP:
	default:
		return ml.Frame{}, invalid("Unsupported image type")
	}
	if _, err := media.ValidateImage(bytes.NewReader(data), int64(len(data)), contentType, identifyMaxFramePixels); err != nil {
		return ml.Frame{}, invalid(err.Error())
	}
	return ml.Frame{Data: data, ContentType: contentType}, nil
}
