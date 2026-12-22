package clips

import (
	"context"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/web/linkpreview"
)

// PreviewRenditionSQL selects the first social rendition in playback order.
// Webhook deliveries require a match. Permalinks can fall back to the source.
const PreviewRenditionSQL = `lateral (
	select r.name, r.storage_key, r.width, r.height from clip_rendition r
	where r.clip_id = c.id and r.is_og
	order by r.height desc, r.fps desc, r.name
	limit 1
) og on true`

// PreviewClip reads only the metadata needed for link previews and oEmbed.
// An anonymous visitor must be able to play the clip.
func (s *Store) PreviewClip(ctx context.Context, id string) (*linkpreview.Clip, error) {
	if !httpx.IsUUID(id) {
		return nil, nil
	}
	return loadByID(ctx, s.q, id, `
		select c.id, c.title, u.username, c.media_kind, coalesce(c.game,''), g.slug, g.name,
		       coalesce(c.width,0), coalesce(c.height,0), c.thumb_key,
		       c.source_key, c.source_content_type, c.source_codecs, c.cut_key, c.cut_codecs,
		       og.storage_key, og.name, coalesce(og.width,0), coalesce(og.height,0),
		       c.privacy, c.status, u.disabled_at is not null
		`+clipFrom+` left join `+PreviewRenditionSQL+` where c.id = $1`, decodePreview)
}

func decodePreview(r *rowReader) *linkpreview.Clip {
	c := linkpreview.Clip{
		ID: r.uuid(), Title: r.text(), AuthorUsername: r.text(), MediaKind: r.text(), GameText: r.text(),
	}
	slug, name := r.textBytes(), r.textBytes()
	c.Width, c.Height = int(r.int4()), int(r.int4())
	thumb := r.textBytes()
	key, contentType, codecs := r.textBytes(), r.textBytes(), r.textBytes()
	cut, cutCodecs := r.textBytes(), r.textBytes()
	ogKey, ogName := r.textBytes(), r.textBytes()
	ogWidth, ogHeight := r.int4(), r.int4()
	subject := Subject{Privacy: r.text(), Status: r.text(), AuthorDisabled: r.bool()}
	if _, err := Evaluate(PolicyEngagement, nil, subject); err != nil {
		return nil
	}
	if slug != nil {
		c.Game = &linkpreview.Game{Slug: r.str(slug), Name: r.str(name)}
	}
	if len(thumb) > 0 {
		c.ThumbVersion = r.version(thumb)
	}
	if ogKey != nil {
		c.Rendition = &linkpreview.Rendition{Name: r.str(ogName), Version: r.version(ogKey), Width: int(ogWidth), Height: int(ogHeight)}
	} else if len(cut) > 0 {
		c.PlaybackVersion, c.PlaybackContentType, c.PlaybackCodecs = r.version(cut), "video/mp4", r.str(cutCodecs)
	} else if len(key) > 0 {
		c.PlaybackVersion, c.PlaybackContentType, c.PlaybackCodecs = r.version(key), r.str(contentType), r.str(codecs)
	}
	return &c
}
