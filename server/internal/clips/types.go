// Package clips handles clip reads, listings, shared metadata and mutation
// rules, and the in-process upload-queue event hub.
//
// A page of clips with their renditions, tags, game and author is one SQL
// statement: tags and renditions are aggregated per row by scalar subqueries
// that Postgres evaluates only for the rows that survive ORDER BY/LIMIT.
package clips

import (
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/users"
)

// Values of the clip.privacy column.
const (
	PrivacyPublic   = "public"
	PrivacyUnlisted = "unlisted"
	PrivacyPrivate  = "private"
)

// Values of the clip.status column.
const (
	StatusPending    = "pending"
	StatusProcessing = "processing"
	StatusReady      = "ready"
	StatusFailed     = "failed"
)

// Values of clip.media_kind, and the MediaFilter "all".
const (
	MediaVideo = "video"
	MediaImage = "image"
	MediaAll   = "all"
)

// Clip is the Clip schema. Every field is always encoded except Mentions,
// which only single-clip responses carry.
type Clip struct {
	MediaKind           string      `json:"mediaKind"`
	ID                  string      `json:"id"`
	AuthorID            string      `json:"authorId"`
	Title               string      `json:"title"`
	Description         *string     `json:"description"`
	Game                *string     `json:"game"`
	GameID              *string     `json:"gameId"`
	Privacy             string      `json:"privacy"`
	SourceContentType   *string     `json:"sourceContentType"`
	PlaybackContentType *string     `json:"playbackContentType"`
	PlaybackHDR         bool        `json:"playbackHdr"`
	PlaybackCodecs      *string     `json:"playbackCodecs"`
	SourceVideoCodec    *string     `json:"sourceVideoCodec"`
	SourceAudioCodec    *string     `json:"sourceAudioCodec"`
	SourceCodecs        *string     `json:"sourceCodecs"`
	SourceSizeBytes     *int64      `json:"sourceSizeBytes"`
	SourceDurationMs    *int32      `json:"sourceDurationMs"`
	SourceVersion       *string     `json:"sourceVersion"`
	WaveformVersion     *string     `json:"waveformVersion"`
	Renditions          []Rendition `json:"renditions"`
	DurationMs          *int32      `json:"durationMs"`
	Width               *int32      `json:"width"`
	Height              *int32      `json:"height"`
	// ThumbKey is "thumbnail" when the clip has one: the storage key itself
	// never leaves the server.
	ThumbKey          *string     `json:"thumbKey"`
	ThumbVersion      *string     `json:"thumbVersion"`
	ThumbBlurHash     *string     `json:"thumbBlurHash"`
	ViewCount         int32       `json:"viewCount"`
	TrimStartMs       *int32      `json:"trimStartMs"`
	TrimEndMs         *int32      `json:"trimEndMs"`
	Status            string      `json:"status"`
	EncodeActive      bool        `json:"encodeActive"`
	EncodeProgress    int32       `json:"encodeProgress"`
	EncodeStage       *string     `json:"encodeStage"`
	EncodeTier        *string     `json:"encodeTier"`
	EncodeTierIndex   *int32      `json:"encodeTierIndex"`
	EncodeTierCount   *int32      `json:"encodeTierCount"`
	FailureReason     *string     `json:"failureReason"`
	CreatedAt         httpx.Time  `json:"createdAt"`
	PublishedAt       *httpx.Time `json:"publishedAt"`
	UpdatedAt         httpx.Time  `json:"updatedAt"`
	AuthorUsername    string      `json:"authorUsername"`
	AuthorDisplayName *string     `json:"authorDisplayName"`
	AuthorImage       *string     `json:"authorImage"`
	GameRef           *games.Ref  `json:"gameRef"`
	// Mentions is nil in listings (omitted) and non-nil, possibly empty, in
	// single-clip responses.
	Mentions *[]users.Summary `json:"mentions,omitempty"`
	Tags     []string         `json:"tags"`

	authorDisabled bool
}

// Rendition is the ClipRendition schema.
type Rendition struct {
	HDR     bool   `json:"hdr"`
	Name    string `json:"name"`
	Height  int32  `json:"height"`
	Width   int32  `json:"width"`
	FPS     int32  `json:"fps"`
	Codecs  string `json:"codecs"`
	Version string `json:"version"`
}

// QueueClip is the QueueClip schema: a clip as the upload queue shows it.
type QueueClip struct {
	ID              string     `json:"id"`
	MediaKind       string     `json:"mediaKind"`
	Title           string     `json:"title"`
	Privacy         string     `json:"privacy"`
	Status          string     `json:"status"`
	EncodeActive    bool       `json:"encodeActive"`
	EncodeProgress  int32      `json:"encodeProgress"`
	EncodeStage     *string    `json:"encodeStage"`
	EncodeTier      *string    `json:"encodeTier"`
	EncodeTierIndex *int32     `json:"encodeTierIndex"`
	EncodeTierCount *int32     `json:"encodeTierCount"`
	FailureReason   *string    `json:"failureReason"`
	HasThumb        bool       `json:"hasThumb"`
	ThumbVersion    *string    `json:"thumbVersion"`
	ThumbBlurHash   *string    `json:"thumbBlurHash"`
	SourceVersion   *string    `json:"sourceVersion"`
	RenditionCount  int32      `json:"renditionCount"`
	CreatedAt       httpx.Time `json:"createdAt"`
	UpdatedAt       httpx.Time `json:"updatedAt"`
	GameID          *string    `json:"gameId"`
	GameSlug        *string    `json:"gameSlug"`
}
