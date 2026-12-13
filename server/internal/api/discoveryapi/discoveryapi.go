// Package discoveryapi serves the operations tagged discovery in
// api/openapi.yaml: the feed and its chips, search, hashtags, the game
// catalogue's public reads and picker, public profiles, user search and
// blocks.
package discoveryapi

import (
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/cursor"
	"github.com/zekurio/alloy/server/internal/games"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/ml"
	"github.com/zekurio/alloy/server/internal/profiles"
)

// Deps are what the handlers need.
type Deps struct {
	Config   *config.Store
	Sessions *auth.Sessions
	Games    *games.Service
	Profiles *profiles.Service
	// Classifier calls alloy-ml for identifyGame, at the URL and for the
	// model the config holds at that moment.
	Classifier *ml.Client
	Logger     *slog.Logger
}

// API is the discovery handler set.
type API struct {
	config     *config.Store
	sessions   *auth.Sessions
	games      *games.Service
	profiles   *profiles.Service
	classifier *ml.Client
	log        *slog.Logger

	// Creating catalogue rows costs several SteamGridDB calls each and is
	// the only way signed-in users grow the game table, so resolveGame and
	// lookupGames share one per-viewer bucket. Reads of existing rows are
	// not metered.
	gameCreateLimit *httpx.RateLimiter
	// catalogLimit bounds SteamGridDB searches per user. Each new query
	// costs one search plus up to a dozen artwork calls from a small shared
	// window, so one user in a loop would starve everyone's game lookups.
	catalogLimit *httpx.RateLimiter
	// identifyLimit bounds classifier runs per user: each is an inference
	// over up to five frames.
	identifyLimit *httpx.RateLimiter
}

// New builds the handlers.
func New(d Deps) *API {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	return &API{
		config:          d.Config,
		sessions:        d.Sessions,
		games:           d.Games,
		profiles:        d.Profiles,
		classifier:      d.Classifier,
		log:             d.Logger.With("scope", "discovery"),
		gameCreateLimit: httpx.NewRateLimiter(time.Minute, 30),
		catalogLimit:    httpx.NewRateLimiter(time.Minute, 120),
		identifyLimit:   httpx.NewRateLimiter(time.Minute, 20),
	}
}

// Register adds every discovery operation to r.
func (a *API) Register(r *httpx.Router) {
	// The instance-wide browse gate runs before any session requirement, so
	// a disabled session on a gated instance gets 401 from the gate.
	gate := a.sessions.BrowseGate(a.config.RequireAuthToBrowse)
	public := httpx.Use(gate)
	signedIn := httpx.Use(gate, a.sessions.Require())
	byViewer := func(r *http.Request) string { return auth.ViewerID(r.Context()) }
	creating := httpx.Use(gate, a.sessions.Require(), a.gameCreateLimit.Limit(byViewer))
	catalog := httpx.Use(gate, a.sessions.Require(), a.catalogLimit.Limit(byViewer))
	identifying := httpx.Use(gate, a.sessions.Require(), a.identifyLimit.Limit(byViewer))

	r.Handle("listFeed", "GET", "/feed", a.listFeed, public)
	r.Handle("listFeedChips", "GET", "/feed/chips", a.listFeedChips, public)
	r.Handle("search", "GET", "/search", a.search, public)
	r.Handle("listTagSuggestions", "GET", "/tags", a.listTagSuggestions, public)
	r.Handle("listTagClips", "GET", "/tags/{tag}/clips", a.listTagClips, public)
	r.Handle("listTagGames", "GET", "/tags/{tag}/games", a.listTagGames, public)

	r.Handle("listGames", "GET", "/games", a.listGames, public)
	r.Handle("searchGameCatalog", "GET", "/games/catalog/search", a.searchGameCatalog, catalog)
	r.Handle("searchGames", "GET", "/games/search", a.searchGames, signedIn)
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
	r.Handle("blockUser", "PUT", "/users/{username}/block", a.blockUser, signedIn)
	r.Handle("unblockUser", "DELETE", "/users/{username}/block", a.unblockUser, signedIn)
}

// ---- feed, search, tags ----

func (a *API) listFeed(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	opts := profiles.FeedOptions{
		Filter:        q.Enum("filter", profiles.FeedFilterAll, profiles.FeedFilterAll, profiles.FeedFilterGame),
		Media:         mediaParam(q, clips.MediaVideo),
		Sort:          q.Enum("sort", string(clips.SortRecent), string(clips.SortRecent), string(clips.SortTop)),
		GameID:        uuidParam(q, "gameId"),
		AuthorID:      uuidParam(q, "authorId"),
		ExcludeClipID: uuidParam(q, "excludeClipId"),
		Limit:         q.Limit(20, 50),
		Cursor:        q.String("cursor", ""),
	}
	if opts.Filter == profiles.FeedFilterGame && !q.Has("gameId") {
		q.Validator().Add("gameId", "gameId is required when filter=game")
	}
	if err := q.Err(); err != nil {
		return err
	}
	page, err := a.profiles.Feed(r.Context(), opts)
	if err != nil {
		return err
	}
	return httpx.OK(w, page)
}

