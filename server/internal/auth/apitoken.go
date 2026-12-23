package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
)

const (
	// APITokenPrefix identifies personal API tokens so Bearer lookup dispatches
	// directly to api_token without touching auth_session.
	APITokenPrefix = "funkbild_pat_"
	// MaxAPITokensPerUser caps how many personal API tokens an account may hold.
	MaxAPITokensPerUser = 50
)

var (
	// ErrTokenLimitReached is returned when a user already has MaxAPITokensPerUser tokens.
	ErrTokenLimitReached = errors.New("api token limit reached")
	// ErrPermissionNotHeld is returned when a requested token permission exceeds
	// the user's current permissions.
	ErrPermissionNotHeld = errors.New("requested permission is not held by account")
)

// CleanLabel tidies a user-chosen name for a device or token, which other
// screens show as text: it drops control and bidi formatting characters,
// collapses whitespace and keeps at most 64 code points, the database limit.
func CleanLabel(raw string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, raw)
	runes := []rune(strings.Join(strings.Fields(name), " "))
	return strings.TrimSpace(string(runes[:min(64, len(runes))]))
}

// APIToken is a row of api_token, without the token hash.
type APIToken struct {
	ID          string
	UserID      string
	Name        string
	TokenPrefix string
	Permissions []string
	Perms       PermSet
	ExpiresAt   *time.Time
	LastUsedAt  *time.Time
	CreatedAt   time.Time
}

const apiTokenColumns = `t.id, t.user_id, t.name, t.token_prefix, t.permissions, t.expires_at, t.last_used_at, t.created_at`

func scanAPIToken(t *APIToken) []any {
	return []any{&t.ID, &t.UserID, &t.Name, &t.TokenPrefix, &t.Permissions, &t.ExpiresAt, &t.LastUsedAt, &t.CreatedAt}
}

// CreateAPIToken mints a personal API token scoped to perms (which must be a
// non-empty subset of the user's current group permissions). sessionID is the
// browser session that asks for it.
func (s *Sessions) CreateAPIToken(ctx context.Context, userID, sessionID, name string, perms PermSet, expiresAt *time.Time) (string, APIToken, error) {
	if perms == 0 {
		return "", APIToken{}, ErrPermissionNotHeld
	}
	plaintext := APITokenPrefix + RandomToken(32)
	prefix := plaintext[:len(APITokenPrefix)+6]
	hash := HashToken(plaintext)
	permNames := perms.Names()
	var created APIToken
	err := db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `select status from "user" where id = $1 limit 1 for update`, userID).Scan(&status)
		if db.IsNoRows(err) || (err == nil && status != "active") {
			return ErrInactiveAccount
		}
		if err != nil {
			return err
		}
		if err := HoldWebSession(ctx, tx, userID, sessionID); err != nil {
			return err
		}
		var userPermCSV string
		if err := tx.QueryRow(ctx, `select `+userPermsSubqueryFor("$1"), userID).Scan(&userPermCSV); err != nil {
			return err
		}
		userPerms := ParsePermCSV(userPermCSV)
		if !userPerms.Contains(perms) {
			return ErrPermissionNotHeld
		}
		var count int
		if err := tx.QueryRow(ctx, `select count(*) from api_token where user_id = $1`, userID).Scan(&count); err != nil {
			return err
		}
		if count >= MaxAPITokensPerUser {
			return ErrTokenLimitReached
		}
		return tx.QueryRow(ctx,
			`insert into api_token as t (user_id, name, token_prefix, token_hash, permissions, expires_at)
			 values ($1, $2, $3, $4, $5, $6)
			 returning `+apiTokenColumns,
			userID, name, prefix, hash, permNames, expiresAt,
		).Scan(scanAPIToken(&created)...)
	})
	if err != nil {
		return "", APIToken{}, err
	}
	created.Perms = perms
	created.Permissions = perms.Names()
	return plaintext, created, nil
}

// ListAPITokensForUser returns all personal API tokens for userID, newest first.
func (s *Sessions) ListAPITokensForUser(ctx context.Context, userID string) ([]APIToken, error) {
	rows, err := db.Collect(ctx, s.pool, db.Scan(scanAPIToken),
		`select `+apiTokenColumns+`
		 from api_token t
		 where t.user_id = $1
		 order by t.created_at desc, t.id desc`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].Perms, _ = ParsePermSet(rows[i].Permissions)
		rows[i].Permissions = rows[i].Perms.Names()
	}
	return rows, nil
}

// DeleteAPITokenForUser deletes one personal API token belonging to userID.
func (s *Sessions) DeleteAPITokenForUser(ctx context.Context, userID, tokenID string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `delete from api_token where id = $1 and user_id = $2`, tokenID, userID)
	s.InvalidateSession(tokenID)
	return tag.RowsAffected() > 0, err
}

func (s *Sessions) resolveAPIToken(r *http.Request, token string) (*SessionData, error) {
	if !strings.HasPrefix(token, APITokenPrefix) {
		return nil, nil
	}
	ctx := r.Context()
	now := s.now()
	hash := HashToken(token)
	cached, epoch := s.cacheGet(hash, now)
	if cached != nil {
		if live, err := s.touchAPIToken(ctx, &cached.Session, now); err != nil || !live {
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
	var (
		data        SessionData
		tokenPermCS string
		userPermCS  string
		name        string
		expiresAt   *time.Time
		lastUsedAt  *time.Time
	)
	targets := append([]any{
		&data.Session.ID,
		&data.Session.UserID,
		&name,
		&tokenPermCS,
		&expiresAt,
		&lastUsedAt,
		&data.Session.CreatedAt,
	}, UserScanTargets(&data.User)...)
	targets = append(targets, &userPermCS)
	err := s.pool.QueryRow(ctx,
		`select t.id, t.user_id, t.name, array_to_string(t.permissions, ','),
		        t.expires_at, t.last_used_at, t.created_at,
		        `+UserColumns+`, `+userPermsSubquery+`
		 from api_token t
		 join "user" u on u.id = t.user_id
		 where t.token_hash = $1 and (t.expires_at is null or t.expires_at > $2)
		 limit 1`,
		hash, now,
	).Scan(targets...)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data.Session.ClientKind = ClientKindAPIToken
	data.Session.DeviceName = &name
	data.Session.Perms = ParsePermCSV(tokenPermCS)
	data.Session.Permissions = data.Session.Perms.Names()
	if expiresAt != nil {
		data.Session.ExpiresAt = *expiresAt
	}
	if lastUsedAt != nil {
		data.Session.LastSeenAt = *lastUsedAt
	}
	data.Session.UpdatedAt = data.Session.CreatedAt
	data.User.Perms = ParsePermCSV(userPermCS)
	if live, err := s.touchAPIToken(ctx, &data.Session, now); err != nil || !live {
		return nil, err
	}
	s.cachePut(hash, &data, now, epoch)
	return &data, nil
}

// touchAPIToken records last_used_at at most hourly without moving
// expires_at. It reports false when the token was revoked since it was read.
func (s *Sessions) touchAPIToken(ctx context.Context, session *Session, now time.Time) (live bool, err error) {
	if !session.LastSeenAt.IsZero() && !session.LastSeenAt.Add(sessionTouchInterval).Before(now) {
		return true, nil
	}
	tag, err := s.pool.Exec(ctx, `update api_token set last_used_at = $2 where id = $1`, session.ID, now)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	session.LastSeenAt = now
	session.UpdatedAt = now
	return true, nil
}
