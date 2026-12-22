package webhooks

import (
	"context"
	"fmt"
	"time"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/web/linkpreview"
)

// Events.
const (
	EventClipPublished = "clip.published"
	EventTest          = "test"
)

// TestMessageContent is what Discord and Fluxer receive from a test.
const TestMessageContent = "Funkbild webhook test — published clips will be posted here as links that unfurl into a playable preview."

// ClipPublishedPayload is the clip.published envelope generic webhooks
// receive (WebhookClipPublishedPayload).
type ClipPublishedPayload struct {
	Event      string        `json:"event"`
	DeliveryID string        `json:"deliveryId"`
	Timestamp  httpx.Time    `json:"timestamp"`
	Clip       PayloadClip   `json:"clip"`
	Author     PayloadAuthor `json:"author"`
}

// PayloadClip is the clip part of the envelope.
type PayloadClip struct {
	ID           string      `json:"id"`
	URL          string      `json:"url"`
	Title        string      `json:"title"`
	Description  *string     `json:"description"`
	Game         string      `json:"game"`
	DurationMs   *int32      `json:"durationMs"`
	ThumbnailURL *string     `json:"thumbnailUrl"`
	VideoURL     *string     `json:"videoUrl"`
	CreatedAt    httpx.Time  `json:"createdAt"`
	PublishedAt  *httpx.Time `json:"publishedAt"`
}

// PayloadAuthor is the author part of the envelope.
type PayloadAuthor struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	DisplayName *string `json:"displayName"`
	URL         string  `json:"url"`
}

// TestPayload is the test envelope (WebhookTestPayload).
type TestPayload struct {
	Event      string     `json:"event"`
	DeliveryID string     `json:"deliveryId"`
	Timestamp  httpx.Time `json:"timestamp"`
}

// announceableClipSQL reads, in one query, everything the envelope needs
// about a clip that may still be announced.
//
// Recheck visibility and the author’s preference on every attempt.
// Browser playback can start from the source while encoding
// continues, so the committed social-preview (og) rendition is required as
// well; it is also the video the envelope links. When several renditions
// are flagged, the first in rendition order wins, as for link previews.
const announceableClipSQL = `
select c.id, c.title, c.description, c.game, c.game_id, c.duration_ms, c.thumb_key,
	c.created_at, c.published_at, c.author_id, u.username, u.display_name,
	g.slug, og.name, og.storage_key
from clip c
	join "user" u on u.id = c.author_id
	left join game g on g.id = c.game_id
	join ` + clips.PreviewRenditionSQL + `
where c.id = $1 and c.status = 'ready' and c.privacy = 'public' and u.disabled_at is null
 and u.clip_announcements_enabled`

// ClipPublished builds the clip.published envelope, or nil when the clip is
// no longer announceable.
//
// It is re-checked at delivery time rather than trusted from the claim: a
// delivery may run long after the author took the clip back down, and
// announcing it then would leak a clip that is no longer public.
func ClipPublished(ctx context.Context, q db.Querier, origin, clipID, deliveryID string, announcedAt time.Time) (*ClipPublishedPayload, error) {
	var (
		c                                linkpreview.Clip
		description, game, gameID, thumb *string
		durationMs                       *int32
		createdAt                        time.Time
		publishedAt                      *time.Time
		authorID                         string
		displayName, gameSlug            *string
		ogName, ogKey                    string
	)
	err := q.QueryRow(ctx, announceableClipSQL, clipID).Scan(
		&c.ID, &c.Title, &description, &game, &gameID, &durationMs, &thumb,
		&createdAt, &publishedAt, &authorID, &c.AuthorUsername, &displayName,
		&gameSlug, &ogName, &ogKey,
	)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load announceable clip %s: %w", clipID, err)
	}
	c.Rendition = &linkpreview.Rendition{Name: ogName, Version: clips.AssetVersion(ogKey)}
	if thumb != nil && *thumb != "" {
		c.ThumbVersion = clips.AssetVersion(*thumb)
	}
	if gameSlug != nil {
		c.Game = &linkpreview.Game{Slug: *gameSlug}
	}

	_, profileURL := linkpreview.Provider(c.AuthorUsername, origin)
	payload := &ClipPublishedPayload{
		Event:      EventClipPublished,
		DeliveryID: deliveryID,
		Timestamp:  httpx.Time(announcedAt),
		Clip: PayloadClip{
			ID:          c.ID,
			URL:         linkpreview.Permalink(&c, origin),
			Title:       c.Title,
			Description: description,
			Game:        games.ClipGameName(gameID, game),
			DurationMs:  durationMs,
			CreatedAt:   httpx.Time(createdAt),
			PublishedAt: httpx.TimePtr(publishedAt),
		},
		Author: PayloadAuthor{
			ID:          authorID,
			Username:    c.AuthorUsername,
			DisplayName: displayName,
			URL:         profileURL,
		},
	}
	if poster := linkpreview.PosterURL(&c, origin); poster != "" {
		payload.Clip.ThumbnailURL = &poster
	}
	if video := linkpreview.VideoOf(&c, origin); video != nil {
		payload.Clip.VideoURL = &video.URL
	}
	return payload, nil
}

// MessageContent is what Discord and Fluxer post for an announcement: the
// canonical permalink, so the chat app unfurls the clip page's metadata into
// a link preview.
func MessageContent(p *ClipPublishedPayload) string {
	return p.Clip.URL
}
