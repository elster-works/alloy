package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

const (
	// ClientKindWeb is a browser session authenticated by cookie.
	ClientKindWeb = "web"
	// ClientKindDevice is a native client session authenticated by Bearer token.
	ClientKindDevice = "device"
	// ClientKindAPIToken is a personal API token authenticated by Bearer token.
	ClientKindAPIToken = "api_token"

	// Sessions never rotate: a client keeps one token until it signs out or
	// stops using it for this long. Every copy of the cookie stays valid, so a
	// cookie write lost to a crash, or a request made outside the browser,
	// cannot end the session.
	sessionIdleTTL = 90 * 24 * time.Hour
	// Activity moves the idle deadline at most this often, so ordinary
	// requests stay read-only.
	sessionTouchInterval = time.Hour
	userAgentMaxLength   = 512
)

// User is a row of the "user" table together with its aggregated group permissions.
type User struct {
	ID                       string
	Username                 string
	DisplayName              *string
	Image                    *string
	Banner                   *string
	Status                   string // "active" | "disabled"
	DisabledAt               *time.Time
	AdminSuspendedAt         *time.Time
	StorageQuotaMode         string // "inherit" | "limit" | "unlimited"
	StorageQuotaBytes        *int64
	ClipAnnouncementsEnabled bool
	// ThemePreferences is the stored JSON, or nil.
	ThemePreferences json.RawMessage
	CreatedAt        time.Time
	UpdatedAt        time.Time
	// Perms holds the union of permissions from the user's groups (or the
	// effective permissions on an EffectiveUser copy).
	Perms PermSet
}

// Active reports whether the account may use the app.
func (u *User) Active() bool { return u.Status == "active" }

// HasPerm reports whether u holds perm.
func (u *User) HasPerm(perm string) bool { return u.Perms.Has(perm) }

// HasAnyPerm reports whether u holds at least one of perms.
func (u *User) HasAnyPerm(perms ...string) bool { return u.Perms.HasAny(perms...) }

// IsAdmin reports whether u holds full administrative permissions
// (instance:manage and users:manage).
func (u *User) IsAdmin() bool { return u.Perms.IsAdmin() }

// UserColumns lists the "user" columns in the order UserScanTargets reads them,
// qualified with the alias u.
const UserColumns = `u.id, u.username, u.display_name, u.image, u.banner, u.status,
	u.disabled_at, u.admin_suspended_at, u.storage_quota_mode, u.storage_quota_bytes, u.clip_announcements_enabled,
	u.theme_preferences, u.created_at, u.updated_at`

// UserScanTargets returns the destinations for UserColumns.
func UserScanTargets(u *User) []any {
	return []any{
		&u.ID, &u.Username, &u.DisplayName, &u.Image, &u.Banner, &u.Status,
		&u.DisabledAt, &u.AdminSuspendedAt, &u.StorageQuotaMode, &u.StorageQuotaBytes, &u.ClipAnnouncementsEnabled,
		&u.ThemePreferences, &u.CreatedAt, &u.UpdatedAt,
	}
}

func userPermsSubqueryFor(userIDExpr string) string {
	return `coalesce((
		select string_agg(distinct p, ',')
		from user_group ug
		join permission_group g on g.id = ug.group_id
		cross join lateral unnest(g.permissions) as p
		where ug.user_id = ` + userIDExpr + `
	), '')`
}

const userPermsSubquery = `coalesce((
	select string_agg(distinct p, ',')
	from user_group ug
	join permission_group g on g.id = ug.group_id
	cross join lateral unnest(g.permissions) as p
	where ug.user_id = u.id
), '')`

// Session is a live auth_session or api_token, without the token hash.
type Session struct {
	ID          string
	UserID      string
	ExpiresAt   time.Time // zero means no expiry (personal API token)
	IPAddress   *string
	UserAgent   *string
	ClientKind  string
	Permissions []string
	Perms       PermSet
	DeviceName  *string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	LastSeenAt  time.Time
}

// ExpiresAtPtr returns nil when the session/token has no expiration.
func (s *Session) ExpiresAtPtr() *time.Time {
	if s.ExpiresAt.IsZero() {
		return nil
	}
	t := s.ExpiresAt
	return &t
}

const sessionColumns = `s.id, s.user_id, s.expires_at, s.ip_address, s.user_agent,
	s.created_at, s.updated_at, s.last_seen_at, s.client_kind, s.device_name`

