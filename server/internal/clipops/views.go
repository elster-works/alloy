package clipops

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// The anonymous viewer cookie (api/README.md, Cookies).
const (
	ViewerCookie       = "funkbild_viewer"
	ViewerCookieMaxAge = 365 * 24 * time.Hour
)

// Anonymous views are bounded per client address: room for a visitor
// browsing clips, not for a loop inflating counts and the view table. A
// signed-in view counts once per user, but an anonymous one counts once per
// viewer cookie, which a client can drop to mint another.
const (
	AnonymousViewWindow = 10 * time.Minute
	AnonymousViewMax    = 60
)

// Viewer identifies who is recording a view.
type Viewer struct {
	// Key is the opaque, namespaced dedupe key ("user:<id>" or
	// "anon:<uuid>"); signed-in and anonymous keys never collide.
	Key string
	// User is the session's account (including disabled accounts), nil
	// when anonymous.
	User *auth.User
	// CookieToSet is a freshly minted anonymous id to store in the viewer
	// cookie, or "".
	CookieToSet string
}

// ResolveViewer picks the view identity: the session's user if there is a
// session (of any account), else the viewer cookie when it holds a
// lowercase UUID, else a fresh anonymous id. The id is a bare random UUID,
// not signed: a client that drops the cookie gets a fresh one anyway, so one
// that writes its own gains nothing.
func ResolveViewer(user *auth.User, cookie string) Viewer {
	if user != nil {
		return Viewer{Key: "user:" + user.ID, User: user}
	}
	if httpx.IsUUID(cookie) && !strings.ContainsAny(cookie, "ABCDEF") {
		return Viewer{Key: "anon:" + cookie}
	}
	fresh := httpx.NewUUID()
	return Viewer{Key: "anon:" + fresh, CookieToSet: fresh}
}

// recordViewSQL checks the engagement policy (clips.PolicyEngagement:
// ready for everyone; private and disabled-author clips only for the owner
// or an admin), records the view once per viewer key, and bumps the count
// when the view is new, in one statement. Data-modifying WITH queries run
// to completion whether or not the final SELECT reads them. $3 is the
// active viewer's id (null when anonymous or disabled) and $4 whether that
// viewer is an admin.
const recordViewSQL = `
with target as (
	select c.id from clip c join "user" u on u.id = c.author_id
	where c.id = $1 and c.status = 'ready'
		and ($4::bool or c.author_id = $3::uuid or (c.privacy <> 'private' and u.disabled_at is null))
), counted as (
	insert into clip_view (clip_id, viewer_key, user_id)
	select id, $2, $5::uuid from target
	on conflict do nothing
	returning clip_id
), bumped as (
	update clip set view_count = view_count + 1
	where id in (select clip_id from counted)
	returning id
)
select exists (select 1 from target)`

// RecordView counts a view of a ready clip the viewer may see.
// Disabled accounts have anonymous access. Repeats by the same viewer
// succeed without counting. A clip the viewer may not engage with is a 404.
func (s *Service) RecordView(ctx context.Context, clipID string, viewer Viewer) error {
	var userID, activeID *string
	isAdmin := false
	if user := viewer.User; user != nil {
		userID = &user.ID
		if user.Active() {
			activeID = userID
			isAdmin = user.HasPerm(auth.PermClipsModerate)
		}
	}
	var found bool
	err := s.Pool.QueryRow(ctx, recordViewSQL, clipID, viewer.Key, activeID, isAdmin, userID).Scan(&found)
	if err != nil {
		return fmt.Errorf("record view of %s: %w", clipID, err)
	}
	if !found {
		return httpx.NotFound()
	}
	return nil
}
