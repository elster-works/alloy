package mediaapi

import (
	"math"
	"net/http"
	"net/url"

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
//
// Consumers choose a fallback by status (oEmbed 1.0 §2.3.5): 501 for a format
// this provider lacks, 404 for a URL it has nothing for.
func (a *API) getOEmbed(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	value := q.Required("url")
	_, parseErr := url.Parse(value)
	q.Check(parseErr == nil, "url", "Expected a URL")
	// Accepted per the oEmbed spec and ignored, but still validated.
	q.Int("maxwidth", 0, 1, math.MaxInt32)
	q.Int("maxheight", 0, 1, math.MaxInt32)
	if err := q.Err(); err != nil {
		return err
	}
	if format := q.Get("format"); format != "" && format != "json" {
		return httpx.NotImplemented("Only the json format is available")
	}

	// The url comes from an untrusted caller: only a permalink on our own
	// origin may resolve to one of our clips.
	clipID := linkpreview.ClipIDFromPermalink(value, a.PublicServerURL)
	if clipID == "" {
		return httpx.NotFound("No embed for this url")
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
