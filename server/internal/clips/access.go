package clips

import (
	"context"
	"fmt"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
)

// Policy names what a caller wants to do with a clip. Privacy rules are the
// same for every policy; what differs is whether a clip that is not ready
// yet is readable by its owner and admins.
type Policy uint8

const (
	// PolicyMetadata reads the clip's JSON (getClip). Owners and admins may
	// read clips in any status.
	PolicyMetadata Policy = iota
	// PolicyEngagement records a view, and gates embeds and link previews:
	// ready clips only, for everyone.
	PolicyEngagement
	// PolicyStream serves playback bytes: ready clips only, for everyone.
	// Its not-ready denial says "Clip not ready".
	PolicyStream
	// PolicyOwnerAsset serves thumbnails, downloads, and the owner-only
	// original and waveform. Owners and admins may read clips in any status.
	PolicyOwnerAsset
)

func (p Policy) ownerMayReadUnready() bool {
	return p == PolicyMetadata || p == PolicyOwnerAsset
}

func (p Policy) notReadyMessage() string {
	if p == PolicyStream {
		return "Clip not ready"
	}
	return "Not found"
}

// Decision is a granted access: whether the viewer is the clip's owner or an
// admin. Both require an active account.
type Decision struct {
	IsOwner bool
	IsAdmin bool
}

// Subject is what a policy needs to know about a clip.
type Subject struct {
	AuthorID       string
	Privacy        string
	Status         string
	AuthorDisabled bool
}

// Evaluate applies a policy. Public clips are discoverable, unlisted clips
// are reachable by anyone with the id, and private clips are owner/admin
// only. A disabled author's clips are hidden from everyone else. Readiness
// stays policy specific so owners can still manage in-flight uploads.
// viewer is the session's account, nil when signed out; a disabled account
// counts as no owner or admin rights. Every denial is a 404, so a client
// cannot probe for clips it may not see. Blocks are not considered.
func Evaluate(policy Policy, viewer *auth.User, subject Subject) (Decision, error) {
	active := viewer != nil && viewer.Active()
	isOwner := active && viewer.ID == subject.AuthorID
	isAdmin := active && viewer.HasPerm(auth.PermClipsModerate)
	bypass := isOwner || isAdmin

	if !bypass && (subject.AuthorDisabled || subject.Privacy == PrivacyPrivate) {
		return Decision{}, httpx.NotFound()
	}
	if subject.Status != StatusReady && !(policy.ownerMayReadUnready() && bypass) {
		return Decision{}, httpx.NotFound(policy.notReadyMessage())
	}
	return Decision{IsOwner: isOwner, IsAdmin: isAdmin}, nil
}

// subject returns the policy inputs of a loaded clip.
func (c *Clip) subject() Subject {
	return Subject{AuthorID: c.AuthorID, Privacy: c.Privacy, Status: c.Status, AuthorDisabled: c.authorDisabled}
}

// Media is the server-side view of a clip that media routes serve from,
// with the viewer's granted access.
type Media struct {
	Subject
	Decision
	ID                string
	Title             string
	SourceKey         *string
	SourceContentType *string
	CutKey            *string
	WaveformKey       *string
	ThumbKey          *string
}

// CanManage reports whether the viewer owns the clip or is an admin; the
// original and waveform routes serve only them.
func (m *Media) CanManage() bool { return m.IsOwner || m.IsAdmin }

// Playback returns the default playback file: the trim cut when there is
// one, else the stored source. ok is false while nothing is committed.
func (m *Media) Playback() (Asset, bool) {
	return playbackAsset(m.SourceKey, m.SourceContentType, m.CutKey)
}

// Original returns the uncut stored source, which the owner's trim editor
// needs to expand a previous cut.
func (m *Media) Original() (Asset, bool) {
	return playbackAsset(m.SourceKey, m.SourceContentType, nil)
}

// Waveform returns the compact uncut source audio for the trim editor.
func (m *Media) Waveform() (Asset, bool) {
	if m.WaveformKey == nil {
		return Asset{}, false
	}
	return Asset{Key: *m.WaveformKey, ContentType: "audio/mp4"}, true
}

// CacheControl is the Cache-Control for this clip's playback bytes,
// downloads and renditions.
func (m *Media) CacheControl() string { return MediaCacheControl(m.Privacy) }

// ThumbnailCacheControl is the Cache-Control for this clip's thumbnail.
func (m *Media) ThumbnailCacheControl() string { return ThumbnailCacheControl(m.Privacy, m.Status) }

// DownloadFilename is the attachment name for this clip's download.
func (m *Media) DownloadFilename() string {
	return DownloadFilename(m.ID, m.Title, m.SourceContentType)
}

// Access loads the clip's media row and applies policy for viewer (nil when
// signed out) in one query. A missing or hidden clip is a 404 *httpx.Error.
func (s *Store) Access(ctx context.Context, clipID string, viewer *auth.User, policy Policy) (*Media, error) {
	if !httpx.IsUUID(clipID) {
		return nil, httpx.NotFound()
	}
	var m Media
	err := s.q.QueryRow(ctx, `
		select c.id, c.author_id, c.title, c.privacy, c.status, u.disabled_at is not null,
		       c.source_key, c.source_content_type, c.cut_key, c.waveform_key, c.thumb_key
		from clip c join "user" u on u.id = c.author_id
		where c.id = $1`, clipID,
	).Scan(&m.ID, &m.AuthorID, &m.Title, &m.Privacy, &m.Status, &m.AuthorDisabled,
		&m.SourceKey, &m.SourceContentType, &m.CutKey, &m.WaveformKey, &m.ThumbKey)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound()
	}
	if err != nil {
		return nil, fmt.Errorf("load clip media %s: %w", clipID, err)
	}
	m.Decision, err = Evaluate(policy, viewer, m.Subject)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// AccessRendition returns a playback asset and its Cache-Control. Check
// access to the clip before revealing whether the rendition exists.
func (s *Store) AccessRendition(ctx context.Context, clipID, name string, viewer *auth.User) (Asset, string, error) {
	if !httpx.IsUUID(clipID) {
		return Asset{}, "", httpx.NotFound()
	}
	var subject Subject
	var key *string
	err := s.q.QueryRow(ctx, `
		select c.author_id, c.privacy, c.status, u.disabled_at is not null, r.storage_key
		from clip c join "user" u on u.id = c.author_id
		left join clip_rendition r on r.clip_id = c.id and r.name = $2
		where c.id = $1`, clipID, name,
	).Scan(&subject.AuthorID, &subject.Privacy, &subject.Status, &subject.AuthorDisabled, &key)
	if db.IsNoRows(err) {
		return Asset{}, "", httpx.NotFound()
	}
	if err != nil {
		return Asset{}, "", fmt.Errorf("load clip rendition %s/%s: %w", clipID, name, err)
	}
	if _, err := Evaluate(PolicyStream, viewer, subject); err != nil {
		return Asset{}, "", err
	}
	if key == nil {
		return Asset{}, "", httpx.NotFound("Rendition unavailable")
	}
	return Asset{Key: *key, ContentType: "video/mp4"}, MediaCacheControl(subject.Privacy), nil
}
