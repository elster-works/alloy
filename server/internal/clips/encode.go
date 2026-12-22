package clips

import (
	"strconv"

	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/users"
)

// Clips are encoded by hand rather than through encoding/json's reflection,
// which was about a third of the CPU a listing request costs: a 24-clip page
// took about 150 µs to encode by reflection and about 55 µs here, with no
// allocations. httpx.JSON and httpx.Page use AppendJSON through
// httpx.JSONAppender, so handlers need nothing special.
//
// The output is byte for byte encoding/json's for the struct tags in
// types.go (and games.Ref, users.Summary). TestEncodeMatchesEncodingJSON
// builds values with every field set and with every field empty by
// reflection and fails when a field is added to one of these types without
// a line here.

// AppendJSON implements httpx.JSONAppender.
func (c *Clip) AppendJSON(dst []byte) ([]byte, error) {
	if c == nil {
		return append(dst, "null"...), nil
	}
	dst = appendText(dst, `{"mediaKind":`, c.MediaKind)
	dst = appendText(dst, `,"id":`, c.ID)
	dst = appendText(dst, `,"authorId":`, c.AuthorID)
	dst = appendText(dst, `,"title":`, c.Title)
	dst = appendStringPtr(dst, `,"description":`, c.Description)
	dst = appendStringPtr(dst, `,"game":`, c.Game)
	dst = appendStringPtr(dst, `,"gameId":`, c.GameID)
	dst = appendText(dst, `,"privacy":`, c.Privacy)
	dst = appendStringPtr(dst, `,"sourceContentType":`, c.SourceContentType)
	dst = appendStringPtr(dst, `,"playbackContentType":`, c.PlaybackContentType)
	dst = append(dst, `,"playbackHdr":`...)
	dst = strconv.AppendBool(dst, c.PlaybackHDR)
	dst = appendStringPtr(dst, `,"playbackCodecs":`, c.PlaybackCodecs)
	dst = appendStringPtr(dst, `,"sourceVideoCodec":`, c.SourceVideoCodec)
	dst = appendStringPtr(dst, `,"sourceAudioCodec":`, c.SourceAudioCodec)
	dst = appendStringPtr(dst, `,"sourceCodecs":`, c.SourceCodecs)
	dst = appendIntPtr(dst, `,"sourceSizeBytes":`, c.SourceSizeBytes)
	dst = appendIntPtr(dst, `,"sourceDurationMs":`, c.SourceDurationMs)
	dst = appendStringPtr(dst, `,"sourceVersion":`, c.SourceVersion)
	dst = appendStringPtr(dst, `,"waveformVersion":`, c.WaveformVersion)
	dst = append(dst, `,"renditions":`...)
	dst = appendList(dst, c.Renditions, appendRendition)
	dst = appendIntPtr(dst, `,"durationMs":`, c.DurationMs)
	dst = appendIntPtr(dst, `,"width":`, c.Width)
	dst = appendIntPtr(dst, `,"height":`, c.Height)
	dst = appendStringPtr(dst, `,"thumbKey":`, c.ThumbKey)
	dst = appendStringPtr(dst, `,"thumbVersion":`, c.ThumbVersion)
	dst = appendStringPtr(dst, `,"thumbBlurHash":`, c.ThumbBlurHash)
	dst = appendInt(dst, `,"viewCount":`, c.ViewCount)
	dst = appendIntPtr(dst, `,"trimStartMs":`, c.TrimStartMs)
	dst = appendIntPtr(dst, `,"trimEndMs":`, c.TrimEndMs)
	dst = appendText(dst, `,"status":`, c.Status)
	dst = append(dst, `,"encodeActive":`...)
	dst = strconv.AppendBool(dst, c.EncodeActive)
	dst = appendInt(dst, `,"encodeProgress":`, c.EncodeProgress)
	dst = appendStringPtr(dst, `,"encodeStage":`, c.EncodeStage)
	dst = appendStringPtr(dst, `,"encodeTier":`, c.EncodeTier)
	dst = appendIntPtr(dst, `,"encodeTierIndex":`, c.EncodeTierIndex)
	dst = appendIntPtr(dst, `,"encodeTierCount":`, c.EncodeTierCount)
	dst = appendStringPtr(dst, `,"failureReason":`, c.FailureReason)
	dst = append(dst, `,"createdAt":`...)
	dst = httpx.AppendJSONTime(dst, c.CreatedAt)
	dst = appendTimePtr(dst, `,"publishedAt":`, c.PublishedAt)
	dst = append(dst, `,"updatedAt":`...)
	dst = httpx.AppendJSONTime(dst, c.UpdatedAt)
	dst = appendText(dst, `,"authorUsername":`, c.AuthorUsername)
	dst = appendStringPtr(dst, `,"authorDisplayName":`, c.AuthorDisplayName)
	dst = appendStringPtr(dst, `,"authorImage":`, c.AuthorImage)
	dst = append(dst, `,"gameRef":`...)
	dst = appendGameRef(dst, c.GameRef)
	if c.Mentions != nil { // omitempty: absent in listings
		dst = append(dst, `,"mentions":`...)
		dst = appendList(dst, *c.Mentions, appendMention)
	}
	dst = append(dst, `,"tags":`...)
	dst = appendList(dst, c.Tags, func(dst []byte, s *string) []byte { return httpx.AppendJSONString(dst, *s) })
	return append(dst, '}'), nil
}