const sessionLookupColumns = sessionColumns + `, array_to_string(s.permissions, ',')`

func sessionScanTargets(s *Session) []any {
	return []any{
		&s.ID, &s.UserID, &s.ExpiresAt, &s.IPAddress, &s.UserAgent,
		&s.CreatedAt, &s.UpdatedAt, &s.LastSeenAt, &s.ClientKind, &s.DeviceName,
	}
}

// SessionData is a live session or personal API token with its account.
type SessionData struct {
	Session Session
	User    User
}

// IsWeb reports whether the request authenticated via a browser cookie session.
func (d *SessionData) IsWeb() bool { return d.Session.ClientKind == ClientKindWeb }

// IsBearer reports whether the request authenticated via a Bearer token
// (device session or personal API token).
func (d *SessionData) IsBearer() bool {
	return d.Session.ClientKind == ClientKindDevice || d.Session.ClientKind == ClientKindAPIToken
}

// EffectivePerms returns the permissions this request actually holds:
// full user group permissions for web sessions, or the intersection of the
// user's group permissions and the token's permissions for Bearer tokens.
func (d *SessionData) EffectivePerms() PermSet {
	if d.IsWeb() {
		return d.User.Perms
	}
	return IntersectPerms(d.User.Perms, d.Session.Perms)
}

// EffectiveUser returns a copy of User whose Perms is clamped to EffectivePerms.
func (d *SessionData) EffectiveUser() *User {
	u := d.User
	u.Perms = d.EffectivePerms()
	return &u
}

// ErrInactiveAccount is returned when a session is requested for an account
// that is not active.
var ErrInactiveAccount = errors.New("account is not active")

// Sessions is the session and personal API token store.
type Sessions struct {
	pool    *pgxpool.Pool
	ips     *httpx.ClientIPResolver
	cookies Cookies
	now     func() time.Time

	cacheTTL time.Duration
	cacheMax int
	cacheMu  sync.RWMutex
	cache    map[string]cachedSession
	// cacheEpoch counts invalidations. A lookup caches what it read only if
	// none happened since, because the row may be from before the change.
	cacheEpoch uint64
}

type cachedSession struct {
	data      SessionData
	expiresAt time.Time
}

// EnableCache turns on a bounded cross-request in-memory session cache.
// Callers in the single-process server invalidate on sign-out, revocation,
// permission group edits, and account mutations; ttl bounds staleness for
// anything else.
func (s *Sessions) EnableCache(ttl time.Duration, maxEntries int) {
	if ttl <= 0 || maxEntries <= 0 {
		return
	}
	s.cacheMu.Lock()
	s.cacheTTL = ttl
	s.cacheMax = maxEntries
	if s.cache == nil {
		s.cache = make(map[string]cachedSession)
	}
	s.cacheMu.Unlock()
}

// InvalidateTokenHash drops one cached session by token hash.
func (s *Sessions) InvalidateTokenHash(hash string) {
	s.cacheMu.Lock()
	s.cacheEpoch++
	delete(s.cache, hash)
	s.cacheMu.Unlock()
}

// InvalidateUser drops every cached session belonging to userID.
func (s *Sessions) InvalidateUser(userID string) {
	s.cacheMu.Lock()
	s.cacheEpoch++
	for hash, entry := range s.cache {
		if entry.data.User.ID == userID {
			delete(s.cache, hash)
		}
	}
	s.cacheMu.Unlock()
}

// InvalidateSession drops one cached session or API token by ID.
func (s *Sessions) InvalidateSession(sessionID string) {
	s.cacheMu.Lock()
	s.cacheEpoch++
	for hash, entry := range s.cache {
		if entry.data.Session.ID == sessionID {
			delete(s.cache, hash)
			break
		}
	}
	s.cacheMu.Unlock()
}

// InvalidateAll drops every cached session (used when a permission group changes).
func (s *Sessions) InvalidateAll() {
	s.cacheMu.Lock()
	s.cacheEpoch++
	clear(s.cache)
	s.cacheMu.Unlock()
}

// cacheGet returns the cached session, if any, and the epoch to pass to
// cachePut with what the caller reads from here on.
func (s *Sessions) cacheGet(hash string, now time.Time) (*SessionData, uint64) {
	s.cacheMu.RLock()
	epoch := s.cacheEpoch
	entry, ok := s.cache[hash]
	s.cacheMu.RUnlock()
	if !ok {
		return nil, epoch
	}
	sessionExpired := !entry.data.Session.ExpiresAt.IsZero() && !entry.data.Session.ExpiresAt.After(now)
	if !entry.expiresAt.After(now) || sessionExpired {
		return nil, epoch
	}
	cp := entry.data
	return &cp, epoch
}

