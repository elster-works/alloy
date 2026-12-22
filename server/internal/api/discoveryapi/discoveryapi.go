// Package discoveryapi serves the operations tagged discovery in
// api/openapi.yaml: the feed and its chips, search, hashtags, the game
// catalogue's public reads and picker, public profiles, user search and
// blocks.
package discoveryapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/cursor"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/ml"
	"github.com/elster-works/funkbild/server/internal/profiles"
)

// API is the discovery handler set.
type API struct {
	Config   *config.Store
	Sessions *auth.Sessions
	Games    *games.Service
	Profiles *profiles.Service
	// Classifier calls funkbild-ml for identifyGame, at the URL and for the
	// model the config holds at that moment.
	Classifier *ml.Client
}

// Register adds every discovery operation to r.
func (a API) Register(r *httpx.Router) {
	// The instance-wide browse gate runs before any session requirement, so
	// a disabled session on a gated instance gets 401 from the gate.
	gate := a.Sessions.BrowseGate(a.Config.RequireAuthToBrowse, auth.PermClipsRead)
	gameSearchGate := a.Sessions.BrowseGate(a.Config.RequireAuthToBrowse, auth.PermClipsRead, auth.PermClipsUploadDraft, auth.PermClipsWrite, auth.PermGamesManage)
	gameLookupGate := a.Sessions.BrowseGate(a.Config.RequireAuthToBrowse, auth.PermClipsUploadDraft, auth.PermClipsWrite, auth.PermGamesManage)
	public := httpx.Use(gate)
	requireProfileWrite := a.Sessions.RequirePerm(auth.PermProfileWrite)
	requireGameSearch := a.Sessions.RequireAnyPerm(auth.PermClipsRead, auth.PermClipsUploadDraft, auth.PermClipsWrite, auth.PermGamesManage)
	requireGameLookup := a.Sessions.RequireAnyPerm(auth.PermClipsUploadDraft, auth.PermClipsWrite, auth.PermGamesManage)
	blockSignedIn := httpx.Use(gate, requireProfileWrite)
	gameSearchSignedIn := httpx.Use(gameSearchGate, requireGameSearch)
	gameLookupLimited := func(perMinute int) httpx.RouteOption {
		return httpx.Use(gameLookupGate, requireGameLookup, httpx.NewRateLimiter(time.Minute, perMinute).Limit(auth.ViewerID))
	}
	// Creating catalogue rows costs several SteamGridDB calls per game.
	// Resolve and lookup share one bucket. Existing rows cost nothing.
	creating := gameLookupLimited(30)
	// Each catalogue search can fetch up to a dozen artworks.
	catalog := gameLookupLimited(120)
	// Identification runs model inference over up to five frames.
	identifying := gameLookupLimited(20)

	r.Handle("listFeed", "GET", "/feed", a.listFeed, public)
	r.Handle("listFeedChips", "GET", "/feed/chips", a.listFeedChips, public)
	r.Handle("search", "GET", "/search", a.search, public)
	r.Handle("listTagSuggestions", "GET", "/tags", a.listTagSuggestions, public)
	r.Handle("listTagClips", "GET", "/tags/{tag}/clips", a.listTagClips, public)
	r.Handle("listTagGames", "GET", "/tags/{tag}/games", a.listTagGames, public)

	r.Handle("listGames", "GET", "/games", a.listGames, public)
	r.Handle("searchGameCatalog", "GET", "/games/catalog/search", a.searchGameCatalog, catalog)
	r.Handle("searchGames", "GET", "/games/search", a.searchGames, gameSearchSignedIn)
	r.Handle("resolveGame", "POST", "/games/resolve", a.resolveGame, creating)
	r.Handle("lookupGames", "POST", "/games/lookup", a.lookupGames, creating)
	r.Handle("identifyGame", "POST", "/games/identify", a.identifyGame, identifying, httpx.MaxBody(identifyMaxBodyBytes))
	r.Handle("getGame", "GET", "/games/{slug}", a.getGame, public)
	r.Handle("listGameCreators", "GET", "/games/{slug}/creators", a.listGameCreators, public)

	r.Handle("listUsers", "GET", "/users", a.listUsers, public)
	r.Handle("getUserProfile", "GET", "/users/{username}", a.getUserProfile, public)
	r.Handle("getUserRelationship", "GET", "/users/{username}/relationship", a.getUserRelationship, public)
	r.Handle("listUserClips", "GET", "/users/{username}/clips", a.listUserClips, public)
	r.Handle("listUserGames", "GET", "/users/{username}/games", a.listUserGames, public)
	r.Handle("blockUser", "PUT", "/users/{username}/block", a.blockUser, blockSignedIn)
	r.Handle("unblockUser", "DELETE", "/users/{username}/block", a.unblockUser, blockSignedIn)
}

