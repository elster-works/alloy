package clips

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

const validBlurHash = "LEHV6nWB2yk8pyo0adR*.7kCMdnj"

func toJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	testutil.NoError(t, err)
	var out map[string]any
	testutil.NoError(t, json.Unmarshal(data, &out))
	return out
}

func keys(m map[string]any) []string {
	return slices.Sorted(maps.Keys(m))
}

func TestClipJSON(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	store := NewStore(pool)

	author := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "author", DisplayName: "The Author"})
	testutil.Exec(t, pool, `update "user" set image = '/api/v1/assets/users/a.png' where id = $1`, author.ID)
	zed := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "zed"})
	amy := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "amy", DisplayName: "Amy"})
	gameID := insertGame(t, pool, "Valorant", "valorant")

	published := time.Date(2026, 3, 1, 12, 30, 15, 123_000_000, time.UTC)
	id := insertClip(t, pool, seedClip{
		Author: author.ID, Title: "Ace", GameID: &gameID, Game: new("Valorant (old name)"),
		ViewCount: 7, PublishedAt: &published,
		SourceKey: new("clips/ace/source.mov"), ContentType: new("video/quicktime"),
		CutKey: new("clips/ace/cut.mp4"), CutCodecs: new("avc1.640028,mp4a.40.2"),
		Codecs: new("hvc1.1.6.L93.B0,mp4a.40.2"), ThumbKey: new("thumbs/ace.jpg"), BlurHash: new(validBlurHash),
		Waveform: new("clips/ace/waveform.m4a"), EncodeRun: true,
		Width: new(int32(1920)), Height: new(int32(1080)),
	})
	testutil.Exec(t, pool, `update clip set description = 'desc', source_hdr = true, source_video_codec = 'hevc',
		source_audio_codec = 'aac', source_duration_ms = 45000, trim_start_ms = 1000, trim_end_ms = 31000,
		encode_progress = 42, encode_stage = 'encoding', encode_tier = '720p', encode_tier_index = 1,
		encode_tier_count = 3, failure_reason = 'ladder failed' where id = $1`, id)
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
	var row struct {
		createdAt, updatedAt time.Time
	}
	testutil.NoError(t, pool.QueryRow(ctx, `select created_at, updated_at from clip where id = $1`, id).
		Scan(&row.createdAt, &row.updatedAt))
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
		"playbackHdr":         false,
		"playbackCodecs":      "avc1.640028,mp4a.40.2",
		"sourceVideoCodec":    "hevc",
		"sourceAudioCodec":    "aac",
		"sourceCodecs":        "hvc1.1.6.L93.B0,mp4a.40.2",
		"sourceSizeBytes":     float64(1234),
		"sourceDurationMs":    float64(45000),
		// First eight SHA-256 bytes of each storage key, in hex.
		"sourceVersion":     "575050b3adffa436",
		"waveformVersion":   "cd35638687d41f93",
		"durationMs":        float64(30000),
		"width":             float64(1920),
		"height":            float64(1080),
		"thumbKey":          "thumbnail",
		"thumbVersion":      "85665a2cbdcc3e30",
		"thumbBlurHash":     validBlurHash,
		"viewCount":         float64(7),
		"trimStartMs":       float64(1000),
		"trimEndMs":         float64(31000),
		"status":            "ready",
		"encodeActive":      true,
		"encodeProgress":    float64(42),
		"encodeStage":       "encoding",
		"encodeTier":        "720p",
		"encodeTierIndex":   float64(1),
		"encodeTierCount":   float64(3),
		"failureReason":     "ladder failed",
		"createdAt":         httpx.Time(row.createdAt).String(),
		"publishedAt":       "2026-03-01T12:30:15.123Z",
		"updatedAt":         httpx.Time(row.updatedAt).String(),
		"authorUsername":    "author",
		"authorDisplayName": "The Author",
		"authorImage":       "/api/v1/assets/users/a.png",
	}
	for name, value := range want {
		if got[name] != value {
			t.Errorf("%s = %#v, want %#v", name, got[name], value)
		}
	}
	if !reflect.DeepEqual(got["tags"], []any{"ace", "clutch", "ranked"}) {
		t.Errorf("tags = %v", got["tags"])
	}
	// Highest tier first: height desc, fps desc, then name.
	var names []string
	for _, r := range got["renditions"].([]any) {
		rendition := r.(map[string]any)
		names = append(names, rendition["name"].(string))
		if strings.Join(keys(rendition), ",") != "codecs,fps,hdr,height,name,version,width" {
			t.Errorf("rendition keys = %v", keys(rendition))
		}
		if rendition["version"] != AssetVersion("renditions/"+id+"/"+rendition["name"].(string)+".mp4") {
			t.Errorf("rendition version = %v", rendition["version"])
		}
	}
	if strings.Join(names, ",") != "1080p60,1080p,1080p-hevc,720p" {
		t.Errorf("rendition order = %v", names)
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

	// Listings omit mentions.
	var w Where
	w.And("c.id = " + w.Arg(id))
	listed, err := store.List(ctx, &Query{Where: w})
	if err != nil || len(listed) != 1 {
		t.Fatalf("List = %v, %v", listed, err)
	}
	delete(got, "mentions")
	if listing := toJSONMap(t, listed[0]); !reflect.DeepEqual(listing, got) {
		t.Errorf("listing differs from detail without mentions: %#v vs %#v", listing, got)
	}

	// A bare pending upload: no game, no thumbnail, nothing committed.
	bare := insertClip(t, pool, seedClip{
		Author: author.ID, Title: "bare", Status: StatusPending, Unpublished: true,
		SourceKey: new(""), BlurHash: new(validBlurHash),
	})
	testutil.Exec(t, pool, `update clip set source_key = null where id = $1`, bare)
	clip, _, err = store.Get(ctx, bare, &author, PolicyMetadata)
	testutil.NoError(t, err)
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
	testutil.Exec(t, pool, `insert into block (blocker_id, blocked_id) values ($1, $2), ($2, $1)`,
		author.ID, viewers[viewerBlocked].ID)
	testutil.Exec(t, pool, `insert into block (blocker_id, blocked_id) values ($1, $2)`,
		disabledAuthor.ID, viewers[viewerBlocked].ID)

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
					Status: status, ThumbKey: new("t.jpg")})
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
		preview, err := store.PreviewClip(ctx, f.id)
		testutil.NoError(t, err)
		wantEmbed, _ := expectAccess(PolicyEngagement, viewerAnon, f.privacy, f.status, f.authorDisabled)
		if (preview != nil) != wantEmbed {
			t.Errorf("PreviewClip(%s-%s, disabled=%v) = %v", f.privacy, f.status, f.authorDisabled, preview != nil)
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

func TestTagFilter(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	store := NewStore(pool)
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	a := insertClip(t, pool, seedClip{Author: author.ID, Title: "a"})
	b := insertClip(t, pool, seedClip{Author: author.ID, Title: "b"})
	insertTags(t, pool, a, "ace", "ranked")
	insertTags(t, pool, b, "ranked")

	for tag, want := range map[string]int{"#ACE": 1, "ranked": 2, "#!!": 0} {
		var w Where
		PublicListing(&w, MediaVideo)
		HasTag(&w, tag)
		clips, err := store.List(ctx, &Query{Where: w, OrderBy: SortRecent.OrderBy()})
		testutil.NoError(t, err)
		if len(clips) != want {
			t.Errorf("%s matched %d clips, want %d", tag, len(clips), want)
		} else if tag == "#ACE" && clips[0].ID != a {
			t.Errorf("%s matched %s, want %s", tag, clips[0].ID, a)
		}
	}
}

func TestInGame(t *testing.T) {
	pool := testutil.DB(t)
	ctx := t.Context()
	store := NewStore(pool)
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	game := insertGame(t, pool, "Alpha", "alpha")
	testutil.Exec(t, pool, `insert into game (steamgriddb_id, source, name, name_key, slug) values (4243, 'steamgriddb', 'Empty', 'empty', 'empty')`)
	inGame := insertClip(t, pool, seedClip{Author: author.ID, Title: "in", GameID: &game})
	insertClip(t, pool, seedClip{Author: author.ID, Title: "none"})

	for slug, want := range map[string][]string{"alpha": {inGame}, "empty": nil, "missing": nil} {
		var w Where
		PublicListing(&w, MediaVideo)
		InGame(&w, slug)
		got, err := store.List(ctx, &Query{Where: w, OrderBy: SortRecent.OrderBy()})
		testutil.NoError(t, err)
		ids := make([]string, len(got))
		for i, c := range got {
			ids[i] = c.ID
		}
		if !slices.Equal(ids, want) {
			t.Errorf("game %q listed %v, want %v", slug, ids, want)
		}
	}
}

// TestKeysetPagingMatchesUnpaged pages every order through clips that tie
// on each sort column (publish time, listing time, view count) and checks
// the pages concatenate to the unpaged order, so the cursor's index bound
// never drops or repeats a row.
func TestKeysetPagingMatchesUnpaged(t *testing.T) {
	pool := testutil.DB(t)
	ctx := t.Context()
	store := NewStore(pool)
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	base := time.Date(2026, 5, 1, 10, 0, 0, 123456000, time.UTC)
	for i := range 24 {
		// Four distinct times and three view counts over 24 clips: every
		// page boundary falls inside a run of equal sort values.
		at := base.Add(time.Duration(i%4) * time.Minute)
		c := seedClip{Author: author.ID, Title: fmt.Sprintf("c%02d", i), ViewCount: i % 3, PublishedAt: &at}
		if i%5 == 0 {
			// An unpublished upload lists at its creation time, which ties
			// the published clips' times.
			c.Unpublished, c.Status, c.CreatedAt = true, StatusProcessing, &at
		}
		insertClip(t, pool, c)
	}

	type listing struct {
		sort  Sort
		where func(*Where)
		page  func(Where, string, int) (httpx.Page[Clip], error)
	}
	public := func(w *Where) { PublicListing(w, MediaVideo) }
	owned := func(w *Where) { w.And("c.author_id = " + w.Arg(author.ID) + "::uuid") }
	profile := func(order string) func(Where, string, int) (httpx.Page[Clip], error) {
		return func(w Where, raw string, limit int) (httpx.Page[Clip], error) {
			return store.ListProfilePage(ctx, w, order, raw, limit)
		}
	}
	listed := func(sort Sort) func(Where, string, int) (httpx.Page[Clip], error) {
		return func(w Where, raw string, limit int) (httpx.Page[Clip], error) {
			return store.ListPage(ctx, w, sort, raw, limit)
		}
	}
	for _, l := range []listing{
		{SortRecent, public, listed(SortRecent)},
		{SortTop, public, listed(SortTop)},
		{profileRecent, owned, profile(ProfileSortRecent)},
		{profileOldest, owned, profile(ProfileSortOldest)},
		{profileViews, owned, profile(ProfileSortViews)},
	} {
		var w Where
		l.where(&w)
		all, err := store.List(ctx, &Query{Where: w.Clone(), OrderBy: l.sort.OrderBy()})
		testutil.NoError(t, err)
		want := make([]string, len(all))
		for i, c := range all {
			want[i] = c.Title
		}
		if len(want) < 19 {
			t.Fatalf("%s: fixture lists only %d clips", l.sort, len(want))
		}
		for _, limit := range []int{1, 2, 3, 5, 7} {
			var got []string
			raw := ""
			for pages := 0; ; pages++ {
				if pages > len(want) {
					t.Fatalf("%s limit %d: cursor does not advance", l.sort, limit)
				}
				page, err := l.page(w, raw, limit)
				testutil.NoError(t, err)
				for _, c := range page.Items {
					got = append(got, c.Title)
				}
				if page.NextCursor == nil {
					break
				}
				raw = *page.NextCursor
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s limit %d:\n got %v\nwant %v", l.sort, limit, got, want)
			}
		}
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
				testutil.NoError(t, err)
				return page
			}
			// A pending upload ties a published clip at each microsecond.
			// The published clip was uploaded earlier. Only the ID breaks ties.
			pair := func(tick time.Duration, views int) []string {
				at := base.Add(tick * time.Microsecond)
				published := insertClip(t, pool, seedClip{Author: user.ID, ViewCount: views, CreatedAt: &base, PublishedAt: &at})
				pending := insertClip(t, pool, seedClip{Author: user.ID, ViewCount: views, CreatedAt: &at, Unpublished: true, Status: StatusProcessing})
				return []string{min(published, pending), max(published, pending)}
			}
			early, middle, late := pair(1, 9), pair(2, 1), pair(3, 9)
			want := map[string][]string{
				ProfileSortRecent: slices.Concat(late, middle, early),
				ProfileSortOldest: slices.Concat(early, middle, late),
				ProfileSortViews:  slices.Concat(late, early, middle),
			}[order]
			first := read("", 2)
			if first.NextCursor == nil || len(first.Items) != 2 || first.Items[0].ID != want[0] || first.Items[1].ID != want[1] {
				t.Fatalf("want first pair %v and a continuation", want[:2])
			}
			for _, invalid := range []string{"garbage!", encodeCursorJSON(`{"offset":2}`)} {
				if _, err := store.ListProfilePage(ctx, w, order, invalid, 1); !isCode(err, "invalid_cursor") {
					t.Fatalf("invalid cursor %q: %v", invalid, err)
				}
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
			if len(continued.Items) != 1 || continued.Items[0].ID != want[2] {
				t.Fatal("page shifted after insertion")
			}
			testutil.Exec(t, pool, "delete from clip where id in ($1,$2)", inserted, first.Items[1].ID)
			next := *first.NextCursor
			for i := 2; i < len(want); i++ {
				page := read(next, 1)
				if len(page.Items) != 1 || page.Items[0].ID != want[i] {
					t.Fatalf("lost row %d after deleting the page boundary", i)
				}
				if i == len(want)-1 {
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
	id := "0b8f8f4e-3a52-4f43-9d7c-6d2a5d1e4f10"
	bad := map[string]struct {
		cursor string
		sort   Sort
	}{
		"not base64":         {"!!!", SortRecent},
		"padded":             {encodeCursorJSON(`{"v":1}`) + "=", SortRecent},
		"not json":           {encodeCursorJSON("hello"), SortRecent},
		"array":              {encodeCursorJSON(`[1,2]`), SortRecent},
		"empty object":       {encodeCursorJSON(`{}`), SortRecent},
		"wrong version":      {encodeCursorJSON(`{"v":2,"sort":"recent","publishedAt":"2026-01-01T00:00:00.000Z","id":"` + id + `"}`), SortRecent},
		"version as string":  {encodeCursorJSON(`{"v":"1","sort":"recent","publishedAt":"2026-01-01T00:00:00.000Z","id":"` + id + `"}`), SortRecent},
		"bad date":           {encodeCursorJSON(`{"v":1,"sort":"recent","publishedAt":"yesterday","id":"` + id + `"}`), SortRecent},
		"year 10000":         {encodeCursorJSON(`{"v":1,"sort":"recent","publishedAt":"+010000-01-01T00:00:00.000Z","id":"` + id + `"}`), SortRecent},
		"blank id":           {encodeCursorJSON(`{"v":1,"sort":"recent","publishedAt":"2026-01-01T00:00:00.000Z","id":"  "}`), SortRecent},
		"non-uuid id":        {encodeCursorJSON(`{"v":1,"sort":"recent","publishedAt":"2026-01-01T00:00:00.000Z","id":"x"}`), SortRecent},
		"top without views":  {encodeCursorJSON(`{"v":1,"sort":"top","publishedAt":"2026-01-01T00:00:00.000Z","id":"` + id + `"}`), SortTop},
		"negative views":     {encodeCursorJSON(`{"v":1,"sort":"top","publishedAt":"2026-01-01T00:00:00.000Z","id":"` + id + `","viewCount":-1}`), SortTop},
		"fractional views":   {encodeCursorJSON(`{"v":1,"sort":"top","publishedAt":"2026-01-01T00:00:00.000Z","id":"` + id + `","viewCount":1.5}`), SortTop},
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
	decoded, err := base64.RawURLEncoding.DecodeString(*topFirst.NextCursor)
	testutil.NoError(t, err)
	testutil.NoError(t, json.Unmarshal(decoded, &fields))
	if strings.Join(keys(fields), ",") != "id,publishedAt,sort,v,viewCount" || fields["sort"] != "top" || fields["v"] != float64(1) {
		t.Errorf("top cursor payload = %v", fields)
	}
}

func TestQueryCount(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	counter := &testutil.CountingQuerier{Querier: pool}
	store := NewStore(counter)
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	mentioned := testutil.CreateUser(t, pool, testutil.UserOptions{})
	gameID := insertGame(t, pool, "G", "g")
	var first string
	for i := 0; i < 30; i++ {
		id := insertClip(t, pool, seedClip{Author: author.ID, Title: fmt.Sprint(i), GameID: &gameID, ThumbKey: new("t")})
		insertRendition(t, pool, id, "1080p", 1080, 1920, 60, true, "avc1")
		insertRendition(t, pool, id, "720p", 720, 1280, 30, false, "avc1")
		insertTags(t, pool, id, "a", "b")
		insertMention(t, pool, id, mentioned.ID)
		if first == "" {
			first = id
		}
	}
	for _, limit := range []int{1, 5, 24} {
		counter.Count.Store(0)
		var w Where
		PublicListing(&w, MediaVideo)
		page, err := store.ListPage(ctx, w, SortTop, "", limit)
		if err != nil || len(page.Items) != limit || len(page.Items[0].Renditions) != 2 || len(page.Items[0].Tags) != 2 {
			t.Fatalf("limit %d: %v", limit, err)
		}
		if n := counter.Count.Load(); n != 1 {
			t.Errorf("listing %d clips took %d queries, want 1", limit, n)
		}
	}
	counter.Count.Store(0)
	clip, _, err := store.Get(ctx, first, nil, PolicyMetadata)
	if err != nil || len(*clip.Mentions) != 1 {
		t.Fatal(err)
	}
	if n := counter.Count.Load(); n != 1 {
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
		GameID: &gameID, ThumbKey: new("thumb"), BlurHash: new("bad")})
	insertClip(t, pool, seedClip{Author: someoneElse.ID, Title: "not mine", Status: StatusPending})
	testutil.Exec(t, pool, `update clip set updated_at = created_at`)

	snapshot, err := QueueSnapshot(ctx, pool, author.ID)
	testutil.NoError(t, err)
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
		first["thumbBlurHash"] != nil || first["status"] != "pending" || first["mediaKind"] != "video" ||
		first["renditionCount"] != float64(0) || first["privacy"] != "public" || len(first) != 21 {
		t.Errorf("queue clip JSON = %v", first)
	}

	if row, err := QueueClipByID(ctx, pool, dismissedIdle); err != nil || row != nil {
		t.Errorf("QueueClipByID(dismissed idle) = %v, %v", row, err)
	}
	if row, err := QueueClipByID(ctx, pool, dismissedActive); err != nil || row == nil || !row.EncodeActive {
		t.Errorf("QueueClipByID(dismissed active) = %v, %v", row, err)
	}
}

func encodeCursorJSON(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
