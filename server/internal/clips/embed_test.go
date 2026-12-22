package clips

import (
	"context"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/web/linkpreview"
)

// The link preview of a loaded clip must carry the same versions the Clip
// JSON advertises, or crawlers and the web app would request different URLs.
func TestPreviewClip(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	store := NewStore(pool)
	author := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "ann"})
	gameID := insertGame(t, pool, "Valorant", "valorant")

	id := insertClip(t, pool, seedClip{
		Author: author.ID, Title: `Ace "clutch"`, GameID: &gameID, Game: new("Valorant"),
		Codecs: new("hvc1"), CutKey: new("aa/bb/cut.mp4"), CutCodecs: new("avc1.640028,mp4a.40.2"),
		ThumbKey: new("aa/bb/thumb-1.jpg"), Width: new(int32(1920)), Height: new(int32(1080)),
	})
	insertRendition(t, pool, id, "1080p", 1080, 1920, 60, false, "avc1.640028")
	insertRendition(t, pool, id, "720p", 720, 1280, 30, true, "avc1.64001f")
	insertRendition(t, pool, id, "480p", 480, 854, 30, true, "avc1.64001f")

	loaded, _, err := store.Get(ctx, id, nil, PolicyEngagement)
	if err != nil || loaded == nil {
		t.Fatalf("Get = %v, %v", loaded, err)
	}
	got, err := store.PreviewClip(ctx, id)
	if err != nil || got == nil {
		t.Fatalf("PreviewClip = %v, %v", got, err)
	}
	if got.ID != id || got.Title != loaded.Title || got.AuthorUsername != "ann" || got.MediaKind != MediaVideo ||
		got.Game == nil || got.Game.Slug != "valorant" || got.Game.Name != "Valorant" || got.GameText != "Valorant" ||
		got.Width != 1920 || got.Height != 1080 || got.ThumbVersion != *loaded.ThumbVersion {
		t.Fatalf("PreviewClip = %+v", got)
	}
	// The first flagged rendition in playback order wins.
	og := loaded.Renditions[1]
	if r := got.Rendition; r == nil || r.Name != "720p" || r.Width != 1280 || r.Height != 720 || r.Version != og.Version {
		t.Fatalf("social rendition = %+v, want %+v", r, og)
	}

	const origin = "https://x.example"
	head := string(linkpreview.AppendHead(nil, got, origin))
	media := origin + "/api/v1/clips/"
	for _, want := range []string{
		`<meta property="og:url" content="https://x.example/games/valorant/clips/` + id + `" />`,
		`<meta property="og:image" content="` + media + id + "/media/thumbnail?v=" + *loaded.ThumbVersion + `" />`,
		`<meta property="og:video" content="` + media + id + "/media/renditions/" + og.Name + "?v=" + og.Version + `" />`,
		`<meta property="og:site_name" content="ann on Funkbild" />`,
	} {
		if !strings.Contains(head, want) {
			t.Errorf("head lacks %s\n%s", want, head)
		}
	}

	// Without an og rendition the decodable cut embeds, under the playback
	// version.
	plain := insertClip(t, pool, seedClip{
		Author: author.ID, Title: "plain", ContentType: new("video/x-matroska"), CutKey: new("aa/bb/cut2.mp4"), CutCodecs: new("avc1.640028"),
	})
	plainLoaded, _, err := store.Get(ctx, plain, nil, PolicyEngagement)
	testutil.NoError(t, err)
	plainPreview, err := store.PreviewClip(ctx, plain)
	testutil.NoError(t, err)
	video := linkpreview.VideoOf(plainPreview, origin)
	if video == nil || video.URL != media+plain+"/media/source?v="+*plainLoaded.SourceVersion {
		t.Errorf("VideoOf(cut) = %+v", video)
	}

	testutil.Exec(t, pool, `update clip set cut_codecs = 'hvc1.1', source_content_type='video/mp4',source_codecs='avc1.64001f' where id=$1`, plain)
	plainPreview, err = store.PreviewClip(ctx, plain)
	testutil.NoError(t, err)
	if video := linkpreview.VideoOf(plainPreview, origin); video != nil {
		t.Errorf("undecodable cut exposed the uncut source: %+v", video)
	}

	// Hidden clips and junk ids are nil without an error.
	private := insertClip(t, pool, seedClip{Author: author.ID, Title: "p", Privacy: PrivacyPrivate})
	for _, hidden := range []string{private, "not-a-uuid", "8d3c9a4e-0000-4000-8000-000000000000"} {
		if c, err := store.PreviewClip(ctx, hidden); c != nil || err != nil {
			t.Errorf("PreviewClip(%s) = %v, %v", hidden, c, err)
		}
	}
}