// ---- feed, search, tags ----

func (a *API) listFeed(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	gameSlug := q.Get("gameSlug")
	if gameSlug != "" && !slugPattern.MatchString(gameSlug) {
		q.Add("gameSlug", "Must be 1 to 64 lowercase letters, digits or dashes")
	}
	opts := profiles.FeedOptions{
		Filter:        q.Enum("filter", profiles.FeedFilterAll, profiles.FeedFilterAll, profiles.FeedFilterGame),
		Media:         mediaParam(q, clips.MediaVideo),
		Sort:          q.Enum("sort", string(clips.SortRecent), string(clips.SortRecent), string(clips.SortTop)),
		GameID:        uuidParam(q, "gameId"),
		GameSlug:      gameSlug,
		AuthorID:      uuidParam(q, "authorId"),
		ExcludeClipID: uuidParam(q, "excludeClipId"),
		Limit:         q.Limit(20, 50),
		Cursor:        q.Get("cursor"),
	}
	if opts.Filter == profiles.FeedFilterGame && q.Get("gameId") == "" && gameSlug == "" {
		q.Add("gameId", "gameId is required when filter=game")
	}
	if err := q.Err(); err != nil {
		return err
	}
	page, err := a.Profiles.Feed(r.Context(), opts)
	return httpx.OKResult(w, page, err)
}

func (a *API) listFeedChips(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	media := mediaParam(q, clips.MediaVideo)
	limit := q.Limit(20, 40)
	if err := q.Err(); err != nil {
		return err
	}
	viewerID, err := a.Sessions.ReadViewerID(r)
	if err != nil {
		return err
	}
	chips, err := a.Profiles.FeedChips(r.Context(), media, viewerID, limit)
	return httpx.OKResult(w, httpx.NewItems(chips), err)
}

func (a *API) search(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	text := trimmedParam(q, "q", 120)
	media := mediaParam(q, clips.MediaVideo)
	limit := q.Limit(8, 20)
	wantClips, wantGames, wantUsers := true, true, true
	if rawTypes := strings.TrimSpace(q.Get("types")); rawTypes != "" {
		wantClips, wantGames, wantUsers = false, false, false
		if utf8.RuneCountInString(rawTypes) > 64 {
			q.Add("types", "Must be at most 64 characters")
		} else {
			for part := range strings.SplitSeq(rawTypes, ",") {
				switch strings.TrimSpace(part) {
				case "clips":
					wantClips = true
				case "games":
					wantGames = true
				case "users":
					wantUsers = true
				default:
					q.Add("types", "Must be a comma-separated list of: clips, games, users")
				}
			}
		}
	}
	if err := q.Err(); err != nil {
		return err
	}
	results, err := a.Profiles.Search(r.Context(), profiles.SearchOptions{
		Query:     text,
		Media:     media,
		Limit:     limit,
		WantClips: wantClips,
		WantGames: wantGames,
		WantUsers: wantUsers,
	})
	return httpx.OKResult(w, results, err)
}

func (a *API) listTagSuggestions(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	// Not trimmed: canonicalising drops everything but letters, digits and
	// "_" anyway.
	prefix := q.Required("q")
	media := mediaParam(q, clips.MediaVideo)
	q.Check(utf8.RuneCountInString(prefix) <= 64, "q", "Must be at most 64 characters")
	if err := q.Err(); err != nil {
		return err
	}
	tags, err := a.Profiles.TagSuggestions(r.Context(), prefix, media)
	return httpx.OKResult(w, httpx.NewItems(tags), err)
}

// Validate the path before the query. Only a valid request can get the
// 404 for a tag with nothing usable left after canonicalisation.
func tagParam(r *http.Request, queryErr error) (string, error) {
	raw := r.PathValue("tag")
	if n := utf8.RuneCountInString(raw); n < 1 || n > 64 {
		return "", httpx.ValidationFailed("path parameters", httpx.Issue{Path: "tag", Message: "Must be 1 to 64 characters"})
	}
	if queryErr != nil {
		return "", queryErr
	}
	tag := clips.SanitizeTag(raw)
	if tag == "" {
		return "", httpx.NotFound()
	}
	return tag, nil
}

func (a *API) listTagClips(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	sort := q.Enum("sort", string(clips.SortTop), string(clips.SortTop), string(clips.SortRecent))
	media := mediaParam(q, clips.MediaVideo)
	gameID := uuidParam(q, "gameId")
	limit := q.Limit(50, 100)
	rawCursor := q.Get("cursor")
	tag, err := tagParam(r, q.Err())
	if err != nil {
		return err
	}
	page, err := a.Profiles.TagClips(r.Context(), tag, gameID, media, clips.Sort(sort), rawCursor, limit)
	return httpx.OKResult(w, page, err)
}

