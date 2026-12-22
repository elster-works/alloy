package mediaapi

import (
	"math"
	"net/http"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/web/linkpreview"
)

// oEmbedLink is the OEmbedLink schema; the field names are the oEmbed
// specification's, not the API's camelCase.
type oEmbedLink struct {
	Type         string `json:"type"`
	Version      string `json:"version"`
	Title        string `json:"title"`
	ProviderName string `json:"provider_name"`
	ProviderURL  string `json:"provider_url"`
}

// getOEmbed supplies only the small "username on Funkbild" provider line. The
// permalink page's Open Graph tags supply the title link and the media.
func (a *API) getOEmbed(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	value := q.Required("url")
	q.Enum("format", "", "json")
	// Accepted per the oEmbed spec and ignored, but still validated.
	q.Int("maxwidth", 0, 1, math.MaxInt32)
	q.Int("maxheight", 0, 1, math.MaxInt32)
	if err := q.Err(); err != nil {
		return err
	}

	// The url comes from an untrusted caller: only a permalink on our own
	// origin may resolve to one of our clips.
	clipID := linkpreview.ClipIDFromPermalink(value, a.PublicServerURL)
	if clipID == "" {
		return httpx.BadRequest("Unsupported url")
	}
	clip, err := a.Clips.PreviewClip(r.Context(), clipID)
	if err != nil {
		return err
	}
	if clip == nil {
		return httpx.NotFound()
	}
	name, profileURL := linkpreview.Provider(clip.AuthorUsername, a.origin)
	w.Header()["Cache-Control"] = headerValue("public, max-age=300")
	return httpx.OK(w, oEmbedLink{
		Type:         "link",
		Version:      "1.0",
		Title:        clip.Title,
		ProviderName: name,
		ProviderURL:  profileURL,
	})
}
