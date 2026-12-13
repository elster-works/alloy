package clips

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/testutil"
)

const validBlurHash = "LEHV6nWB2yk8pyo0adR*.7kCMdnj"

// clipRequired is the Clip schema's required list from api/openapi.yaml.
var clipRequired = []string{
	"mediaKind", "id", "authorId", "title", "description", "game", "gameId", "privacy",
	"sourceContentType", "playbackContentType", "sourceVideoCodec", "sourceAudioCodec",
	"sourceCodecs", "sourceSizeBytes", "sourceDurationMs", "sourceVersion", "waveformVersion",
	"renditions", "durationMs", "width", "height", "thumbKey", "thumbVersion", "thumbBlurHash",
	"viewCount", "trimStartMs", "trimEndMs", "status", "encodeActive", "encodeProgress",
	"encodeStage", "encodeTier", "encodeTierIndex", "encodeTierCount", "failureReason",
	"createdAt", "publishedAt", "updatedAt", "authorUsername", "authorDisplayName",
	"authorImage", "gameRef", "tags",
}

func toJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedCopy(s []string) []string {
	out := append([]string(nil), s...)
	sort.Strings(out)
	return out
}

func TestClipJSON(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	store := NewStore(pool)

	author := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "author", DisplayName: "The Author"})
	if _, err := pool.Exec(ctx, `update "user" set image = '/api/v1/assets/users/a.png' where id = $1`, author.ID); err != nil {
		t.Fatal(err)
	}
	zed := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "zed"})
	amy := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "amy", DisplayName: "Amy"})
	gameID := insertGame(t, pool, "Valorant", "valorant")

	published := time.Date(2026, 3, 1, 12, 30, 15, 123_000_000, time.UTC)
	id := insertClip(t, pool, seedClip{
		Author: author.ID, Title: "Ace", GameID: &gameID, Game: ptr("Valorant (old name)"),
		ViewCount: 7, PublishedAt: &published,
		SourceKey: ptr("clips/ace/source.mov"), ContentType: ptr("video/quicktime"),
		CutKey: ptr("clips/ace/cut.mp4"), CutCodecs: ptr("avc1.640028,mp4a.40.2"),
		Codecs: ptr("hvc1.1.6.L93.B0,mp4a.40.2"), ThumbKey: ptr("thumbs/ace.jpg"), BlurHash: ptr(validBlurHash),
		Waveform: ptr("clips/ace/waveform.m4a"), EncodeRun: true,
		Width: ptr(int32(1920)), Height: ptr(int32(1080)),
	})
	if _, err := pool.Exec(ctx, `update clip set description = 'desc', source_video_codec = 'hevc',
		source_audio_codec = 'aac', source_duration_ms = 45000, trim_start_ms = 1000, trim_end_ms = 31000,
		encode_progress = 42, encode_stage = 'encoding', encode_tier = '720p', encode_tier_index = 1,
		encode_tier_count = 3, failure_reason = 'ladder failed' where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	insertRendition(t, pool, id, "720p", 720, 1280, 30, false, "avc1.64001f,mp4a.40.2")
	insertRendition(t, pool, id, "1080p60", 1080, 1920, 60, true, "avc1.640028,mp4a.40.2")
	insertRendition(t, pool, id, "1080p-hevc", 1080, 1920, 30, false, "hvc1.1.6.L120.B0,mp4a.40.2")
	insertRendition(t, pool, id, "1080p", 1080, 1920, 30, false, "avc1.640028,mp4a.40.2")
	insertTags(t, pool, id, "ranked", "ace", "clutch")
	insertMention(t, pool, id, zed.ID)
	insertMention(t, pool, id, amy.ID)

	clip, decision, err := store.Get(ctx, id, &author, PolicyMetadata)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !decision.IsOwner || decision.IsAdmin {
		t.Fatalf("decision = %+v", decision)
	}
	got := toJSONMap(t, clip)
	wantKeys := sortedCopy(append(append([]string(nil), clipRequired...), "mentions"))
	if strings.Join(keys(got), ",") != strings.Join(wantKeys, ",") {
		t.Fatalf("keys:\n%v\nwant:\n%v", keys(got), wantKeys)
	}

	var row struct {
		createdAt, updatedAt time.Time
	}
	if err := pool.QueryRow(ctx, `select created_at, updated_at from clip where id = $1`, id).
		Scan(&row.createdAt, &row.updatedAt); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"mediaKind":           "video",
		"id":                  id,
		"authorId":            author.ID,
		"title":               "Ace",
		"description":         "desc",
		"game":                "Valorant (old name)",
		"gameId":              gameID,
		"privacy":             "public",
		"sourceContentType":   "video/quicktime",
		"playbackContentType": "video/mp4",
		"sourceVideoCodec":    "hevc",
		"sourceAudioCodec":    "aac",
		"sourceCodecs":        "hvc1.1.6.L93.B0,mp4a.40.2",
		"sourceSizeBytes":     float64(1234),
		"sourceDurationMs":    float64(45000),
		"sourceVersion":       AssetVersion("clips/ace/cut.mp4"),
		"waveformVersion":     AssetVersion("clips/ace/waveform.m4a"),
		"durationMs":          float64(30000),
		"width":               float64(1920),
		"height":              float64(1080),
		"thumbKey":            "thumbnail",
		"thumbVersion":        AssetVersion("thumbs/ace.jpg"),
		"thumbBlurHash":       validBlurHash,
		"viewCount":           float64(7),
		"trimStartMs":         float64(1000),
		"trimEndMs":           float64(31000),
		"status":              "ready",
		"encodeActive":        true,
		"encodeProgress":      float64(42),
		"encodeStage":         "encoding",
		"encodeTier":          "720p",
		"encodeTierIndex":     float64(1),
		"encodeTierCount":     float64(3),
		"failureReason":       "ladder failed",
		"createdAt":           httpx.Time(row.createdAt).String(),
		"publishedAt":         "2026-03-01T12:30:15.123Z",
		"updatedAt":           httpx.Time(row.updatedAt).String(),
		"authorUsername":      "author",
		"authorDisplayName":   "The Author",
		"authorImage":         "/api/v1/assets/users/a.png",
	}
	for name, value := range want {
		if fmt.Sprint(got[name]) != fmt.Sprint(value) {
			t.Errorf("%s = %#v, want %#v", name, got[name], value)
		}
	}
	if fmt.Sprint(got["tags"]) != "[ace clutch ranked]" {
		t.Errorf("tags = %v", got["tags"])
	}
	// Highest tier first: height desc, fps desc, then name.
	var names []string
	for _, r := range got["renditions"].([]any) {
		rendition := r.(map[string]any)
		names = append(names, rendition["name"].(string))
		if strings.Join(keys(rendition), ",") != "codecs,fps,height,name,version,width" {
			t.Errorf("rendition keys = %v", keys(rendition))
		}
		if rendition["version"] != AssetVersion("renditions/"+id+"/"+rendition["name"].(string)+".mp4") {
			t.Errorf("rendition version = %v", rendition["version"])
		}
	}
	if strings.Join(names, ",") != "1080p60,1080p,1080p-hevc,720p" {
		t.Errorf("rendition order = %v", names)
	}
	if og := ogRendition(clip); og == nil || og.Name != "1080p60" {
		t.Errorf("og rendition = %+v", og)
	}
	game := got["gameRef"].(map[string]any)
	if game["id"] != gameID || game["slug"] != "valorant" || game["name"] != "Valorant" ||
		game["heroBlurHash"] != nil || game["steamgriddbId"] != float64(4242) || len(game) != 12 {
		t.Errorf("gameRef = %v", game)
	}
	mentions := got["mentions"].([]any)
	if len(mentions) != 2 || mentions[0].(map[string]any)["username"] != "amy" ||
		mentions[0].(map[string]any)["displayName"] != "Amy" || mentions[1].(map[string]any)["displayName"] != nil {
		t.Errorf("mentions = %v", mentions)
	}

	// A bare pending upload: no game, no thumbnail, nothing committed.
	bare := insertClip(t, pool, seedClip{
		Author: author.ID, Title: "bare", Status: StatusPending, Unpublished: true,
		SourceKey: ptr(""), BlurHash: ptr(validBlurHash),
	})
	if _, err := pool.Exec(ctx, `update clip set source_key = null where id = $1`, bare); err != nil {
		t.Fatal(err)
	}
	clip, _, err = store.Get(ctx, bare, &author, PolicyMetadata)
	if err != nil {
		t.Fatal(err)
	}
	got = toJSONMap(t, clip)
	for _, name := range []string{"sourceVersion", "waveformVersion", "thumbKey", "thumbVersion",
		"thumbBlurHash", "gameRef", "gameId", "publishedAt", "description", "encodeStage"} {
		if value, ok := got[name]; !ok || value != nil {
			t.Errorf("bare %s = %#v, want null", name, value)
		}
	}
	if got["playbackContentType"] != "video/mp4" || got["encodeActive"] != false {
		t.Errorf("bare playbackContentType/encodeActive = %v/%v", got["playbackContentType"], got["encodeActive"])
	}
	for _, name := range []string{"renditions", "tags", "mentions"} {
		if list, ok := got[name].([]any); !ok || len(list) != 0 {
			t.Errorf("bare %s = %#v, want []", name, got[name])
		}
	}

	// Listings omit mentions.
	var w Where
	w.And("c.id = " + w.Arg(id))
	listed, err := store.List(ctx, &Query{Where: w})
	if err != nil || len(listed) != 1 {
		t.Fatalf("List = %v, %v", listed, err)
	}
	got = toJSONMap(t, listed[0])
	if strings.Join(keys(got), ",") != strings.Join(sortedCopy(clipRequired), ",") {
		t.Fatalf("listing keys = %v", keys(got))
	}
}

type viewerKind string

const (
	viewerAnon          viewerKind = "anonymous"
	viewerAuthor        viewerKind = "author"
	viewerOther         viewerKind = "other"
	viewerBlocked       viewerKind = "blocked other"
	viewerAdmin         viewerKind = "admin"
	viewerDisabledAdmin viewerKind = "disabled admin"
)

// expectAccess restates the spec's access rules independently of Evaluate.
func expectAccess(policy Policy, viewer viewerKind, privacy, status string, authorDisabled bool) (bool, string) {
	// The disabled-author fixture's own account is disabled, so as a viewer
	// it never gets owner rights; the "author" viewer below is the enabled one.
	privileged := viewer == viewerAdmin || (viewer == viewerAuthor && !authorDisabled)
	if (authorDisabled || privacy == PrivacyPrivate) && !privileged {
		return false, "Not found"
	}
	if status != StatusReady {
		if (policy == PolicyMetadata || policy == PolicyOwnerAsset) && privileged {
			return true, ""
		}
		if policy == PolicyStream {
			return false, "Clip not ready"
		}
		return false, "Not found"
	}
	return true, ""
}

func TestVisibility(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	store := NewStore(pool)

	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	disabledAuthor := testutil.CreateUser(t, pool, testutil.UserOptions{Status: "disabled"})
	viewers := map[viewerKind]*auth.User{viewerAnon: nil, viewerAuthor: &author}
	for kind, opts := range map[viewerKind]testutil.UserOptions{
		viewerOther:         {},
		viewerBlocked:       {},
		viewerAdmin:         {Role: "admin"},
		viewerDisabledAdmin: {Role: "admin", Status: "disabled"},
	} {
		user := testutil.CreateUser(t, pool, opts)
		viewers[kind] = &user
	}
	// Blocks are not part of clip access: a blocked viewer sees what anyone
	// else sees.
	if _, err := pool.Exec(ctx, `insert into block (blocker_id, blocked_id) values ($1, $2), ($2, $1)`,
		author.ID, viewers[viewerBlocked].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into block (blocker_id, blocked_id) values ($1, $2)`,
		disabledAuthor.ID, viewers[viewerBlocked].ID); err != nil {
		t.Fatal(err)
	}

	type fixture struct {
		id, privacy, status string
		authorDisabled      bool
	}
	var fixtures []fixture
	for _, disabled := range []bool{false, true} {
		owner := author.ID
		if disabled {
			owner = disabledAuthor.ID
		}
		for _, privacy := range []string{PrivacyPublic, PrivacyUnlisted, PrivacyPrivate} {
			for _, status := range []string{StatusPending, StatusProcessing, StatusReady, StatusFailed} {
				id := insertClip(t, pool, seedClip{Author: owner, Title: privacy + "-" + status, Privacy: privacy,
					Status: status, ThumbKey: ptr("t.jpg")})
				fixtures = append(fixtures, fixture{id, privacy, status, disabled})
			}
		}
	}

	policies := map[Policy]string{
		PolicyMetadata: "metadata", PolicyEngagement: "engagement", PolicyStream: "stream", PolicyOwnerAsset: "ownerAsset",
	}
	for _, f := range fixtures {
		for kind, viewer := range viewers {
			for policy, policyName := range policies {
				name := fmt.Sprintf("%s/%s/%s/disabledAuthor=%v/%s", policyName, f.privacy, f.status, f.authorDisabled, kind)
				wantOK, wantMsg := expectAccess(policy, kind, f.privacy, f.status, f.authorDisabled)

				media, err := store.Access(ctx, f.id, viewer, policy)
				checkAccess(t, name+" Access", err, wantOK, wantMsg)
				if err == nil {
					wantManage := kind == viewerAdmin || (kind == viewerAuthor && !f.authorDisabled)
					if media.CanManage() != wantManage {
						t.Errorf("%s: CanManage = %v", name, media.CanManage())
					}
				}

				_, _, err = store.Get(ctx, f.id, viewer, policy)
				checkAccess(t, name+" Get", err, wantOK, wantMsg)
			}
		}
		embeddable, err := store.Embeddable(ctx, f.id)
		if err != nil {
			t.Fatal(err)
		}
		wantEmbed, _ := expectAccess(PolicyEngagement, viewerAnon, f.privacy, f.status, f.authorDisabled)
		if (embeddable != nil) != wantEmbed {
			t.Errorf("Embeddable(%s-%s, disabled=%v) = %v", f.privacy, f.status, f.authorDisabled, embeddable != nil)
		}
		if embeddable != nil && embeddable.Mentions != nil {
			t.Error("Embeddable carries mentions")
		}
	}

	if _, _, err := store.Get(ctx, "8d3c9a4e-0000-4000-8000-000000000000", nil, PolicyMetadata); !isStatus(err, 404) {
		t.Errorf("missing clip: %v", err)
	}
	if _, _, err := store.Get(ctx, "not-a-uuid", nil, PolicyMetadata); !isStatus(err, 404) {
		t.Errorf("bad id: %v", err)
	}
}