func (a *API) listFeedChips(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	media := mediaParam(q, clips.MediaVideo)
	limit := q.Limit(20, 40)
	if err := q.Err(); err != nil {
		return err
	}
	viewerID, err := a.sessions.ViewerID(r)
	if err != nil {
		return err
	}
	chips, err := a.profiles.FeedChips(r.Context(), media, viewerID, limit)
	if err != nil {
		return err
	}
	return httpx.OK(w, httpx.NewItems(chips))
}

func (a *API) search(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	text := trimmedParam(q, "q", 120)
	limit := q.Limit(8, 20)
	if err := q.Err(); err != nil {
		return err
	}
	results, err := a.profiles.Search(r.Context(), text, limit)
	if err != nil {
		return err
	}
	return httpx.OK(w, results)
}

func (a *API) listTagSuggestions(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	// Not trimmed: canonicalising drops everything but letters, digits and
	// "_" anyway.
	prefix := q.String("q", "")
	v := q.Validator()
	if !q.Has("q") {
		v.Add("q", "Required")
	} else if httpx.JSLength(prefix) > 64 {
		v.Add("q", "Must be at most 64 characters")
	}
	if err := q.Err(); err != nil {
		return err
	}
	tags, err := a.profiles.TagSuggestions(r.Context(), prefix)
	if err != nil {
		return err
	}
	return httpx.OK(w, httpx.NewItems(tags))
}

func tagLength(raw string) error {
	if n := httpx.JSLength(raw); n < 1 || n > 64 {
		return httpx.ValidationFailed("path parameters", httpx.Issue{Path: "tag", Message: "Must be 1 to 64 characters"})
	}
	return nil
}

// tagParam validates the {tag} path parameter and canonicalises it. A value
// with nothing usable left is a 404.
func tagParam(r *http.Request) (string, error) {
	raw := r.PathValue("tag")
	if err := tagLength(raw); err != nil {
		return "", err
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
	gameID := uuidParam(q, "gameId")
	limit := q.Limit(50, 100)
	rawCursor := q.String("cursor", "")
	// Path validation, then query validation, then the 404 for a tag with
	// nothing usable left.
	raw := r.PathValue("tag")
	if err := tagLength(raw); err != nil {
		return err
	}
	if err := q.Err(); err != nil {
		return err
	}
	tag := clips.SanitizeTag(raw)
	if tag == "" {
		return httpx.NotFound()
	}
	page, err := a.profiles.TagClips(r.Context(), tag, gameID, clips.Sort(sort), rawCursor, limit)
	if err != nil {
		return err
	}
	return httpx.OK(w, page)
}

func (a *API) listTagGames(w http.ResponseWriter, r *http.Request) error {
	tag, err := tagParam(r)
	if err != nil {
		return err
	}
	out, err := a.profiles.TagGames(r.Context(), tag)
	if err != nil {
		return err
	}
	return httpx.OK(w, out)
}

// ---- games ----

func (a *API) listGames(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	media := mediaParam(q, clips.MediaVideo)
	limit := q.Limit(100, 100)
	rawCursor := q.String("cursor", "")
	if err := q.Err(); err != nil {
		return err
	}
	offset, err := cursor.DecodeOffset(rawCursor)
	if err != nil {
		return err
	}
	items, more, err := a.games.ListGames(r.Context(), media, offset, limit)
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
	results, err := a.games.SearchCatalog(r.Context(), text)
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
	refs, err := a.games.SearchLocal(r.Context(), text)
	if err != nil {
		return err
	}
	return httpx.OK(w, httpx.NewItems(refs))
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
	ref, err := a.games.GetBySteamGridDBID(r.Context(), int32(id))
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
			if n := httpx.JSLength(name); n < 1 || n > 120 {
				v.Add(path, "Must be 1 to 120 characters after trimming")
				continue
			}
			names = append(names, name)
		}
	}
	if err := v.Err(); err != nil {
		return err
	}
	results, err := a.games.LookupByName(r.Context(), names, auth.ViewerID(r.Context()))
	if err != nil {
		return err
	}
	return httpx.OK(w, httpx.NewItems(results))
}

var slugPattern = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

func slugParam(r *http.Request) (string, error) {
	slug := r.PathValue("slug")
	if !slugPattern.MatchString(slug) {
		return "", httpx.ValidationFailed("path parameters",
			httpx.Issue{Path: "slug", Message: "Must be 1 to 64 lowercase letters, digits or dashes"})
	}
	return slug, nil
}

func (a *API) getGame(w http.ResponseWriter, r *http.Request) error {
	slug, err := slugParam(r)
	q := httpx.NewQuery(r)
	media := mediaParam(q, clips.MediaVideo)
	if err != nil {
		return err
	}
	if err := q.Err(); err != nil {
		return err
	}
	item, err := a.games.GameDetail(r.Context(), slug, media)
	if err != nil {
		return err
	}
	if item == nil {
		return httpx.NotFound("Unknown SteamGridDB game slug")
	}
	return httpx.OK(w, item)
}