func (a *API) listTagGames(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	media := mediaParam(q, clips.MediaVideo)
	tag, err := tagParam(r, q.Err())
	if err != nil {
		return err
	}
	out, err := a.Profiles.TagGames(r.Context(), tag, media)
	return httpx.OKResult(w, out, err)
}

// ---- games ----

func (a *API) listGames(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	media := mediaParam(q, clips.MediaVideo)
	limit := q.Limit(100, 100)
	rawCursor := q.Get("cursor")
	if err := q.Err(); err != nil {
		return err
	}
	offset, err := cursor.DecodeOffset(rawCursor)
	if err != nil {
		return err
	}
	items, more, err := a.Games.ListGames(r.Context(), media, offset, limit)
	if err != nil {
		return err
	}
	next := ""
	if more {
		next = cursor.EncodeOffset(offset + limit)
	}
	return httpx.OK(w, httpx.NewPage(items, next))
}

func (a *API) searchGameCatalog(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	text := trimmedParam(q, "q", 120)
	if err := q.Err(); err != nil {
		return err
	}
	results, err := a.Games.SearchCatalog(r.Context(), text)
	if err != nil {
		return games.UpstreamHTTPError(err)
	}
	return httpx.OK(w, httpx.NewItems(results))
}

func (a *API) searchGames(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	text := trimmedParam(q, "q", 120)
	if err := q.Err(); err != nil {
		return err
	}
	refs, err := a.Games.SearchLocal(r.Context(), text)
	return httpx.OKResult(w, httpx.NewItems(refs), err)
}

func (a *API) resolveGame(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		SteamGridDBID *float64 `json:"steamgriddbId"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	if body.SteamGridDBID == nil {
		return httpx.ValidationFailed("request body", httpx.Issue{Path: "steamgriddbId", Message: "Required"})
	}
	id := *body.SteamGridDBID
	if id != math.Trunc(id) || id < 1 {
		return httpx.ValidationFailed("request body", httpx.Issue{Path: "steamgriddbId", Message: "Expected a positive integer"})
	}
	// The catalogue column is a 32-bit integer, so no larger id can name a
	// game, and SteamGridDB ids are far below the limit.
	if id > math.MaxInt32 {
		return httpx.NotFound("Unknown SteamGridDB game id")
	}
	ref, err := a.Games.GetBySteamGridDBID(r.Context(), int32(id))
	if err != nil {
		return games.UpstreamHTTPError(err)
	}
	if ref == nil {
		return httpx.NotFound("Unknown SteamGridDB game id")
	}
	return httpx.OK(w, ref)
}

func (a *API) lookupGames(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Names *[]json.RawMessage `json:"names"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	var names []string
	switch {
	case body.Names == nil:
		v.Add("names", "Required")
	case len(*body.Names) > 50:
		v.Add("names", "Must have at most 50 items")
	default:
		names = make([]string, 0, len(*body.Names))
		for i, raw := range *body.Names {
			path := "names." + strconv.Itoa(i)
			var name string
			if err := json.Unmarshal(raw, &name); err != nil {
				v.Add(path, "Expected string")
				continue
			}
			name = strings.TrimSpace(name)
			if n := utf8.RuneCountInString(name); n < 1 || n > 120 {
				v.Add(path, "Must be 1 to 120 characters after trimming")
				continue
			}
			names = append(names, name)
		}
	}
	if err := v.Err(); err != nil {
		return err
	}
	results, err := a.Games.LookupByName(r.Context(), names, auth.ViewerID(r))
	return httpx.OKResult(w, httpx.NewItems(results), err)
}

var slugPattern = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

func slugParam(r *http.Request, queryErr error) (string, error) {
	slug := r.PathValue("slug")
	if !slugPattern.MatchString(slug) {
		return "", httpx.ValidationFailed("path parameters",
			httpx.Issue{Path: "slug", Message: "Must be 1 to 64 lowercase letters, digits or dashes"})
	}
	return slug, queryErr
}

func weakEntityETag(prefix string, v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return `W/"` + prefix + "-" + hex.EncodeToString(sum[:8]) + `"`
}

func (a *API) getGame(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	media := mediaParam(q, clips.MediaVideo)
	slug, err := slugParam(r, q.Err())
	if err != nil {
		return err
	}
	item, err := a.Games.GameDetail(r.Context(), slug, media)
	if err != nil {
		return err
	}
	if item == nil {
		return httpx.NotFound("Game not found")
	}
	return httpx.OKWithETag(w, r, weakEntityETag("game", item), item)
}