func isStatus(err error, status int) bool {
	apiErr, ok := httpx.AsError(err)
	return ok && apiErr.Status == status
}

func checkAccess(t *testing.T, name string, err error, wantOK bool, wantMsg string) {
	t.Helper()
	if wantOK {
		if err != nil {
			t.Errorf("%s: denied: %v", name, err)
		}
		return
	}
	apiErr, ok := httpx.AsError(err)
	if !ok || apiErr.Status != 404 || apiErr.Code != "not_found" || apiErr.Message != wantMsg {
		t.Errorf("%s: err = %v, want 404 %q", name, err, wantMsg)
	}
}

func TestAccessRenditionAndMedia(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	store := NewStore(pool)
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	id := insertClip(t, pool, seedClip{Author: author.ID, Title: "my clip", Privacy: PrivacyUnlisted,
		CutKey: ptr("cut.mp4"), Waveform: ptr("w.m4a"), ThumbKey: ptr("t.jpg")})
	insertRendition(t, pool, id, "720p", 720, 1280, 30, true, "avc1")

	media, rendition, err := store.AccessRendition(ctx, id, "720p", nil, PolicyStream)
	if err != nil || rendition.Name != "720p" || !rendition.OG || rendition.Asset().Key != "renditions/"+id+"/720p.mp4" {
		t.Fatalf("AccessRendition = %+v, %+v, %v", media, rendition, err)
	}
	if media.CacheControl() != "private, no-cache, must-revalidate" ||
		media.ThumbnailCacheControl() != "private, no-cache, must-revalidate" {
		t.Errorf("cache control for unlisted = %q / %q", media.CacheControl(), media.ThumbnailCacheControl())
	}
	if _, _, err := store.AccessRendition(ctx, id, "4k", nil, PolicyStream); !isStatus(err, 404) ||
		err.(*httpx.Error).Message != "Rendition unavailable" {
		t.Errorf("missing rendition: %v", err)
	}
	if asset, ok := media.Playback(); !ok || asset.Key != "cut.mp4" || asset.ContentType != "video/mp4" ||
		asset.ETag("src") != `"src-`+AssetVersion("cut.mp4")+`"` {
		t.Errorf("Playback = %+v", asset)
	}
	if asset, ok := media.Original(); !ok || asset.Key != "clips/my clip/source.mp4" {
		t.Errorf("Original = %+v", asset)
	}
	if media.DownloadFilename() != "my clip.mp4" || media.CanManage() {
		t.Errorf("DownloadFilename = %q, CanManage = %v", media.DownloadFilename(), media.CanManage())
	}
	if ThumbnailCacheControl(PrivacyPublic, StatusReady) != "public, no-cache, must-revalidate" ||
		ThumbnailCacheControl(PrivacyPublic, StatusProcessing) != "private, no-cache, must-revalidate" {
		t.Error("ThumbnailCacheControl")
	}

}

