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

	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
)

const (
	// ClientKindWeb is a browser session authenticated by cookie.
	ClientKindWeb = "web"
	// ClientKindDevice is a native client session authenticated by Bearer token.
	ClientKindDevice = "device"

	// ScopeFull grants full access to the account's API surface.
	ScopeFull = "full"
	// ScopeUploadDraft restricts a device Bearer token to private-draft
	// uploads, game lookup/search/resolve, own clip reads, storage usage, and
	// device session status/revocation.
	ScopeUploadDraft = "upload_draft"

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

// User is a row of the "user" table.
type User struct {
	ID                       string
	Username                 string
	DisplayName              *string
	Image                    *string
	Banner                   *string
	Role                     string // "user" | "admin"
	Status                   string // "active" | "disabled"
	DisabledAt               *time.Time
	AdminSuspendedAt         *time.Time
	StorageQuotaBytes        *int64
	ClipAnnouncementsEnabled bool
	// ThemePreferences is the stored JSON, or nil.
	ThemePreferences json.RawMessage
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Active reports whether the account may use the app.
func (u *User) Active() bool { return u.Status == "active" }

// IsAdmin reports whether the account has the admin role.
func (u *User) IsAdmin() bool { return u.Role == "admin" }

// UserColumns lists the "user" columns in the order ScanUser reads them,
// qualified with the alias u.
const UserColumns = `u.id, u.username, u.display_name, u.image, u.banner, u.role, u.status,
	u.disabled_at, u.admin_suspended_at, u.storage_quota_bytes, u.clip_announcements_enabled,
	u.theme_preferences, u.created_at, u.updated_at`

// UserScanTargets returns the destinations for UserColumns.
func UserScanTargets(u *User) []any {
	return []any{
		&u.ID, &u.Username, &u.DisplayName, &u.Image, &u.Banner, &u.Role, &u.Status,
		&u.DisabledAt, &u.AdminSuspendedAt, &u.StorageQuotaBytes, &u.ClipAnnouncementsEnabled,
		&u.ThemePreferences, &u.CreatedAt, &u.UpdatedAt,
	}
}

// Session is a row of auth_session, without the token hash.
type Session struct {
	ID         string
	UserID     string
	ExpiresAt  time.Time
	IPAddress  *string
	UserAgent  *string
	ClientKind string
	Scope      string
	DeviceName *string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	LastSeenAt time.Time
}

const sessionColumns = `s.id, s.user_id, s.expires_at, s.ip_address, s.user_agent,
	s.created_at, s.updated_at, s.last_seen_at, s.client_kind, s.scope, s.device_name`

func sessionScanTargets(s *Session) []any {
	return []any{
		&s.ID, &s.UserID, &s.ExpiresAt, &s.IPAddress, &s.UserAgent,
		&s.CreatedAt, &s.UpdatedAt, &s.LastSeenAt, &s.ClientKind, &s.Scope, &s.DeviceName,
	}
}

// SessionData is a live session with its account.
type SessionData struct {
	Session Session
	User    User
}

// ErrInactiveAccount is returned when a session is requested for an account
// that is not active.
var ErrInactiveAccount = errors.New("account is not active")

// Sessions is the session store.
type Sessions struct {
	pool    *pgxpool.Pool
	ips     *httpx.ClientIPResolver
	cookies Cookies
	now     func() time.Time

	cacheTTL time.Duration
	cacheMax int
	cacheMu  sync.RWMutex
	cache    map[string]cachedSession
}

type cachedSession struct {
	data      SessionData
	expiresAt time.Time
}

// EnableCache turns on a bounded cross-request in-memory session cache.
// Callers in the single-process server invalidate on sign-out, revocation and
// account mutations; ttl bounds staleness for anything else.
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
	delete(s.cache, hash)
	s.cacheMu.Unlock()
}

// InvalidateUser drops every cached session belonging to userID.
func (s *Sessions) InvalidateUser(userID string) {
	s.cacheMu.Lock()
	for hash, entry := range s.cache {
		if entry.data.User.ID == userID {
			delete(s.cache, hash)
		}
	}
	s.cacheMu.Unlock()
}

// InvalidateSession drops one cached session by session ID.
func (s *Sessions) InvalidateSession(sessionID string) {
	s.cacheMu.Lock()
	for hash, entry := range s.cache {
		if entry.data.Session.ID == sessionID {
			delete(s.cache, hash)
			break
		}
	}
	s.cacheMu.Unlock()
}

func (s *Sessions) cacheGet(hash string, now time.Time) (*SessionData, bool) {
	s.cacheMu.RLock()
	if s.cacheTTL <= 0 || s.cache == nil {
		s.cacheMu.RUnlock()
		return nil, false
	}
	entry, ok := s.cache[hash]
	s.cacheMu.RUnlock()
	if !ok {
		return nil, false
	}
	if !entry.expiresAt.After(now) || !entry.data.Session.ExpiresAt.After(now) {
		s.InvalidateTokenHash(hash)
		return nil, false
	}
	cp := entry.data
	return &cp, true
}

func (s *Sessions) cachePut(hash string, data *SessionData, now time.Time) {
	s.cacheMu.Lock()
	if s.cacheTTL <= 0 || s.cache == nil {
		s.cacheMu.Unlock()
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
	s.cacheMu.Unlock()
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
	if tok := s.cookies.SessionToken(r); tok != "" {
		return tok, true
	}
	if tok := BearerToken(r); tok != "" {
		return tok, false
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
	anyLoaded    bool
	anyData      *SessionData
	anyFromCook  bool
	anyErr       error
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

func (s *Sessions) resolveRequest(r *http.Request) (*SessionData, bool, error) {
	token, fromCookie := s.RequestToken(r)
	if token == "" {
		return nil, false, nil
	}
	cache := s.requestCache(r)
	if cache != nil && cache.anyLoaded {
		return cache.anyData, cache.anyFromCook, cache.anyErr
	}
	data, err := s.resolve(r, token)
	if cache != nil {
		cache.anyLoaded, cache.anyData, cache.anyFromCook, cache.anyErr = true, data, fromCookie, err
	}
	return data, fromCookie, err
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
	data, err := s.resolve(r, token)
	if cache != nil {
		cache.bearerLoaded, cache.bearerData, cache.bearerErr = true, data, err
	}
	return data, err
}

// Get returns the request's full-scope session (from cookie or Bearer token),
// or nil when it has none, the token is unknown/expired, or its scope is
// narrower than ScopeFull. The account may be disabled; callers that need an
// active one use ActiveUser or Require.
func (s *Sessions) Get(r *http.Request) (*SessionData, error) {
	data, _, err := s.resolveRequest(r)
	if err != nil || data == nil || data.Session.Scope != ScopeFull {
		return nil, err
	}
	return data, nil
}

// GetDevice returns the request's Bearer device session (full or
// upload_draft), or nil when no valid unexpired device Bearer token is present.
func (s *Sessions) GetDevice(r *http.Request) (*SessionData, error) {
	data, err := s.resolveBearer(r)
	if err != nil || data == nil || data.Session.ClientKind != ClientKindDevice {
		return nil, err
	}
	return data, nil
}

// GetUploadAuth returns a session permitted on upload-draft endpoints: any
// valid Bearer token (full or upload_draft) when Authorization is present, or
// a full-scope cookie session otherwise. An upload_draft token sent as a
// cookie is rejected, and an invalid Authorization header never falls back to
// cookies.
func (s *Sessions) GetUploadAuth(r *http.Request) (*SessionData, error) {
	if r.Header.Get("Authorization") != "" {
		return s.resolveBearer(r)
	}
	data, fromCookie, err := s.resolveRequest(r)
	if err != nil || data == nil {
		return nil, err
	}
	if fromCookie && data.Session.Scope != ScopeFull {
		return nil, nil
	}
	return data, nil
}

// User returns the session's account, including disabled accounts, or nil
// when signed out. Use ActiveUser unless the access policy needs both.
func (s *Sessions) User(r *http.Request) (*User, error) {
	data, err := s.Get(r)
	if err != nil || data == nil {
		return nil, err
	}
	return &data.User, nil
}

// ActiveUser returns the signed-in user, or nil when signed out or the
// account is not active.
func (s *Sessions) ActiveUser(r *http.Request) (*User, error) {
	user, err := s.User(r)
	if user != nil && !user.Active() {
		return nil, nil
	}
	return user, err
}

// ViewerID returns the active signed-in user's id, or "" for an anonymous
// (or disabled) viewer.
func (s *Sessions) ViewerID(r *http.Request) (string, error) {
	user, err := s.ActiveUser(r)
	if err != nil || user == nil {
		return "", err
	}
	return user.ID, nil
}

func (s *Sessions) resolve(r *http.Request, token string) (*SessionData, error) {
	ctx := r.Context()
	now := s.now()
	hash := HashToken(token)
	if cached, ok := s.cacheGet(hash, now); ok {
		if err := s.touch(ctx, r, &cached.Session, now); err != nil {
			return nil, err
		}
		if cached.Session.UpdatedAt.Equal(now) {
			s.cachePut(hash, cached, now)
		}
		return cached, nil
	}
	var data SessionData
	err := s.pool.QueryRow(ctx,
		`select `+sessionColumns+`, `+UserColumns+`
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
	if err := s.touch(ctx, r, &data.Session, now); err != nil {
		return nil, err
	}
	s.cachePut(hash, &data, now)
	return &data, nil
}

// touch moves the idle deadline and records the client address, at most once
// per sessionTouchInterval, so ordinary requests stay read-only.
func (s *Sessions) touch(ctx context.Context, r *http.Request, session *Session, now time.Time) error {
	if !session.LastSeenAt.Add(sessionTouchInterval).Before(now) {
		return nil
	}
	expiresAt := now.Add(sessionIdleTTL)
	ipAddress := db.NullIfEmpty(s.ips.ClientIP(r))
	_, err := s.pool.Exec(ctx,
		`update auth_session
		 set last_seen_at = $2, expires_at = $3, ip_address = $4, updated_at = $2
		 where id = $1`,
		session.ID, now, expiresAt, ipAddress,
	)
	if err != nil {
		return err
	}
	session.LastSeenAt, session.ExpiresAt, session.IPAddress, session.UpdatedAt = now, expiresAt, ipAddress, now
	return nil
}

// Create signs userID in from this request and returns the new session's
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
	Scope            string
}

func (s *Sessions) CreateDevice(ctx context.Context, r *http.Request, userID string, grant DeviceGrant) (string, *SessionData, error) {
	return s.create(ctx, r, userID, &grant)
}

func (s *Sessions) create(ctx context.Context, r *http.Request, userID string, grant *DeviceGrant) (token string, data *SessionData, err error) {
	token = RandomToken(32)
	now := s.now()
	userAgent := r.UserAgent()
	if len(userAgent) > userAgentMaxLength {
		userAgent = userAgent[:userAgentMaxLength]
	}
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
		kind, scope, device := ClientKindWeb, ScopeFull, ""
		if grant != nil {
			// A sign-out or revocation since approval also invalidates the
			// code. Hold the session until the new one has been issued.
			var present bool
			err = tx.QueryRow(ctx, `select true from auth_session
				where id = $1 and user_id = $2 and scope = 'full' and expires_at > now() for share`,
				grant.BrowserSessionID, userID).Scan(&present)
			if db.IsNoRows(err) {
				return ErrInactiveAccount
			}
			if err != nil {
				return err
			}
			kind, device = ClientKindDevice, grant.DeviceName
			if grant.Scope != "" {
				scope = grant.Scope
			}
		}
		return tx.QueryRow(ctx,
			`insert into auth_session as s
			   (token_hash, user_id, expires_at, ip_address, user_agent, last_seen_at, client_kind, scope, device_name)
			 values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			 returning `+sessionColumns,
			HashToken(token), userID, now.Add(sessionIdleTTL),
			db.NullIfEmpty(s.ips.ClientIP(r)), db.NullIfEmpty(userAgent), now, kind, scope, db.NullIfEmpty(device),
		).Scan(sessionScanTargets(&data.Session)...)
	})
	if err != nil {
		return "", nil, err
	}
	return token, data, nil
}

// IsActive reports whether a session is still signed in to an active
// account. Long-lived requests such as event streams authenticate once, then
// poll this to notice a sign-out, a revocation from another device, expiry,
// or a disabled account.
func (s *Sessions) IsActive(ctx context.Context, sessionID string) (bool, error) {
	var found bool
	err := s.pool.QueryRow(ctx,
		`select exists (
		   select 1 from auth_session s
		   join "user" u on u.id = s.user_id
		   where s.id = $1 and s.expires_at > $2 and u.status = 'active'
		 )`, sessionID, s.now(),
	).Scan(&found)
	return found, err
}

// DeleteCurrent ends the session of the request's cookie or bearer token, if any.
func (s *Sessions) DeleteCurrent(ctx context.Context, r *http.Request) error {
	token, _ := s.RequestToken(r)
	if token == "" {
		return nil
	}
	hash := HashToken(token)
	_, err := s.pool.Exec(ctx, `delete from auth_session where token_hash = $1`, hash)
	if err == nil {
		s.InvalidateTokenHash(hash)
	}
	return err
}

// DeleteAllForUser ends every session of a user. q may be a transaction.
func DeleteAllForUser(ctx context.Context, q db.Querier, userID string) error {
	_, err := q.Exec(ctx, `delete from auth_session where user_id = $1`, userID)
	return err
}

// ListForUser returns a user's live sessions: the current one first, then
// most recently used.
func (s *Sessions) ListForUser(ctx context.Context, userID, currentID string) ([]Session, error) {
	return db.Collect(ctx, s.pool, db.Scan(sessionScanTargets),
		`select `+sessionColumns+`
		 from auth_session s
		 where s.user_id = $1 and s.expires_at > $2
		 order by (s.id = $3) desc, s.last_seen_at desc, s.created_at desc`,
		userID, s.now(), currentID,
	)
}

// DeleteOthers ends every other session of the user and returns how many
// live ones it revoked. Expired rows go too but do not count.
func (s *Sessions) DeleteOthers(ctx context.Context, userID, keepID string) (int, error) {
	var revoked int
	err := s.pool.QueryRow(ctx,
		`with deleted as (
		   delete from auth_session where user_id = $1 and id <> $2 returning expires_at
		 )
		 select count(*) filter (where expires_at > $3) from deleted`,
		userID, keepID, s.now(),
	).Scan(&revoked)
	if err == nil {
		s.InvalidateUser(userID)
	}
	return revoked, err
}

// DeleteForUser ends one session of the user and reports whether it existed.
func (s *Sessions) DeleteForUser(ctx context.Context, userID, sessionID string) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		`delete from auth_session where id = $1 and user_id = $2`, sessionID, userID)
	if err == nil && tag.RowsAffected() > 0 {
		s.InvalidateSession(sessionID)
	}
	return tag.RowsAffected() > 0, err
}
