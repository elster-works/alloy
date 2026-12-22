package mediaapi

import (
	"net/url"
	"testing"

	"github.com/elster-works/funkbild/server/internal/clips"
)

func TestOEmbed(t *testing.T) {
	f := newFixture(t, true)
	c := f.clip(clipRow{Title: `Ace "clutch" <3`})
	get := func(query url.Values) string { return "/api/v1/oembed?" + query.Encode() }
	permalink := publicURL + "/games/valorant/clips/" + c.ID

	for _, value := range []string{
		permalink,
		permalink + "/",
		permalink + "?t=3#x",
		"/games/anything/clips/" + c.ID,
		"https://FUNKBILD.example:443/games/x/clips/" + c.ID,
	} {
		// Browsing requires sign-in here; oEmbed is public regardless.
		res := expect(t, f.Client.Get(get(url.Values{"url": {value}, "format": {"json"}, "maxwidth": {"640"}})), 200, "getOEmbed")
		var doc map[string]string
		res.JSON(t, &doc)
		want := map[string]string{
			"type": "link", "version": "1.0", "title": `Ace "clutch" <3`,
			"provider_name": "ann on Funkbild", "provider_url": publicURL + "/u/ann",
		}
		for k, v := range want {
			if doc[k] != v {
				t.Errorf("%s: %s = %q, want %q", value, k, doc[k], v)
			}
		}
		header(t, res, "Cache-Control", "public, max-age=300")
	}

	for _, value := range []string{
		"https://evil.example/games/x/clips/" + c.ID,
		"//evil.example/games/x/clips/" + c.ID,
		"http://funkbild.example/games/x/clips/" + c.ID,
		publicURL + "/clips/" + c.ID,
		publicURL + "/games/x/clips/" + c.ID + "/more",
	} {
		res := expect(t, f.Client.Get(get(url.Values{"url": {value}})), 400, "getOEmbed")
		if res.ErrorCode() != "bad_request" {
			t.Errorf("%s: code %q", value, res.ErrorCode())
		}
	}
	for _, query := range []url.Values{
		{},
		{"url": {""}},
		{"url": {permalink}, "format": {"xml"}},
		{"url": {permalink}, "maxwidth": {"0"}},
		{"url": {permalink}, "maxheight": {"tall"}},
	} {
		res := expect(t, f.Client.Get(get(query)), 400, "getOEmbed")
		if res.ErrorCode() != "validation_failed" {
			t.Errorf("%v: code %q", query, res.ErrorCode())
		}
	}

	private := f.clip(clipRow{Privacy: clips.PrivacyPrivate})
	pending := f.clip(clipRow{Status: clips.StatusProcessing})
	hidden := f.clip(clipRow{Author: f.disabled.ID})
	unlisted := f.clip(clipRow{Privacy: clips.PrivacyUnlisted})
	for _, id := range []string{private.ID, pending.ID, hidden.ID, "not-a-uuid", "8d3c9a4e-0000-4000-8000-000000000000"} {
		// Not even the owner: oEmbed answers as an anonymous visitor sees it.
		expect(t, f.asAuthor.Get(get(url.Values{"url": {"/games/x/clips/" + id}})), 404, "getOEmbed")
	}
	expect(t, f.Client.Get(get(url.Values{"url": {"/games/x/clips/" + unlisted.ID}})), 200, "getOEmbed")
}
