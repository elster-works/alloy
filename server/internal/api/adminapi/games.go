package adminapi

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

const (
	gameNameMaxLength = 120
	gameSlugMaxLength = 64
	assetURLMaxLength = 2048
)

func (a *API) listGames(w http.ResponseWriter, r *http.Request) error {
	items, err := a.Games.ListAdmin(r.Context())
	return httpx.OKResult(w, httpx.NewItems(items), err)
}

// updateGameRequest is the UpdateAdminGameRequest schema.
type updateGameRequest struct {
	Name        httpx.Optional[string] `json:"name"`
	Slug        httpx.Optional[string] `json:"slug"`
	ReleaseDate httpx.Optional[string] `json:"releaseDate"`
	HeroURL     httpx.Optional[string] `json:"heroUrl"`
	GridURL     httpx.Optional[string] `json:"gridUrl"`
	LogoURL     httpx.Optional[string] `json:"logoUrl"`
	IconURL     httpx.Optional[string] `json:"iconUrl"`
}

func (a *API) updateGame(w http.ResponseWriter, r *http.Request, gameID string) error {
	var body updateGameRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	in, err := body.validate()
	if err != nil {
		return err
	}
	// The body is checked before the lookup: an invalid body for an unknown
	// game is a 400.
	if _, err := a.Games.ArtworkSource(r.Context(), gameID); err != nil {
		return err
	}
	item, err := a.Games.Update(r.Context(), gameID, in)
	return httpx.OKResult(w, item, err)
}

func (b *updateGameRequest) validate() (games.UpdateInput, error) {
	v := httpx.NewValidator("request body")
	var in games.UpdateInput
	if *b == (updateGameRequest{}) {
		v.Add("", "No updates provided")
		return in, v.Err()
	}
	text := func(path string, field httpx.Optional[string], max int) *string {
		if !field.Set || !v.Check(!field.Null, path, "Expected string") {
			return nil
		}
		return new(checkTrimmed(v, path, field.Value, max))
	}
	in.Name = text("name", b.Name, gameNameMaxLength)
	in.Slug = text("slug", b.Slug, gameSlugMaxLength)
	in.ReleaseDate.Set, in.ReleaseDate.Null = b.ReleaseDate.Set, b.ReleaseDate.Null
	if date := b.ReleaseDate.Ptr(); date != nil {
		in.ReleaseDate.Value = releaseDate(v, *date)
	}

	// Check the scheme before the BlurHash loader can interpret a URL as a local path.
	artwork := func(role string, field httpx.Optional[string]) {
		if !field.Set {
			return
		}
		value := field.Ptr()
		if value != nil {
			path := role + "Url"
			switch {
			case utf8.RuneCountInString(*value) > assetURLMaxLength:
				v.Add(path, "Must be at most "+strconv.Itoa(assetURLMaxLength)+" characters")
			case !httpURLPrefix.MatchString(*value) || !isAbsoluteHTTPURL(*value):
				v.Add(path, "Expected an http(s) URL")
			}
		}
		in.Assets = append(in.Assets, games.ArtworkURL{Role: role, URL: value})
	}
	artwork(games.RoleHero, b.HeroURL)
	artwork(games.RoleGrid, b.GridURL)
	artwork(games.RoleLogo, b.LogoURL)
	artwork(games.RoleIcon, b.IconURL)
	return in, v.Err()
}

func checkTrimmed(v *httpx.Validator, path, raw string, max int) string {
	value := strings.TrimSpace(raw)
	v.Check(value != "", path, "Must not be empty")
	v.Check(utf8.RuneCountInString(value) <= max, path, "Must be at most "+strconv.Itoa(max)+" characters")
	return value
}

var httpURLPrefix = regexp.MustCompile(`^[Hh][Tt][Tt][Pp][Ss]?://`)

func isAbsoluteHTTPURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	return (scheme == "http" || scheme == "https") && parsed.Host != ""
}

// dateTimePattern is an ISO 8601 date-time with Z or a ±HH:MM offset;
// seconds and their fraction are optional.
var dateTimePattern = regexp.MustCompile(
	`^(\d{4}-\d{2}-\d{2})T(\d{2}:\d{2})(:\d{2}(?:\.\d+)?)?(Z|[+-]\d{2}:\d{2})$`)

func releaseDate(v *httpx.Validator, value string) time.Time {
	if m := dateTimePattern.FindStringSubmatch(value); m != nil {
		seconds := m[3]
		if seconds == "" {
			seconds = ":00"
		}
		if t, err := time.Parse(time.RFC3339Nano, m[1]+"T"+m[2]+seconds+m[4]); err == nil {
			return t
		}
	}
	v.Add("releaseDate", "Expected an ISO 8601 date-time with a UTC offset")
	return time.Time{}
}

func (a *API) deleteGame(w http.ResponseWriter, r *http.Request, gameID string) error {
	return httpx.NoContentResult(w, a.Games.Delete(r.Context(), gameID))
}

// assetRole reads an artwork role. In the path it is a path parameter, in
// the artwork listing a query parameter.
func assetRole(v *httpx.Validator, path, role string) string {
	if role == "" {
		v.Add(path, "Required")
		return ""
	}
	if !games.IsAssetRole(role) {
		v.Add(path, "Must be one of: "+strings.Join(games.AssetRoles[:], ", "))
		return ""
	}
	return role
}

func withGameAsset(handle func(http.ResponseWriter, *http.Request, string, string) error) httpx.HandlerFunc {
	return httpx.WithUUID("gameId", func(w http.ResponseWriter, r *http.Request, gameID string) error {
		v := httpx.NewValidator("path parameters")
		role := assetRole(v, "role", r.PathValue("role"))
		if err := v.Err(); err != nil {
			return err
		}
		return handle(w, r, gameID, role)
	})
}

// listGameArtwork lists SteamGridDB artwork for a game that still carries a
// SteamGridDB id. Upstream failures are reported (502/503), not hidden as an
// empty list.
func (a *API) listGameArtwork(w http.ResponseWriter, r *http.Request, gameID string) error {
	v := httpx.NewValidator("query parameters")
	role := assetRole(v, "role", r.URL.Query().Get("role"))
	if err := v.Err(); err != nil {
		return err
	}
	sourceID, err := a.Games.ArtworkSource(r.Context(), gameID)
	if err != nil {
		return err
	}
	if sourceID == nil {
		return httpx.BadRequest("This game has no SteamGridDB artwork").WithCode("game_not_on_steamgriddb")
	}
	assets, err := a.Games.BrowseArtwork(r.Context(), *sourceID, role)
	if err != nil {
		return games.UpstreamHTTPError(err)
	}
	return httpx.OK(w, httpx.NewItems(assets))
}

func (a *API) deleteGameAsset(w http.ResponseWriter, r *http.Request, gameID, role string) error {
	return httpx.NoContentResult(w, a.Games.RemoveAsset(r.Context(), gameID, role))
}