func (s *Sessions) cachePut(hash string, data *SessionData, now time.Time, epoch uint64) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.cacheTTL <= 0 || s.cache == nil || s.cacheEpoch != epoch {
		return
	}
	if len(s.cache) >= s.cacheMax {
		for k, v := range s.cache {
			if !v.expiresAt.After(now) {
				delete(s.cache, k)
			}
		}
		if len(s.cache) >= s.cacheMax {
			for k := range s.cache {
				delete(s.cache, k)
				break
			}
		}
	}
	s.cache[hash] = cachedSession{data: *data, expiresAt: now.Add(s.cacheTTL)}
}

// BearerToken extracts the token from an Authorization: Bearer <token> header,
// or "" if absent or malformed.
func BearerToken(r *http.Request) string {
	values := r.Header["Authorization"]
	if len(values) == 0 {
		return ""
	}
	authz := strings.TrimSpace(values[0])
	if len(authz) <= len("Bearer ") || !strings.EqualFold(authz[:7], "Bearer ") {
		return ""
	}
	token := strings.TrimSpace(authz[7:])
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return ""
	}
	return token
}

// RequestToken returns the request's session token from the cookie or
// Authorization: Bearer header, along with whether it came from a cookie.
func (s *Sessions) RequestToken(r *http.Request) (token string, fromCookie bool) {
	if r.Header.Get("Authorization") != "" {
		if tok := BearerToken(r); tok != "" {
			return tok, false
		}
		return "", false
	}
	if tok := s.cookies.SessionToken(r); tok != "" {
		return tok, true
	}
	return "", false
}

// NewSessions builds the store. secureCookies marks cookies Secure; it is
// true in production or whenever the public URL is https.
func NewSessions(pool *pgxpool.Pool, ips *httpx.ClientIPResolver, secureCookies bool) *Sessions {
	return &Sessions{
		pool:    pool,
		ips:     ips,
		cookies: Cookies{Secure: secureCookies},
		now:     time.Now,
	}
}

// Cookies returns the cookie writer configured for this deployment.
func (s *Sessions) Cookies() Cookies { return s.cookies }

// ClientIP returns the request's client address (see httpx.ClientIPResolver).
func (s *Sessions) ClientIP(r *http.Request) string { return s.ips.ClientIP(r) }

type requestStateKey struct{}

// requestState caches session lookups for one request, so the browse gate
// and the handler share a single query.
type requestState struct {
	webLoaded    bool
	webData      *SessionData
	webErr       error
	bearerLoaded bool
	bearerData   *SessionData
	bearerErr    error
}