func (a *API) listGameCreators(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	media := mediaParam(q, clips.MediaVideo)
	limit := q.Limit(12, 24)
	slug, err := slugParam(r, q.Err())
	if err != nil {
		return err
	}
	ref, err := a.Games.ResolveSlug(r.Context(), slug)
	if err != nil {
		return err
	}
	if ref == nil {
		return httpx.NotFound("Game not found")
	}
	creators, err := a.Games.ListCreators(r.Context(), ref.ID, media, limit)
	return httpx.OKResult(w, httpx.NewItems(creators), err)
}

// ---- users ----

func (a *API) listUsers(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	text := trimmedParam(q, "q", 64)
	limit := q.Limit(8, 20)
	if err := q.Err(); err != nil {
		return err
	}
	viewerID, err := a.Sessions.ReadViewerID(r)
	if err != nil {
		return err
	}
	found, err := a.Profiles.ListUsers(r.Context(), text, limit, viewerID)
	return httpx.OKResult(w, httpx.NewItems(found), err)
}

func (a *API) getUserProfile(w http.ResponseWriter, r *http.Request) error {
	profile, err := a.Profiles.Profile(r.Context(), r.PathValue("username"))
	if err != nil {
		return err
	}
	return httpx.OKWithETag(w, r, weakEntityETag("user", profile), profile)
}

func (a *API) getUserRelationship(w http.ResponseWriter, r *http.Request) error {
	viewer, err := a.Sessions.ReadViewer(r)
	if err != nil {
		return err
	}
	rel, err := a.Profiles.Relationship(r.Context(), r.PathValue("username"), viewer)
	return httpx.OKResult(w, rel, err)
}

func (a *API) listUserClips(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	opts := profiles.ClipListOptions{
		Tab:    q.Enum("tab", profiles.TabAll, profiles.TabAll, profiles.TabTagged),
		Media:  mediaParam(q, clips.MediaAll),
		Sort:   q.Enum("sort", clips.ProfileSortRecent, clips.ProfileSortRecent, clips.ProfileSortOldest, clips.ProfileSortViews),
		Game:   q.Get("game"),
		Limit:  q.Limit(30, 50),
		Cursor: q.Get("cursor"),
	}
	if utf8.RuneCountInString(opts.Game) > 200 {
		q.Add("game", "Must be at most 200 characters")
	}
	if err := q.Err(); err != nil {
		return err
	}
	viewer, err := a.Sessions.ReadViewer(r)
	if err != nil {
		return err
	}
	page, err := a.Profiles.ListUserClips(r.Context(), r.PathValue("username"), viewer, opts)
	return httpx.OKResult(w, page, err)
}

func (a *API) listUserGames(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	limit := q.Limit(24, 48)
	rawCursor := q.Get("cursor")
	if err := q.Err(); err != nil {
		return err
	}
	viewer, err := a.Sessions.ReadViewer(r)
	if err != nil {
		return err
	}
	page, err := a.Profiles.ListUserGames(r.Context(), r.PathValue("username"), viewer, rawCursor, limit)
	return httpx.OKResult(w, page, err)
}

func (a *API) blockUser(w http.ResponseWriter, r *http.Request) error {
	return httpx.NoContentResult(w, a.Profiles.Block(r.Context(), auth.ViewerID(r), r.PathValue("username")))
}

func (a *API) unblockUser(w http.ResponseWriter, r *http.Request) error {
	return httpx.NoContentResult(w, a.Profiles.Unblock(r.Context(), auth.ViewerID(r), r.PathValue("username")))
}

// ---- parameter helpers ----

func mediaParam(q *httpx.Query, fallback string) string {
	return q.Enum("media", fallback, clips.MediaAll, clips.MediaVideo, clips.MediaImage)
}

// uuidParam reads an optional uuid query parameter, lowercased, or "".
func uuidParam(q *httpx.Query, name string) string {
	value := q.Get(name)
	if value != "" && !httpx.IsUUID(value) {
		q.Add(name, "Expected a UUID")
		return ""
	}
	return strings.ToLower(value)
}

// trimmedParam reads a required text parameter, trimmed like JavaScript's
// String.prototype.trim, 1 to max code points after trimming.
func trimmedParam(q *httpx.Query, name string, max int) string {
	raw := q.Required(name)
	if raw == "" {
		return ""
	}
	value := strings.TrimSpace(raw)
	switch n := utf8.RuneCountInString(value); {
	case n < 1:
		q.Add(name, "Must not be blank")
	case n > max:
		q.Add(name, "Must be at most "+strconv.Itoa(max)+" characters")
	}
	return value
}
