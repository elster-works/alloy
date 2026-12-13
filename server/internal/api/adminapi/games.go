package adminapi

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/zekurio/alloy/server/internal/games"
	"github.com/zekurio/alloy/server/internal/httpx"
)

const (
	gameNameMaxLength = 120
	gameSlugMaxLength = 64
	assetURLMaxLength = 2048
)

func (a *API) listGames(w http.ResponseWriter, r *http.Request) error {
	items, err := a.deps.Games.ListAdmin(r.Context())
	if err != nil {
		return err
	}
	return httpx.OK(w, httpx.NewItems(items))
}

// loadGame returns the game for routes that do expensive work (fetches,
// uploads) before the store's own row-locked check, so an unknown game fails
// first.
func (a *API) loadGame(r *http.Request, gameID string) (*games.ListItem, error) {
	item, err := a.deps.Games.AdminGame(r.Context(), a.deps.Pool, gameID)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, httpx.NotFound("Unknown game")
	}
	return item, nil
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

func (a *API) updateGame(w http.ResponseWriter, r *http.Request) error {
	gameID, err := httpx.PathUUID(r, "gameId")
	if err != nil {
		return err
	}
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
	if _, err := a.loadGame(r, gameID); err != nil {
		return err
	}
	item, err := a.deps.Games.Update(r.Context(), gameID, in)
	if err != nil {
		return err
	}
	return httpx.OK(w, item)
}

func (b *updateGameRequest) validate() (games.UpdateInput, error) {
	v := httpx.NewValidator("request body")
	var in games.UpdateInput
	if !b.Name.Set && !b.Slug.Set && !b.ReleaseDate.Set &&
		!b.HeroURL.Set && !b.GridURL.Set && !b.LogoURL.Set && !b.IconURL.Set {
		v.Add("", "No updates provided")
		return in, v.Err()
	}
	if b.Name.Set {
		if name, ok := requiredTrimmed(v, "name", b.Name, gameNameMaxLength); ok {
			in.Name = &name
		}
	}
	if b.Slug.Set {
		if slug, ok := requiredTrimmed(v, "slug", b.Slug, gameSlugMaxLength); ok {
			in.Slug = &slug
		}
	}
	if b.ReleaseDate.Set {
		in.ReleaseDate.Set = true
		if b.ReleaseDate.Null {
			in.ReleaseDate.Null = true
		} else if t, ok := parseDateTime(b.ReleaseDate.Value); ok {
			in.ReleaseDate.Value = t
		} else {
			v.Add("releaseDate", "Expected an ISO 8601 date-time with a UTC offset")
		}
	}
	in.HeroURL = assetURL(v, "heroUrl", b.HeroURL)
	in.GridURL = assetURL(v, "gridUrl", b.GridURL)
	in.LogoURL = assetURL(v, "logoUrl", b.LogoURL)
	in.IconURL = assetURL(v, "iconUrl", b.IconURL)
	return in, v.Err()
}

// requiredTrimmed reads a non-nullable string field that must be non-empty
// after trimming and at most max UTF-16 units long.
func requiredTrimmed(v *httpx.Validator, path string, field httpx.Optional[string], max int) (string, bool) {
	if field.Null {
		v.Add(path, "Expected string")
		return "", false
	}
	return checkTrimmed(v, path, field.Value, max)
}

func checkTrimmed(v *httpx.Validator, path, raw string, max int) (string, bool) {
	value := strings.TrimSpace(raw)
	if value == "" {
		v.Add(path, "Must not be empty")
		return "", false
	}
	if httpx.JSLength(value) > max {
		v.Add(path, "Must be at most "+strconv.Itoa(max)+" characters")
		return "", false
	}
	return value, true
}

var httpURLPrefix = regexp.MustCompile(`^[Hh][Tt][Tt][Pp][Ss]?://`)

// assetURL checks an artwork URL: null clears it, otherwise it must be an
// absolute http(s) URL. The BlurHash step reads any other scheme as a local
// file path, so the scheme check is a safety property, not a nicety.
func assetURL(v *httpx.Validator, path string, field httpx.Optional[string]) httpx.Optional[string] {
	if !field.Set || field.Null {
		return field
	}
	value := field.Value
	switch {
	case httpx.JSLength(value) > assetURLMaxLength:
		v.Add(path, "Must be at most "+strconv.Itoa(assetURLMaxLength)+" characters")
	case !httpURLPrefix.MatchString(value) || !isAbsoluteHTTPURL(value):
		v.Add(path, "Expected an http(s) URL")
	}
	return field
}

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

func parseDateTime(value string) (time.Time, bool) {
	m := dateTimePattern.FindStringSubmatch(value)
	if m == nil {
		return time.Time{}, false
	}
	seconds := m[3]
	if seconds == "" {
		seconds = ":00"
	}
	t, err := time.Parse(time.RFC3339Nano, m[1]+"T"+m[2]+seconds+m[4])
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func (a *API) deleteGame(w http.ResponseWriter, r *http.Request) error {
	gameID, err := httpx.PathUUID(r, "gameId")
	if err != nil {
		return err
	}
	if err := a.deps.Games.Delete(r.Context(), gameID); err != nil {
		return err
	}
	return httpx.NoContent(w)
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

func pathGameAndRole(r *http.Request) (gameID, role string, err error) {
	if gameID, err = httpx.PathUUID(r, "gameId"); err != nil {
		return "", "", err
	}
	v := httpx.NewValidator("path parameters")
	role = assetRole(v, "role", r.PathValue("role"))
	return gameID, role, v.Err()
}

// listGameArtwork lists SteamGridDB artwork for a game that still carries a
// SteamGridDB id. Upstream failures are reported (502/503), not hidden as an
// empty list.
func (a *API) listGameArtwork(w http.ResponseWriter, r *http.Request) error {
	gameID, err := httpx.PathUUID(r, "gameId")
	if err != nil {
		return err
	}
	v := httpx.NewValidator("query parameters")
	role := assetRole(v, "role", r.URL.Query().Get("role"))
	if err := v.Err(); err != nil {
		return err
	}
	game, err := a.loadGame(r, gameID)
	if err != nil {
		return err
	}
	if game.SteamGridDBID == nil {
		return httpx.BadRequest("This game has no SteamGridDB artwork").WithCode("game_not_on_steamgriddb")
	}
	assets, err := a.deps.Games.BrowseArtwork(r.Context(), *game.SteamGridDBID, role)
	if err != nil {
		return games.UpstreamHTTPError(err)
	}
	return httpx.OK(w, httpx.NewItems(assets))
}

func (a *API) deleteGameAsset(w http.ResponseWriter, r *http.Request) error {
	gameID, role, err := pathGameAndRole(r)
	if err != nil {
		return err
	}
	if _, err := a.deps.Games.RemoveAsset(r.Context(), gameID, role); err != nil {
		return err
	}
	return httpx.NoContent(w)
}