// Attach gives each request a slot that caches its session lookup. Behind
// httpx.Observe the request already has one (httpx.SessionSlot), so Attach
// adds nothing there; it matters for handlers served without Observe, as in
// tests.
func (s *Sessions) Attach(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if httpx.SessionSlot(r.Context()) != nil {
			next.ServeHTTP(w, r)
			return
		}
		var slot any
		ctx := context.WithValue(r.Context(), requestStateKey{}, &slot)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func stateSlot(ctx context.Context) *any {
	if slot := httpx.SessionSlot(ctx); slot != nil {
		return slot
	}
	slot, _ := ctx.Value(requestStateKey{}).(*any)
	return slot
}

func (s *Sessions) requestCache(r *http.Request) *requestState {
	slot := stateSlot(r.Context())
	if slot == nil {
		return nil
	}
	if state, ok := (*slot).(*requestState); ok {
		return state
	}
	state := &requestState{}
	*slot = state
	return state
}

func (s *Sessions) resolveCookie(r *http.Request) (*SessionData, error) {
	token := s.cookies.SessionToken(r)
	if token == "" {
		return nil, nil
	}
	cache := s.requestCache(r)
	if cache != nil && cache.webLoaded {
		return cache.webData, cache.webErr
	}
	var data *SessionData
	var err error
	if !strings.HasPrefix(token, APITokenPrefix) {
		data, err = s.resolveSession(r, token)
		if data != nil && data.Session.ClientKind != ClientKindWeb {
			data = nil
		}
	}
	if cache != nil {
		cache.webLoaded, cache.webData, cache.webErr = true, data, err
	}
	return data, err
}

func (s *Sessions) resolveBearer(r *http.Request) (*SessionData, error) {
	token := BearerToken(r)
	if token == "" {
		return nil, nil
	}
	cache := s.requestCache(r)
	if cache != nil && cache.bearerLoaded {
		return cache.bearerData, cache.bearerErr
	}
	var data *SessionData
	var err error
	if strings.HasPrefix(token, APITokenPrefix) {
		data, err = s.resolveAPIToken(r, token)
	} else {
		data, err = s.resolveSession(r, token)
		if data != nil && data.Session.ClientKind != ClientKindDevice {
			data = nil
		}
	}
	if cache != nil {
		cache.bearerLoaded, cache.bearerData, cache.bearerErr = true, data, err
	}
	return data, err
}

// lookup resolves the request's session from the credentials the caller reads.
// An Authorization header decides alone: a cookie beside it is ignored.
func (s *Sessions) lookup(r *http.Request, cookie, bearer bool) (*SessionData, error) {
	if bearer && (!cookie || r.Header.Get("Authorization") != "") {
		return s.resolveBearer(r)
	}
	return s.resolveCookie(r)
}

// read is lookup for handlers. It panics when the route's middleware does not
// declare the credentials the handler reads: the declaration is what the spec
// is tested against, so a missing one is a wiring bug.
func (s *Sessions) read(r *http.Request, cookie, bearer bool) (*SessionData, error) {
	if access := httpx.RouteAccess(r.Context()); access != nil && (cookie && !access.Cookie || bearer && !access.Bearer) {
		panic("auth: the route reads a credential it does not declare; add Optional or OptionalWeb")
	}
	return s.lookup(r, cookie, bearer)
}

// Get returns the request's authenticated session or personal API token:
// when an Authorization header is present, only Bearer authentication is
// attempted (never falling back to cookies); otherwise the web session cookie
// is resolved.
func (s *Sessions) Get(r *http.Request) (*SessionData, error) { return s.read(r, true, true) }

// GetWeb returns the request's browser cookie session, or nil when absent or
// not a web session. Bearer tokens are ignored.
func (s *Sessions) GetWeb(r *http.Request) (*SessionData, error) { return s.read(r, true, false) }

// GetBearer returns the request's Bearer device session or personal API token,
// or nil when absent or invalid. Cookies are ignored.
func (s *Sessions) GetBearer(r *http.Request) (*SessionData, error) { return s.read(r, false, true) }

// ReadViewer returns the account a public read route answers for: the active
// signed-in user when the request may read clips as them (clips:read or
// clips:moderate), else nil. A signed-out request, a disabled account and a
// token without read access all get what an anonymous visitor gets, so a
// narrowly scoped token never sees its owner's private clips.
func (s *Sessions) ReadViewer(r *http.Request) (*User, error) {
	data, err := s.Get(r)
	if err != nil || data == nil || !data.User.Active() {
		return nil, err
	}
	user := data.EffectiveUser()
	if !user.HasAnyPerm(PermClipsRead, PermClipsModerate) {
		return nil, nil
	}
	return user, nil
}

// ReadViewerID returns ReadViewer's id, or "" for an anonymous viewer.
func (s *Sessions) ReadViewerID(r *http.Request) (string, error) {
	user, err := s.ReadViewer(r)
	if err != nil || user == nil {
		return "", err
	}
	return user.ID, nil
}

func (s *Sessions) resolveSession(r *http.Request, token string) (*SessionData, error) {
	ctx := r.Context()
	now := s.now()
	hash := HashToken(token)
	cached, epoch := s.cacheGet(hash, now)
	if cached != nil {
		if live, err := s.touch(ctx, r, &cached.Session, now); err != nil || !live {
			if err == nil {
				s.InvalidateTokenHash(hash)
			}
			return nil, err
		}
		if cached.Session.UpdatedAt.Equal(now) {
			s.cachePut(hash, cached, now, epoch)
		}
		return cached, nil
	}
	var data SessionData
	err := s.pool.QueryRow(ctx,
		`select `+sessionLookupColumns+`, `+UserColumns+`, `+userPermsSubquery+`
		 from auth_session s
		 join "user" u on u.id = s.user_id
		 where s.token_hash = $1 and s.expires_at > $2
		 limit 1`,
		hash, now,
	).Scan(sessionRow{&data})
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if live, err := s.touch(ctx, r, &data.Session, now); err != nil || !live {
		return nil, err
	}
	s.cachePut(hash, &data, now, epoch)
	return &data, nil
}

// touch moves the idle deadline and records the client address, at most once
// per sessionTouchInterval, so ordinary requests stay read-only. It reports
// false when the session ended since it was read.
func (s *Sessions) touch(ctx context.Context, r *http.Request, session *Session, now time.Time) (live bool, err error) {
	if !session.LastSeenAt.Add(sessionTouchInterval).Before(now) {
		return true, nil
	}
	expiresAt := now.Add(sessionIdleTTL)
	ipAddress := db.NullIfEmpty(s.ips.ClientIP(r))
	tag, err := s.pool.Exec(ctx,
		`update auth_session
		 set last_seen_at = $2, expires_at = $3, ip_address = $4, updated_at = $2
		 where id = $1`,
		session.ID, now, expiresAt, ipAddress,
	)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	session.LastSeenAt, session.ExpiresAt, session.IPAddress, session.UpdatedAt = now, expiresAt, ipAddress, now
	return true, nil
}

// ErrSessionEnded is returned when the browser session a change relies on was
// signed out or revoked while the request was running.
var ErrSessionEnded = errors.New("session has ended")

// HoldWebSession keeps the user's browser session from ending until tx does,
// so that a credential created in tx cannot outlive a revocation that came
// first. Lock the user row before calling it, as revocations do.
func HoldWebSession(ctx context.Context, tx pgx.Tx, userID, sessionID string) error {
	var present bool
	err := tx.QueryRow(ctx, `select true from auth_session
		where id = $1 and user_id = $2 and client_kind = 'web' and expires_at > now() for share`,
		sessionID, userID).Scan(&present)
	if db.IsNoRows(err) {
		return ErrSessionEnded
	}
	return err
}

// Create signs userID in from this request and returns the new web session's
// token. It locks the account row, so it cannot race a disable or delete, and
// fails with ErrInactiveAccount when the account is missing or not active.
func (s *Sessions) Create(ctx context.Context, r *http.Request, userID string) (string, *SessionData, error) {
	return s.create(ctx, r, userID, nil)
}

// DeviceGrant ties the exchange to the browser session that confirmed it.
// Once issued, the two sessions have independent lifetimes.
type DeviceGrant struct {
	BrowserSessionID string
	DeviceName       string
	Perms            PermSet
}

func (s *Sessions) CreateDevice(ctx context.Context, r *http.Request, userID string, grant DeviceGrant) (string, *SessionData, error) {
	return s.create(ctx, r, userID, &grant)
}

func (s *Sessions) create(ctx context.Context, r *http.Request, userID string, grant *DeviceGrant) (token string, data *SessionData, err error) {
	token = RandomToken(32)
	now := s.now()
	// Go accepts any byte from 0x80 up in a header value.
	userAgent := db.CleanText(r.UserAgent(), userAgentMaxLength)
	data = &SessionData{}
	err = db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`select `+UserColumns+` from "user" u where u.id = $1 limit 1 for update`, userID,
		).Scan(UserScanTargets(&data.User)...)
		if db.IsNoRows(err) || (err == nil && !data.User.Active()) {
			return ErrInactiveAccount
		}
		if err != nil {
			return err
		}
		var userPermCSV string
		if err := tx.QueryRow(ctx, `select `+userPermsSubqueryFor("$1"), userID).Scan(&userPermCSV); err != nil {
			return err
		}
		data.User.Perms = ParsePermCSV(userPermCSV)

		kind, device := ClientKindWeb, ""
		perms := []string{}
		if grant != nil {
			// A sign-out or revocation since approval also invalidates the
			// code.
			if err := HoldWebSession(ctx, tx, userID, grant.BrowserSessionID); err != nil {
				return err
			}
			granted := IntersectPerms(data.User.Perms, grant.Perms)
			if granted == 0 {
				return ErrPermissionNotHeld
			}
			kind, device = ClientKindDevice, grant.DeviceName
			perms = granted.Names()
			data.Session.Perms = granted
			data.Session.Permissions = perms
		}
		var permCSV string
		targets := append(sessionScanTargets(&data.Session), &permCSV)
		if err := tx.QueryRow(ctx,
			`insert into auth_session as s
			   (token_hash, user_id, expires_at, ip_address, user_agent, last_seen_at, client_kind, permissions, device_name)
			 values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			 returning `+sessionLookupColumns,
			HashToken(token), userID, now.Add(sessionIdleTTL),
			db.NullIfEmpty(s.ips.ClientIP(r)), db.NullIfEmpty(userAgent), now, kind, perms, db.NullIfEmpty(device),
		).Scan(targets...); err != nil {
			return err
		}
		data.Session.Perms = ParsePermCSV(permCSV)
		data.Session.Permissions = data.Session.Perms.Names()
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	return token, data, nil
}