// listingFixture seeds clips for listing tests, with ties on publishedAt and
// viewCount, plus rows no public listing may return.
func listingFixture(t *testing.T) (*Store, []string, func(string) string) {
	t.Helper()
	pool := testutil.DB(t)
	store := NewStore(pool)
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	disabled := testutil.CreateUser(t, pool, testutil.UserOptions{Status: "disabled"})
	base := time.Date(2026, 5, 1, 10, 0, 0, 123456000, time.UTC)

	titles := map[string]string{}
	var listed []string
	add := func(title string, minutes, views int, opts ...func(*seedClip)) {
		published := base.Add(time.Duration(minutes) * time.Minute)
		c := seedClip{Author: author.ID, Title: title, PublishedAt: &published, ViewCount: views}
		for _, opt := range opts {
			opt(&c)
		}
		id := insertClip(t, pool, c)
		titles[id] = title
		if len(opts) == 0 {
			listed = append(listed, id)
		}
	}
	// Three clips share a publish time and two a view count, so the id
	// tie-breaks decide.
	add("a", 0, 5)
	add("b", 10, 5)
	add("c", 10, 9)
	add("d", 10, 1)
	add("e", 20, 9)
	add("f", 30, 0)
	add("g", 40, 5)
	add("unlisted", 50, 100, func(c *seedClip) { c.Privacy = PrivacyUnlisted })
	add("private", 50, 100, func(c *seedClip) { c.Privacy = PrivacyPrivate })
	add("processing", 50, 100, func(c *seedClip) { c.Status = StatusProcessing })
	add("disabled", 50, 100, func(c *seedClip) { c.Author = disabled.ID })
	add("image", 50, 100, func(c *seedClip) { c.MediaKind = MediaImage })
	return store, listed, func(id string) string { return titles[id] }
}