func (a *API) listGameCreators(w http.ResponseWriter, r *http.Request) error {
	slug, err := slugParam(r)
	q := httpx.NewQuery(r)
	media := mediaParam(q, clips.MediaVideo)
	limit := q.Limit(12, 24)
	if err != nil {
		return err
	}
	if err := q.Err(); err != nil {
		return err
	}
	ref, err := a.games.ResolveSlug(r.Context(), slug)
	if err != nil {
		return err
	}
	if ref == nil {
		return httpx.NotFound("Unknown SteamGridDB game slug")
	}
	creators, err := a.games.ListCreators(r.Context(), ref.ID, media, limit)
	if err != nil {
		return err
	}
	return httpx.OK(w, httpx.NewItems(creators))
}

// ---- users ----

func (a *API) listUsers(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	text := trimmedParam(q, "q", 64)
	limit := q.Limit(8, 20)
	if err := q.Err(); err != nil {
		return err
	}
	viewerID, err := a.sessions.ViewerID(r)
	if err != nil {
		return err
	}
	found, err := a.profiles.ListUsers(r.Context(), text, limit, viewerID)
	if err != nil {
		return err
	}
	return httpx.OK(w, httpx.NewItems(found))
}

func (a *API) getUserProfile(w http.ResponseWriter, r *http.Request) error {
	profile, err := a.profiles.Profile(r.Context(), r.PathValue("username"))
	if err != nil {
		return err
	}
	return httpx.OK(w, profile)
}

func (a *API) getUserRelationship(w http.ResponseWriter, r *http.Request) error {
	viewer, err := a.sessions.ActiveUser(r)
	if err != nil {
		return err
	}
	rel, err := a.profiles.Relationship(r.Context(), r.PathValue("username"), viewer)
	if err != nil {
		return err
	}
	return httpx.OK(w, rel)
}

func (a *API) listUserClips(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	opts := profiles.ClipListOptions{
		Tab:    q.Enum("tab", profiles.TabAll, profiles.TabAll, profiles.TabTagged),
		Media:  mediaParam(q, clips.MediaAll),
		Sort:   q.Enum("sort", clips.ProfileSortRecent, clips.ProfileSortRecent, clips.ProfileSortOldest, clips.ProfileSortViews),
		Game:   q.String("game", ""),
		Limit:  q.Limit(30, 50),
		Cursor: q.String("cursor", ""),
	}
	if httpx.JSLength(opts.Game) > 200 {
		q.Validator().Add("game", "Must be at most 200 characters")
	}
	if err := q.Err(); err != nil {
		return err
	}
	viewer, err := a.sessions.ActiveUser(r)
	if err != nil {
		return err
	}
	page, err := a.profiles.ListUserClips(r.Context(), r.PathValue("username"), viewer, opts)
	if err != nil {
		return err
	}
	return httpx.OK(w, page)
}

func (a *API) listUserGames(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	limit := q.Limit(24, 48)
	rawCursor := q.String("cursor", "")
	if err := q.Err(); err != nil {
		return err
	}
	viewer, err := a.sessions.ActiveUser(r)
	if err != nil {
		return err
	}
	page, err := a.profiles.ListUserGames(r.Context(), r.PathValue("username"), viewer, rawCursor, limit)
	if err != nil {
		return err
	}
	return httpx.OK(w, page)
}

func (a *API) blockUser(w http.ResponseWriter, r *http.Request) error {
	if err := a.profiles.Block(r.Context(), auth.ViewerID(r.Context()), r.PathValue("username")); err != nil {
		return err
	}
	return httpx.NoContent(w)
}

func (a *API) unblockUser(w http.ResponseWriter, r *http.Request) error {
	if err := a.profiles.Unblock(r.Context(), auth.ViewerID(r.Context()), r.PathValue("username")); err != nil {
		return err
	}
	return httpx.NoContent(w)
}

// ---- parameter helpers ----

func mediaParam(q *httpx.Query, fallback string) string {
	return q.Enum("media", fallback, clips.MediaAll, clips.MediaVideo, clips.MediaImage)
}

// uuidParam reads an optional uuid query parameter, lowercased, or "".
func uuidParam(q *httpx.Query, name string) string {
	if !q.Has(name) {
		return ""
	}
	value := q.String(name, "")
	if !httpx.IsUUID(value) {
		q.Validator().Add(name, "Expected a UUID")
		return ""
	}
	return strings.ToLower(value)
}

// trimmedParam reads a required text parameter, trimmed like JavaScript's
// String.prototype.trim, 1 to max UTF-16 code units after trimming.
func trimmedParam(q *httpx.Query, name string, max int) string {
	value := strings.TrimSpace(q.String(name, ""))
	switch n := httpx.JSLength(value); {
	case !q.Has(name):
		q.Validator().Add(name, "Required")
	case n < 1:
		q.Validator().Add(name, "Must not be blank")
	case n > max:
		q.Validator().Add(name, "Must be at most "+strconv.Itoa(max)+" characters")
	}
	return value
}