// reload returns data as the database has it now, past the session cache: the
// account's status and group permissions, and the credential's own. It returns
// nil when the credential has expired or been revoked.
func (s *Sessions) reload(ctx context.Context, data *SessionData) (*SessionData, error) {
	credential := `auth_session c where c.id = $1 and c.expires_at > $2`
	if data.Session.ClientKind == ClientKindAPIToken {
		credential = `api_token c where c.id = $1 and (c.expires_at is null or c.expires_at > $2)`
	}
	out := *data
	var sessionPerms, userPerms string
	err := s.pool.QueryRow(ctx,
		`select u.status, `+userPermsSubquery+`, array_to_string(live.permissions, ',')
		 from (select c.user_id, c.permissions from `+credential+`) live
		 join "user" u on u.id = live.user_id`,
		data.Session.ID, s.now(),
	).Scan(&out.User.Status, &userPerms, &sessionPerms)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out.User.Perms = ParsePermCSV(userPerms)
	out.Session.Perms = ParsePermCSV(sessionPerms)
	out.Session.Permissions = out.Session.Perms.Names()
	return &out, nil
}

// DeleteCurrent ends the session of the request's web cookie, if any.
func (s *Sessions) DeleteCurrent(ctx context.Context, r *http.Request) error {
	token := s.cookies.SessionToken(r)
	if token == "" {
		return nil
	}
	hash := HashToken(token)
	_, err := s.pool.Exec(ctx, `delete from auth_session where token_hash = $1 and client_kind = 'web'`, hash)
	s.InvalidateTokenHash(hash)
	return err
}