func TestListPageSorts(t *testing.T) {
	store, listed, title := listingFixture(t)
	ctx := context.Background()

	byID := func(ids []string) []string {
		out := make([]string, len(ids))
		for i, id := range ids {
			out[i] = title(id)
		}
		return out
	}
	expected := func(sortMode Sort, clips []Clip) []string {
		sorted := append([]Clip(nil), clips...)
		sort.SliceStable(sorted, func(i, j int) bool {
			a, b := sorted[i], sorted[j]
			if sortMode == SortTop && a.ViewCount != b.ViewCount {
				return a.ViewCount > b.ViewCount
			}
			pa, pb := time.Time(*a.PublishedAt), time.Time(*b.PublishedAt)
			if !pa.Equal(pb) {
				return pa.After(pb)
			}
			return a.ID < b.ID
		})
		out := make([]string, len(sorted))
		for i, c := range sorted {
			out[i] = c.ID
		}
		return out
	}

	all, err := store.ListByIDs(ctx, listed, nil)
	if err != nil || len(all) != len(listed) {
		t.Fatalf("ListByIDs = %d, %v", len(all), err)
	}
	for i := range all {
		if all[i].ID != listed[i] {
			t.Fatalf("ListByIDs order differs at %d", i)
		}
	}

	for _, sortMode := range []Sort{SortRecent, SortTop} {
		for _, limit := range []int{1, 2, 3, 7, 50} {
			var w Where
			PublicListing(&w, MediaVideo)
			var got []string
			cursor := ""
			pages := 0
			for {
				page, err := store.ListPage(ctx, w, sortMode, cursor, limit)
				if err != nil {
					t.Fatalf("%s limit %d: %v", sortMode, limit, err)
				}
				pages++
				if len(page.Items) > limit {
					t.Fatalf("page of %d > limit %d", len(page.Items), limit)
				}
				for _, c := range page.Items {
					got = append(got, c.ID)
				}
				if page.NextCursor == nil {
					break
				}
				cursor = *page.NextCursor
				if pages > 20 {
					t.Fatal("cursor does not advance")
				}
			}
			want := expected(sortMode, all)
			if strings.Join(byID(got), ",") != strings.Join(byID(want), ",") {
				t.Errorf("%s limit %d: got %v, want %v", sortMode, limit, byID(got), byID(want))
			}
		}
	}

	// media=all also lists the screenshot, media=image only it.
	var w Where
	PublicListing(&w, MediaImage)
	page, err := store.ListPage(ctx, w, SortRecent, "", 10)
	if err != nil || len(page.Items) != 1 || title(page.Items[0].ID) != "image" || page.NextCursor != nil {
		t.Errorf("media=image: %v, %v", page.Items, err)
	}
	w = Where{}
	PublicListing(&w, MediaAll)
	page, err = store.ListPage(ctx, w, SortRecent, "", 50)
	if err != nil || len(page.Items) != len(listed)+1 {
		t.Errorf("media=all: %d items, %v", len(page.Items), err)
	}
}