func appendRendition(dst []byte, r *Rendition) []byte {
	dst = append(dst, `{"hdr":`...)
	dst = strconv.AppendBool(dst, r.HDR)
	dst = appendText(dst, `,"name":`, r.Name)
	dst = appendInt(dst, `,"height":`, r.Height)
	dst = appendInt(dst, `,"width":`, r.Width)
	dst = appendInt(dst, `,"fps":`, r.FPS)
	dst = appendText(dst, `,"codecs":`, r.Codecs)
	dst = appendText(dst, `,"version":`, r.Version)
	return append(dst, '}')
}

// appendGameRef writes the games.Ref schema.
func appendGameRef(dst []byte, g *games.Ref) []byte {
	if g == nil {
		return append(dst, "null"...)
	}
	dst = appendText(dst, `{"id":`, g.ID)
	dst = appendIntPtr(dst, `,"steamgriddbId":`, g.SteamGridDBID)
	dst = appendText(dst, `,"source":`, g.Source)
	dst = appendText(dst, `,"name":`, g.Name)
	dst = appendText(dst, `,"slug":`, g.Slug)
	dst = appendTimePtr(dst, `,"releaseDate":`, g.ReleaseDate)
	dst = appendStringPtr(dst, `,"heroUrl":`, g.HeroURL)
	dst = appendStringPtr(dst, `,"heroBlurHash":`, g.HeroBlurHash)
	dst = appendStringPtr(dst, `,"gridUrl":`, g.GridURL)
	dst = appendStringPtr(dst, `,"gridBlurHash":`, g.GridBlurHash)
	dst = appendStringPtr(dst, `,"logoUrl":`, g.LogoURL)
	dst = appendStringPtr(dst, `,"iconUrl":`, g.IconURL)
	return append(dst, '}')
}

func appendMention(dst []byte, m *users.Summary) []byte {
	dst = appendText(dst, `{"id":`, m.ID)
	dst = appendText(dst, `,"username":`, m.Username)
	dst = appendStringPtr(dst, `,"displayName":`, m.DisplayName)
	dst = appendStringPtr(dst, `,"image":`, m.Image)
	return append(dst, '}')
}

func appendList[T any](dst []byte, items []T, write func([]byte, *T) []byte) []byte {
	if items == nil {
		return append(dst, "null"...)
	}
	dst = append(dst, '[')
	for i := range items {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = write(dst, &items[i])
	}
	return append(dst, ']')
}

func appendText(dst []byte, key, value string) []byte {
	return httpx.AppendJSONString(append(dst, key...), value)
}

func appendStringPtr(dst []byte, key string, s *string) []byte {
	dst = append(dst, key...)
	if s == nil {
		return append(dst, "null"...)
	}
	return httpx.AppendJSONString(dst, *s)
}

func appendInt(dst []byte, key string, n int32) []byte {
	return strconv.AppendInt(append(dst, key...), int64(n), 10)
}

func appendIntPtr[N int32 | int64](dst []byte, key string, n *N) []byte {
	dst = append(dst, key...)
	if n == nil {
		return append(dst, "null"...)
	}
	return strconv.AppendInt(dst, int64(*n), 10)
}

func appendTimePtr(dst []byte, key string, t *httpx.Time) []byte {
	dst = append(dst, key...)
	if t == nil {
		return append(dst, "null"...)
	}
	return httpx.AppendJSONTime(dst, *t)
}