// DeleteAllForUser ends every session of a user and revokes their personal
// API tokens: after a recovery or a disabled account, no credential minted
// before it may keep working. q may be a transaction.
func DeleteAllForUser(ctx context.Context, q db.Querier, userID string) error {
	_, err := q.Exec(ctx,
		`with ended as (delete from auth_session where user_id = $1)
		 delete from api_token where user_id = $1`, userID)
	return err
}

// ListForUser returns a user's live sessions: the current one first, then
// most recently used.
func (s *Sessions) ListForUser(ctx context.Context, userID, currentID string) ([]Session, error) {
	rows, err := s.pool.Query(ctx,
		`select `+sessionLookupColumns+`
		 from auth_session s
		 where s.user_id = $1 and s.expires_at > $2
		 order by (s.id = $3) desc, s.last_seen_at desc, s.created_at desc`,
		userID, s.now(), currentID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var row Session
		var permCSV string
		targets := append(sessionScanTargets(&row), &permCSV)
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		row.Perms = ParsePermCSV(permCSV)
		row.Permissions = row.Perms.Names()
		out = append(out, row)
	}
	return out, rows.Err()
}

// DeleteOthers ends every other session of the user and returns how many
// live ones it revoked. Expired rows go too but do not count. Personal API
// tokens are intentionally unaffected.
func (s *Sessions) DeleteOthers(ctx context.Context, userID, keepID string) (int, error) {
	var revoked int
	err := db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		// Waits for a device sign-in that one of these sessions approved, so
		// that the delete sees the new session too.
		if _, err := tx.Exec(ctx, `select id from "user" where id = $1 for update`, userID); err != nil {
			return err
		}
		return tx.QueryRow(ctx,
			`with deleted as (
			   delete from auth_session where user_id = $1 and id <> $2 returning expires_at
			 )
			 select count(*) filter (where expires_at > $3) from deleted`,
			userID, keepID, s.now(),
		).Scan(&revoked)
	})
	// The commit may have gone through although its answer was lost.
	s.InvalidateUser(userID)
	return revoked, err
}

// DeleteForUser ends one session of the user and reports whether it existed.
func (s *Sessions) DeleteForUser(ctx context.Context, userID, sessionID string) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		`delete from auth_session where id = $1 and user_id = $2`, sessionID, userID)
	s.InvalidateSession(sessionID)
	return tag.RowsAffected() > 0, err
}