func TestTagAndMentionFilters(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	store := NewStore(pool)
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	tagged := testutil.CreateUser(t, pool, testutil.UserOptions{})
	a := insertClip(t, pool, seedClip{Author: author.ID, Title: "a"})
	b := insertClip(t, pool, seedClip{Author: author.ID, Title: "b"})
	insertTags(t, pool, a, "ace", "ranked")
	insertTags(t, pool, b, "ranked")
	insertMention(t, pool, b, tagged.ID)

	count := func(build func(*Where)) int {
		var w Where
		PublicListing(&w, MediaVideo)
		build(&w)
		clips, err := store.List(ctx, &Query{Where: w, OrderBy: SortRecent.OrderBy()})
		if err != nil {
			t.Fatal(err)
		}
		return len(clips)
	}
	if n := count(func(w *Where) { HasTag(w, "#ACE") }); n != 1 {
		t.Errorf("#ACE matched %d", n)
	}
	if n := count(func(w *Where) { HasTag(w, "ranked") }); n != 2 {
		t.Errorf("ranked matched %d", n)
	}
	if n := count(func(w *Where) { HasTag(w, "#!!") }); n != 0 {
		t.Errorf("unusable tag matched %d", n)
	}

}

func TestProfilePaging(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	store := NewStore(pool)
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	base := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	var ids []string
	for i := 0; i < 5; i++ {
		published := base.Add(time.Duration(i) * time.Minute)
		ids = append(ids, insertClip(t, pool, seedClip{Author: author.ID, Title: fmt.Sprint(i), PublishedAt: &published}))
	}
	// A never-published upload sorts by its upload time.
	created := base.Add(150 * time.Second)
	upload := insertClip(t, pool, seedClip{Author: author.ID, Title: "upload", Unpublished: true,
		Status: StatusProcessing, CreatedAt: &created})

	var w Where
	w.And("c.author_id = " + w.Arg(author.ID))
	var got []string
	cursor := ""
	for {
		page, err := store.ListProfilePage(ctx, w, ProfileSortOldest, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range page.Items {
			got = append(got, c.ID)
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	want := []string{ids[0], ids[1], ids[2], upload, ids[3], ids[4]}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("oldest order = %v, want %v", got, want)
	}
	if _, err := store.ListProfilePage(ctx, w, ProfileSortRecent, "garbage!", 2); !isCode(err, "invalid_cursor") {
		t.Errorf("bad profile cursor: %v", err)
	}
}

func TestProfilePagingAcrossChanges(t *testing.T) {
	pool := testutil.DB(t)
	ctx := t.Context()
	store := NewStore(pool)
	base := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	for _, order := range []string{ProfileSortRecent, ProfileSortOldest, ProfileSortViews} {
		t.Run(order, func(t *testing.T) {
			user := testutil.CreateUser(t, pool, testutil.UserOptions{})
			var w Where
			w.And("c.author_id = " + w.Arg(user.ID))
			read := func(raw string, limit int) httpx.Page[Clip] {
				t.Helper()
				page, err := store.ListProfilePage(ctx, w, order, raw, limit)
				if err != nil {
					t.Fatal(err)
				}
				return page
			}
			for i, views := range []int{9, 9, 1, 7, 9, 9} {
				// Include tied rows and pending uploads within the same millisecond.
				created := base.Add(time.Duration(i/2+1) * time.Microsecond)
				insertClip(t, pool, seedClip{Author: user.ID, ViewCount: views, CreatedAt: &created, Unpublished: true, Status: StatusProcessing})
			}
			all := read("", 10).Items
			first := read("", 2)
			if first.NextCursor == nil {
				t.Fatal("missing continuation")
			}
			if _, err := store.ListProfilePage(ctx, w, order, encodeRaw(`{"offset":2}`), 1); !isCode(err, "invalid_cursor") {
				t.Fatalf("offset cursor: %v", err)
			}
			other := ProfileSortRecent
			if order == other {
				other = ProfileSortOldest
			}
			if _, err := store.ListProfilePage(ctx, w, other, *first.NextCursor, 2); !isCode(err, "invalid_cursor") {
				t.Fatalf("reused %s cursor for %s: %v", order, other, err)
			}
			// Insert a row before the page boundary. It should not push the
			// last row of the previous page onto this one.
			published := base.Add(time.Second)
			if order == ProfileSortOldest {
				published = base.Add(-time.Second)
			}
			inserted := insertClip(t, pool, seedClip{Author: user.ID, ViewCount: 10, PublishedAt: &published})
			continued := read(*first.NextCursor, 1)
			if len(continued.Items) != 1 || continued.Items[0].ID != all[2].ID {
				t.Fatal("page shifted after insertion")
			}
			if _, err := pool.Exec(ctx, "delete from clip where id in ($1,$2)", inserted, first.Items[1].ID); err != nil {
				t.Fatal(err)
			}
			next := *first.NextCursor
			for i := 2; i < len(all); i++ {
				page := read(next, 1)
				if len(page.Items) != 1 || page.Items[0].ID != all[i].ID {
					t.Fatalf("lost row %d after deleting the page boundary", i)
				}
				if i == len(all)-1 {
					if page.NextCursor != nil {
						t.Fatal("unexpected continuation")
					}
				} else {
					if page.NextCursor == nil {
						t.Fatal("early end")
					}
					next = *page.NextCursor
				}
			}
		})
	}
}

func isCode(err error, code string) bool {
	apiErr, ok := httpx.AsError(err)
	return ok && apiErr.Code == code
}

func TestCursorRejection(t *testing.T) {
	store, _, _ := listingFixture(t)
	ctx := context.Background()
	var w Where
	PublicListing(&w, MediaVideo)
	first, err := store.ListPage(ctx, w, SortRecent, "", 2)
	if err != nil || first.NextCursor == nil {
		t.Fatal(err)
	}
	topFirst, err := store.ListPage(ctx, w, SortTop, "", 2)
	if err != nil || topFirst.NextCursor == nil {
		t.Fatal(err)
	}
	enc := func(s string) string { return encodeRaw(s) }
	id := "0b8f8f4e-3a52-4f43-9d7c-6d2a5d1e4f10"
	bad := map[string]struct {
		cursor string
		sort   Sort
	}{
		"not base64":         {"!!!", SortRecent},
		"padded":             {enc(`{"v":1}`) + "=", SortRecent},
		"not json":           {enc("hello"), SortRecent},
		"array":              {enc(`[1,2]`), SortRecent},
		"empty object":       {enc(`{}`), SortRecent},
		"wrong version":      {enc(`{"v":2,"sort":"recent","publishedAt":"2026-01-01T00:00:00.000Z","id":"` + id + `"}`), SortRecent},
		"version as string":  {enc(`{"v":"1","sort":"recent","publishedAt":"2026-01-01T00:00:00.000Z","id":"` + id + `"}`), SortRecent},
		"bad date":           {enc(`{"v":1,"sort":"recent","publishedAt":"yesterday","id":"` + id + `"}`), SortRecent},
		"year 10000":         {enc(`{"v":1,"sort":"recent","publishedAt":"+010000-01-01T00:00:00.000Z","id":"` + id + `"}`), SortRecent},
		"blank id":           {enc(`{"v":1,"sort":"recent","publishedAt":"2026-01-01T00:00:00.000Z","id":"  "}`), SortRecent},
		"non-uuid id":        {enc(`{"v":1,"sort":"recent","publishedAt":"2026-01-01T00:00:00.000Z","id":"x"}`), SortRecent},
		"top without views":  {enc(`{"v":1,"sort":"top","publishedAt":"2026-01-01T00:00:00.000Z","id":"` + id + `"}`), SortTop},
		"negative views":     {enc(`{"v":1,"sort":"top","publishedAt":"2026-01-01T00:00:00.000Z","id":"` + id + `","viewCount":-1}`), SortTop},
		"fractional views":   {enc(`{"v":1,"sort":"top","publishedAt":"2026-01-01T00:00:00.000Z","id":"` + id + `","viewCount":1.5}`), SortTop},
		"recent cursor, top": {*first.NextCursor, SortTop},
		"top cursor, recent": {*topFirst.NextCursor, SortRecent},
	}
	for name, c := range bad {
		if _, err := store.ListPage(ctx, w, c.sort, c.cursor, 2); !isCode(err, "invalid_cursor") {
			t.Errorf("%s: err = %v, want invalid_cursor", name, err)
		}
	}
	// Cursor contents match the documented payload.
	fields := map[string]any{}
	decoded, _ := decodeRaw(*topFirst.NextCursor)
	if err := json.Unmarshal(decoded, &fields); err != nil {
		t.Fatal(err)
	}
	if strings.Join(keys(fields), ",") != "id,publishedAt,sort,v,viewCount" || fields["sort"] != "top" || fields["v"] != float64(1) {
		t.Errorf("top cursor payload = %v", fields)
	}
}

func TestQueryCount(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	counter := &countingQuerier{q: pool}
	store := NewStore(counter)
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	mentioned := testutil.CreateUser(t, pool, testutil.UserOptions{})
	gameID := insertGame(t, pool, "G", "g")
	var first string
	for i := 0; i < 30; i++ {
		id := insertClip(t, pool, seedClip{Author: author.ID, Title: fmt.Sprint(i), GameID: &gameID, ThumbKey: ptr("t")})
		insertRendition(t, pool, id, "1080p", 1080, 1920, 60, true, "avc1")
		insertRendition(t, pool, id, "720p", 720, 1280, 30, false, "avc1")
		insertTags(t, pool, id, "a", "b")
		insertMention(t, pool, id, mentioned.ID)
		if first == "" {
			first = id
		}
	}
	for _, limit := range []int{1, 5, 24} {
		counter.count.Store(0)
		var w Where
		PublicListing(&w, MediaVideo)
		page, err := store.ListPage(ctx, w, SortTop, "", limit)
		if err != nil || len(page.Items) != limit || len(page.Items[0].Renditions) != 2 || len(page.Items[0].Tags) != 2 {
			t.Fatalf("limit %d: %v", limit, err)
		}
		if n := counter.count.Load(); n != 1 {
			t.Errorf("listing %d clips took %d queries, want 1", limit, n)
		}
	}
	counter.count.Store(0)
	clip, _, err := store.Get(ctx, first, nil, PolicyMetadata)
	if err != nil || len(*clip.Mentions) != 1 {
		t.Fatal(err)
	}
	if n := counter.count.Load(); n != 1 {
		t.Errorf("Get took %d queries, want 1", n)
	}
}

func TestQueueSnapshot(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	someoneElse := testutil.CreateUser(t, pool, testutil.UserOptions{})
	gameID := insertGame(t, pool, "G", "g-slug")
	base := time.Now().Add(-48 * time.Hour)
	at := func(minutes int) *time.Time {
		v := base.Add(time.Duration(minutes) * time.Minute)
		return &v
	}

	// 55 idle clips, so the recent part is capped at 50.
	var idle []string
	for i := 0; i < 55; i++ {
		idle = append(idle, insertClip(t, pool, seedClip{Author: author.ID, Title: fmt.Sprint("idle", i), CreatedAt: at(100 + i)}))
	}
	// Old active work is always included, ahead of the history.
	oldActive := insertClip(t, pool, seedClip{Author: author.ID, Title: "old-active", Status: StatusProcessing, CreatedAt: at(0), Unpublished: true})
	dismissedActive := insertClip(t, pool, seedClip{Author: author.ID, Title: "dismissed-active", EncodeRun: true, Dismissed: true, CreatedAt: at(1)})
	dismissedIdle := insertClip(t, pool, seedClip{Author: author.ID, Title: "dismissed-idle", Dismissed: true, CreatedAt: at(1000)})
	recentActive := insertClip(t, pool, seedClip{Author: author.ID, Title: "recent-active", Status: StatusPending, CreatedAt: at(999), Unpublished: true,
		GameID: &gameID, ThumbKey: ptr("thumb"), BlurHash: ptr("bad")})
	insertClip(t, pool, seedClip{Author: someoneElse.ID, Title: "not mine", Status: StatusPending})
	if _, err := pool.Exec(ctx, `update clip set updated_at = created_at`); err != nil {
		t.Fatal(err)
	}

	snapshot, err := QueueSnapshot(ctx, pool, author.ID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range snapshot {
		ids = append(ids, c.ID)
	}
	// Active part by updated_at desc, then recent visible by created_at desc,
	// where recent-active took one of the 50 slots before being dropped.
	want := []string{recentActive, dismissedActive, oldActive}
	for i := 54; i >= 6; i-- {
		want = append(want, idle[i])
	}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("snapshot (%d rows) = %v\nwant (%d rows) = %v", len(ids), ids, len(want), want)
	}
	for _, c := range snapshot {
		if c.ID == dismissedIdle {
			t.Fatal("dismissed idle clip in snapshot")
		}
	}
	first := toJSONMap(t, snapshot[0])
	if first["gameSlug"] != "g-slug" || first["hasThumb"] != true || first["thumbVersion"] != AssetVersion("thumb") ||
		first["thumbBlurHash"] != nil || first["status"] != "pending" || len(first) != 17 {
		t.Errorf("queue clip JSON = %v", first)
	}

	if row, err := QueueClipByID(ctx, pool, dismissedIdle); err != nil || row != nil {
		t.Errorf("QueueClipByID(dismissed idle) = %v, %v", row, err)
	}
	if row, err := QueueClipByID(ctx, pool, dismissedActive); err != nil || row == nil || !row.EncodeActive {
		t.Errorf("QueueClipByID(dismissed active) = %v, %v", row, err)
	}
}

func TestEventJSON(t *testing.T) {
	cases := map[string]QueueEvent{
		`{"type":"progress","id":"c","encodeProgress":0}`: QueueProgress{ID: "c"},
		`{"type":"remove","id":"c"}`:                      QueueRemove{ID: "c"},
	}
	for want, event := range cases {
		data, err := json.Marshal(event)
		if err != nil || string(data) != want {
			t.Errorf("%T = %s, %v", event, data, err)
		}
	}
	data, _ := json.Marshal(QueueUpsert{Clip: QueueClip{ID: "c"}})
	if !strings.HasPrefix(string(data), `{"type":"upsert","clip":{"id":"c",`) {
		t.Errorf("upsert = %s", data)
	}
}

func encodeRaw(s string) string { return rawURL.EncodeToString([]byte(s)) }

func decodeRaw(s string) ([]byte, error) { return rawURL.DecodeString(s) }

var rawURL = base64.RawURLEncoding
