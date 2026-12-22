// Package meapi serves the account half of the `me` tag: profile fields,
// theme preferences and custom themes, storage usage, self-disable and
// reactivation, account deletion, bulk clip deletion, the clips archive,
// and the avatar and banner. Sessions, passkeys, the recovery key and
// linked accounts are another package's.
package meapi

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/elster-works/funkbild/server/internal/accounts"
	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// Theme writes get their own per-user limit rather than the shared auth
// bucket: they follow clicks in the theme picker, and must neither spend
// the budget that guards signing in nor be starved by it. 120 a minute
// leaves room for importing a full set of themes at once.
const (
	themeWriteWindow = time.Minute
	themeWriteMax    = 120
)

// MaxArchiveDownloadsPerUser caps one account's concurrent clips archive
// downloads. Each streams every source file the user owns; one is the
// normal case, and the second covers a retry while the first's broken
// connection has not been noticed yet (at most the write stall timeout).
const MaxArchiveDownloadsPerUser = 2

// archiveRetryAfterSec is the Retry-After over the cap; an archive takes
// minutes, so asking again within seconds would be refused again.
const archiveRetryAfterSec = 60

// API holds the handlers.
type API struct {
	Sessions   *auth.Sessions
	RateLimits auth.RateLimits
	Identity   *identity.Service
	Accounts   *accounts.Service
	Clips      *clips.Store
	Log        *slog.Logger
}

// Register adds the routes.
func (a API) Register(r *httpx.Router) {
	if a.Log == nil {
		a.Log = slog.New(slog.DiscardHandler)
	}
	a.Log = a.Log.With("scope", "meapi")
	archives := httpx.NewConcurrencyLimiter(MaxArchiveDownloadsPerUser, archiveRetryAfterSec)
	active := a.Sessions.RequireActive()
	web := a.Sessions.RequireWeb()
	webAny := a.Sessions.RequireWebAny()
	profileWrite := a.Sessions.RequirePerm(auth.PermProfileWrite)
	clipsRead := a.Sessions.RequirePerm(auth.PermClipsRead)
	storageRead := a.Sessions.RequireAnyPerm(auth.PermClipsRead, auth.PermClipsUploadDraft)
	standard := a.RateLimits.Standard
	themeWrite := httpx.Use(profileWrite, httpx.NewRateLimiter(themeWriteWindow, themeWriteMax).Limit(auth.ViewerID))

	r.Handle("getMe", http.MethodGet, "/me", a.getMe, httpx.Use(active))
	r.Handle("updateMe", http.MethodPatch, "/me", a.updateMe, httpx.Use(standard, profileWrite))
	r.Handle("deleteMe", http.MethodDelete, "/me", a.deleteMe, httpx.Use(standard, webAny))
	r.Handle("updateMyThemePreferences", http.MethodPut, "/me/theme", a.updateThemePreferences, themeWrite)
	r.Handle("listMyThemes", http.MethodGet, "/me/themes", a.listThemes, httpx.Use(active))
	r.Handle("saveMyTheme", http.MethodPut, "/me/themes/{themeId}", a.saveTheme, themeWrite)
	r.Handle("deleteMyTheme", http.MethodDelete, "/me/themes/{themeId}", a.deleteTheme, themeWrite)
	r.Handle("getMyStorage", http.MethodGet, "/me/storage", a.getStorage, httpx.Use(storageRead))
	r.Handle("disableMe", http.MethodPost, "/me/disable", a.disableMe, httpx.Use(web))
	r.Handle("reactivateMe", http.MethodPost, "/me/reactivate", a.reactivateMe, httpx.Use(webAny))
	r.Handle("listMyClips", http.MethodGet, "/me/clips", a.listMyClips, httpx.Use(clipsRead))
	r.Handle("deleteMyClips", http.MethodDelete, "/me/clips", a.deleteClips, httpx.Use(web))
	r.Handle("downloadMyClipsArchive", http.MethodGet, "/me/clips/archive", a.downloadArchive,
		httpx.Use(clipsRead, archives.Limit(auth.ViewerID)))
	// Image bodies are bounded by the configurable role limit, which the
	// handler enforces itself.
	r.Handle("putMyAvatar", http.MethodPut, "/me/avatar", a.putAsset(storage.AssetAvatar), httpx.Use(profileWrite), httpx.MaxBody(0))
	r.Handle("deleteMyAvatar", http.MethodDelete, "/me/avatar", a.deleteAsset(storage.AssetAvatar), httpx.Use(profileWrite))
	r.Handle("putMyBanner", http.MethodPut, "/me/banner", a.putAsset(storage.AssetBanner), httpx.Use(profileWrite), httpx.MaxBody(0))
	r.Handle("deleteMyBanner", http.MethodDelete, "/me/banner", a.deleteAsset(storage.AssetBanner), httpx.Use(profileWrite))
}

func (a *API) respondUser(w http.ResponseWriter, r *http.Request, user *auth.User) error {
	out, err := a.Identity.AuthUser(r.Context(), user, auth.EffectivePerms(r))
	return httpx.OKResult(w, out, err)
}

func (a *API) getMe(w http.ResponseWriter, r *http.Request) error {
	return a.respondUser(w, r, &auth.Viewer(r).User)
}

var myClipsSlugPattern = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

func (a *API) listMyClips(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	media := q.Enum("media", clips.MediaAll, clips.MediaAll, clips.MediaVideo, clips.MediaImage)
	privacy := q.Enum("privacy", "", clips.PrivacyPublic, clips.PrivacyUnlisted, clips.PrivacyPrivate)
	status := q.Enum("status", "", clips.StatusPending, clips.StatusProcessing, clips.StatusReady, clips.StatusFailed)
	sort := q.Enum("sort", clips.ProfileSortRecent, clips.ProfileSortRecent, clips.ProfileSortOldest, clips.ProfileSortViews)
	gameSlug := q.Get("game")
	if gameSlug != "" && !myClipsSlugPattern.MatchString(gameSlug) {
		q.Add("game", "Must be 1 to 64 lowercase letters, digits or dashes")
	}
	searchText := strings.TrimSpace(q.Get("q"))
	if q.Get("q") != "" {
		if n := httpx.JSLength(searchText); n < 1 || n > 120 {
			q.Add("q", "Must be 1 to 120 characters after trimming")
		}
	}
	var updatedSince *time.Time
	if rawSince := q.Get("updatedSince"); rawSince != "" {
		parsed, err := time.Parse(time.RFC3339Nano, rawSince)
		if err != nil {
			q.Add("updatedSince", "Expected an RFC 3339 timestamp")
		} else {
			updatedSince = &parsed
		}
	}
	limit := q.Limit(50, 100)
	rawCursor := q.Get("cursor")
	if err := q.Err(); err != nil {
		return err
	}

	var where clips.Where
	where.And("c.author_id = " + where.Arg(auth.ViewerID(r)) + "::uuid")
	clips.MediaKind(&where, media)
	if privacy != "" {
		where.And("c.privacy = " + where.Arg(privacy))
	}
	if status != "" {
		where.And("c.status = " + where.Arg(status))
	}
	if gameSlug != "" {
		if games.IsUncategorised(gameSlug) {
			where.And("c.game_id is null")
		} else {
			where.And("g.slug = " + where.Arg(gameSlug))
		}
	}
	if searchText != "" {
		pat := where.Arg("%" + games.EscapeLike(searchText) + "%")
		where.And("(c.title ilike " + pat + " or c.description ilike " + pat + " or c.game ilike " + pat + " or g.name ilike " + pat + ")")
	}
	if updatedSince != nil {
		where.And("c.updated_at >= " + where.Arg(*updatedSince))
	}
	page, err := a.Clips.ListProfilePage(r.Context(), where, sort, rawCursor, limit)
	return httpx.OKResult(w, page, err)
}

type updateMeRequest struct {
	Username                 httpx.Optional[string] `json:"username"`
	DisplayName              httpx.Optional[string] `json:"displayName"`
	ClipAnnouncementsEnabled httpx.Optional[bool]   `json:"clipAnnouncementsEnabled"`
}

func (a *API) updateMe(w http.ResponseWriter, r *http.Request) error {
	var body updateMeRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	// The schema bounds the raw strings; the identity rules then trim and
	// check the values (invalid_username, invalid_display_name).
	v := httpx.NewValidator("request body")
	v.Check(!body.Username.Null, "username", "Expected string")
	v.Check(!body.ClipAnnouncementsEnabled.Null, "clipAnnouncementsEnabled", "Expected boolean")
	if username := body.Username.Ptr(); username != nil {
		n := httpx.JSLength(*username)
		v.Check(n >= identity.UsernameMinLength && n <= identity.UsernameMaxLength, "username",
			fmt.Sprintf("Must be between %d and %d characters", identity.UsernameMinLength, identity.UsernameMaxLength))
	}
	if name := body.DisplayName.Ptr(); name != nil {
		v.Check(httpx.JSLength(*name) <= identity.DisplayNameMaxLength, "displayName",
			fmt.Sprintf("Must be at most %d characters", identity.DisplayNameMaxLength))
	}
	if err := v.Err(); err != nil {
		return err
	}
	// Explicit null clears displayName just like "".
	displayName := body.DisplayName.Ptr()
	if body.DisplayName.Null {
		empty := ""
		displayName = &empty
	}
	user, err := a.Identity.UpdateProfile(r.Context(), auth.ViewerID(r), identity.ProfilePatch{
		Username:                 body.Username.Ptr(),
		DisplayName:              displayName,
		ClipAnnouncementsEnabled: body.ClipAnnouncementsEnabled.Ptr(),
	})
	if err != nil {
		return err
	}
	return a.respondUser(w, r, user)
}

func (a *API) deleteMe(w http.ResponseWriter, r *http.Request) error {
	// An account that is already gone (a concurrent delete finished first)
	// answers like a deleted one.
	if _, err := a.Accounts.DeleteUserAccount(r.Context(), auth.ViewerID(r), identity.DisabledBySelf); err != nil {
		return err
	}
	a.Sessions.Cookies().ClearSession(w)
	return httpx.NoContent(w)
}

func (a *API) updateThemePreferences(w http.ResponseWriter, r *http.Request) error {
	var prefs accounts.ThemePreferences
	if err := httpx.DecodeJSON(r, &prefs); err != nil {
		return err
	}
	if err := prefs.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	user, err := a.Identity.UpdateThemePreferences(r.Context(), auth.ViewerID(r), raw)
	if err != nil {
		return err
	}
	return a.respondUser(w, r, user)
}

func (a *API) listThemes(w http.ResponseWriter, r *http.Request) error {
	themes, err := a.Accounts.ListUserThemes(r.Context(), auth.ViewerID(r))
	return httpx.OKResult(w, httpx.NewItems(themes), err)
}

func pathThemeID(r *http.Request) (string, error) {
	id := r.PathValue("themeId")
	if !accounts.ValidUserThemeID(id) {
		return "", httpx.ValidationFailed("path parameters", httpx.Issue{Path: "themeId", Message: "Invalid theme id"})
	}
	return id, nil
}

func (a *API) saveTheme(w http.ResponseWriter, r *http.Request) error {
	id, err := pathThemeID(r)
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := httpx.DecodeJSON(r, &raw); err != nil {
		return err
	}
	input, err := accounts.ParseThemeInput(raw, "request body")
	if err != nil {
		return err
	}
	theme, err := a.Accounts.SaveUserTheme(r.Context(), auth.ViewerID(r), id, input)
	return httpx.OKResult(w, theme, err)
}

func (a *API) deleteTheme(w http.ResponseWriter, r *http.Request) error {
	id, err := pathThemeID(r)
	if err != nil {
		return err
	}
	return httpx.NoContentResult(w, a.Accounts.DeleteUserTheme(r.Context(), auth.ViewerID(r), id))
}

func (a *API) getStorage(w http.ResponseWriter, r *http.Request) error {
	viewer := auth.Viewer(r)
	quota, err := a.Identity.EffectiveStorageQuota(r.Context(), &viewer.User)
	if err != nil {
		return err
	}
	usage, err := a.Accounts.StorageUsage(r.Context(), viewer.User.ID, quota)
	return httpx.OKResult(w, usage, err)
}

func (a *API) disableMe(w http.ResponseWriter, r *http.Request) error {
	disabledAt, err := a.Identity.DisableSelf(r.Context(), auth.ViewerID(r))
	if err != nil {
		return err
	}
	a.Sessions.Cookies().ClearSession(w)
	return httpx.OK(w, identity.DisableMeResponse{DisabledAt: httpx.Time(disabledAt)})
}

func (a *API) reactivateMe(w http.ResponseWriter, r *http.Request) error {
	err := a.Identity.ReactivateMe(r.Context(), auth.ViewerID(r))
	return httpx.NoContentResult(w, err)
}

func (a *API) deleteClips(w http.ResponseWriter, r *http.Request) error {
	if !auth.EffectivePerms(r).HasAny(auth.PermClipsDelete, auth.PermClipsModerate) {
		return httpx.Forbidden()
	}
	q := httpx.NewQuery(r)
	limit := q.Limit(100, 100)
	if err := q.Err(); err != nil {
		return err
	}
	result, err := a.Accounts.DeleteClips(r.Context(), auth.ViewerID(r), limit)
	return httpx.OKResult(w, result, err)
}

func (a *API) downloadArchive(w http.ResponseWriter, r *http.Request) error {
	filename := accounts.ArchiveFilename(time.Now().UTC().Format("2006-01-02"))
	header := w.Header()
	header.Set("Content-Type", "application/zip")
	// The name is plain ASCII, so both forms carry it unchanged.
	header.Set("Content-Disposition", `attachment; filename="`+filename+`"; filename*=UTF-8''`+filename)
	header.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	// The status is out: from here a failure can only truncate the archive.
	// Each write runs under the rolling write deadline, so a client that
	// stops reading is cut off and the open source file released.
	if err := a.Accounts.WriteClipsArchive(r.Context(), auth.ViewerID(r), httpx.NewStream(w, r)); err != nil {
		if r.Context().Err() == nil && !httpx.IsTimeout(err) {
			a.Log.Warn("clips archive stopped", "err", err)
		}
	}
	return nil
}

func (a *API) putAsset(role storage.AssetRole) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		user, err := a.Accounts.PutUserAsset(r, auth.ViewerID(r), role)
		return httpx.OKResult(w, user, err)
	}
}

func (a *API) deleteAsset(role storage.AssetRole) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		_, err := a.Accounts.RemoveUserAsset(r.Context(), auth.ViewerID(r), role)
		return httpx.NoContentResult(w, err)
	}
}
