package discoveryapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

const identifyPath = "/api/v1/games/identify"

// fakeML stands in for funkbild-ml: it answers /predict with a scripted status
// and body and records what it was sent.
type fakeML struct {
	server *httptest.Server
	mu     sync.Mutex
	status int
	body   string
	calls  int
	// frames is the number of images in the last request, and model the
	// model it asked for.
	frames int
	model  string
}

func newFakeML(t *testing.T) *fakeML {
	f := &fakeML{status: http.StatusOK, body: classification(false)}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		frames, model := 0, ""
		if form, err := r.MultipartReader(); err == nil {
			for {
				part, err := form.NextPart()
				if err != nil {
					break
				}
				switch part.FormName() {
				case "images":
					frames++
				case "entries":
					var entries map[string]struct {
						Detection struct {
							ModelName string `json:"modelName"`
						} `json:"detection"`
					}
					json.NewDecoder(part).Decode(&entries) //nolint:errcheck
					model = entries["game-classification"].Detection.ModelName
				}
			}
		}
		f.mu.Lock()
		f.calls++
		f.frames, f.model = frames, model
		status, body := f.status, f.body
		f.mu.Unlock()
		if r.Method != http.MethodPost || r.URL.Path != "/predict" {
			status, body = http.StatusNotFound, `{"detail":"Not Found"}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body) //nolint:errcheck
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeML) answer(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.body = status, body
}

func (f *fakeML) seen() (calls, frames int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.frames
}

// asked returns the number of requests so far and the model the last one
// named.
func (f *fakeML) asked() (calls int, model string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.model
}

// classification is a /predict answer with the given predictions, each a
// JSON object.
func classification(outOfDistribution bool, predictions ...string) string {
	return fmt.Sprintf(`{"game-classification":{"modelName":"alloy-game-v1","framesProcessed":1,
		"isOutOfDistribution":%t,"oodScore":-7.42,"predictions":[%s]}}`, outOfDistribution, strings.Join(predictions, ","))
}

func prediction(slug, name string, score float64, aliases ...string) string {
	quoted := make([]string, len(aliases))
	for i, alias := range aliases {
		quoted[i] = fmt.Sprintf("%q", alias)
	}
	return fmt.Sprintf(`{"slug":%q,"name":%q,"steamAppId":null,"score":%g,"aliases":[%s]}`,
		slug, name, score, strings.Join(quoted, ","))
}

// The image builders write only the header the server reads: enough to
// declare a type and dimensions.

func pngImage(width, height int) []byte {
	out := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13}, "IHDR"...)
	out = binary.BigEndian.AppendUint32(out, uint32(width))
	out = binary.BigEndian.AppendUint32(out, uint32(height))
	return append(out, 8, 2, 0, 0, 0, 0, 0, 0, 0)
}

func jpegImage(width, height int) []byte {
	out := []byte{0xff, 0xd8, 0xff, 0xc0, 0x00, 0x11, 8}
	out = binary.BigEndian.AppendUint16(out, uint16(height))
	out = binary.BigEndian.AppendUint16(out, uint16(width))
	out = append(out, 3, 1, 0x22, 0, 2, 0x11, 1, 3, 0x11, 1)
	return append(out, 0xff, 0xd9)
}

func webpImage(width, height int) []byte {
	out := append([]byte("RIFF"), 22, 0, 0, 0)
	out = append(out, "WEBPVP8X"...)
	out = append(out, 10, 0, 0, 0, 0, 0, 0, 0)
	for _, side := range []int{width - 1, height - 1} {
		out = append(out, byte(side), byte(side>>8), byte(side>>16))
	}
	return out
}

// formPart is one part of an identify request. A part without a file name
// is a text field.
type formPart struct {
	field, filename, contentType string
	data                         []byte
}

func frame(contentType string, data []byte) formPart {
	return formPart{field: "frames", filename: "frame.bin", contentType: contentType, data: data}
}

var jpegFrame = frame("image/jpeg", jpegImage(640, 360))

func repeat(part formPart, n int) []formPart {
	out := make([]formPart, n)
	for i := range out {
		out[i] = part
	}
	return out
}

func identify(t *testing.T, client *testutil.Client, parts ...formPart) *testutil.Response {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, part := range parts {
		header := textproto.MIMEHeader{}
		if part.filename == "" {
			header.Set("Content-Disposition", fmt.Sprintf("form-data; name=%q", part.field))
		} else {
			header.Set("Content-Disposition", multipart.FileContentDisposition(part.field, part.filename))
		}
		if part.contentType != "" {
			header.Set("Content-Type", part.contentType)
		}
		w, err := form.CreatePart(header)
		if err != nil {
			t.Fatalf("create part: %v", err)
		}
		w.Write(part.data) //nolint:errcheck
	}
	form.Close()
	return client.Do("POST", identifyPath, &body, "Content-Type", form.FormDataContentType())
}

type identifyResult struct {
	ModelName           string `json:"modelName"`
	IsOutOfDistribution bool   `json:"isOutOfDistribution"`
	Items               []struct {
		Name       string  `json:"name"`
		Slug       string  `json:"slug"`
		Confidence float64 `json:"confidence"`
		SteamAppID *int64  `json:"steamAppId"`
		Game       *struct {
			ID string `json:"id"`
		} `json:"game"`
		CatalogMatch *struct {
			ID      int32   `json:"id"`
			Name    string  `json:"name"`
			IconURL *string `json:"iconUrl"`
			LogoURL *string `json:"logoUrl"`
		} `json:"catalogMatch"`
	} `json:"items"`
}

func identified(t *testing.T, res *testutil.Response) identifyResult {
	t.Helper()
	spectest.Check(t, res.Expect(t, 200), "identifyGame")
	out := testutil.ReadJSON[identifyResult](t, res)
	return out
}

func TestIdentifyGameDisabled(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	spectest.CheckError(t, identify(t, f.SignedIn(w.carol.ID), jpegFrame), "identifyGame", 503, "game_identification_disabled")
	// The session is checked first.
	spectest.CheckError(t, identify(t, f.Client, jpegFrame), "identifyGame", 401, "unauthorized")
}

// The classifier and its model are admin settings: a saved change applies to
// the next request, with no restart.
func TestIdentifyGameFollowsSettings(t *testing.T) {
	t.Parallel()
	first, second := newFakeML(t), newFakeML(t)
	f := setup(t, false)
	w := seed(t, f.Pool)
	carol := f.SignedIn(w.carol.ID)
	save := func(body string) {
		t.Helper()
		var req config.GameIdentificationRequest
		testutil.NoError(t, json.Unmarshal([]byte(body), &req))
		if _, err := f.config.UpdateGameIdentification(context.Background(), req); err != nil {
			t.Fatalf("save %s: %v", body, err)
		}
	}
	expectCalls := func(classifier *fakeML, calls int, model string) {
		t.Helper()
		if gotCalls, gotModel := classifier.asked(); gotCalls != calls || gotModel != model {
			t.Fatalf("classifier was asked %d times, last for %q; want %d times, last for %q", gotCalls, gotModel, calls, model)
		}
	}
	disabled := func() {
		t.Helper()
		spectest.CheckError(t, identify(t, carol, jpegFrame), "identifyGame", 503, "game_identification_disabled")
	}

	// Enabled by default, but without a classifier URL.
	disabled()

	save(fmt.Sprintf(`{"url":%q}`, first.server.URL+"/"))
	identified(t, identify(t, carol, jpegFrame))
	expectCalls(first, 1, "elster-works/funkbild-game-classifier-v1")

	save(`{"model":"owner/other@v2"}`)
	identified(t, identify(t, carol, jpegFrame))
	expectCalls(first, 2, "owner/other@v2")

	save(`{"enabled":false}`)
	disabled()
	expectCalls(first, 2, "owner/other@v2")

	// Another classifier, switched on in the same save.
	save(fmt.Sprintf(`{"enabled":true,"url":%q,"model":"local-bundle"}`, second.server.URL))
	identified(t, identify(t, carol, jpegFrame))
	expectCalls(first, 2, "owner/other@v2")
	expectCalls(second, 1, "local-bundle")

	// A classifier that is gone is an outage, not "disabled".
	second.server.Close()
	spectest.CheckError(t, identify(t, carol, jpegFrame), "identifyGame", 503, "upstream_unavailable")

	save(`{"url":null}`)
	disabled()
}

func TestIdentifyGameRequestValidation(t *testing.T) {
	t.Parallel()
	classifier := newFakeML(t)
	f := setupWith(t, false, classifier.server.URL, 5*time.Second)
	w := seed(t, f.Pool)
	carol := f.SignedIn(w.carol.ID)

	spectest.CheckError(t, identify(t, f.Client, jpegFrame), "identifyGame", 401, "unauthorized")
	spectest.CheckError(t, identify(t, f.SignedIn(w.dave.ID), jpegFrame), "identifyGame", 403, "forbidden")
	spectest.CheckError(t, carol.Do("POST", identifyPath, map[string]any{"frames": []string{}}), "identifyGame", 415, "unsupported_media_type")
	spectest.CheckError(t, carol.Do("POST", identifyPath, strings.NewReader("--x\r\nbroken"), "Content-Type", "multipart/form-data; boundary=x"),
		"identifyGame", 400, "bad_request")

	oversized := append(pngImage(64, 64), make([]byte, identifyMaxFrameBytes)...)
	tests := []struct {
		name  string
		parts []formPart
		code  string
	}{
		{"no frames", nil, "validation_failed"},
		{"only other fields", []formPart{{field: "frame", filename: "a.jpg", contentType: "image/jpeg", data: jpegImage(8, 8)}}, "validation_failed"},
		{"six frames", repeat(jpegFrame, 6), "validation_failed"},
		{"text field", []formPart{{field: "frames", data: []byte("not a file")}}, "validation_failed"},
		{"empty frame", []formPart{frame("image/png", nil)}, "invalid_image"},
		{"not an image", []formPart{frame("image/jpeg", []byte("GIF89a, or so it says"))}, "invalid_image"},
		{"undeclared type", []formPart{frame("", jpegImage(8, 8))}, "invalid_image"},
		{"unsupported type", []formPart{frame("image/gif", jpegImage(8, 8))}, "invalid_image"},
		{"type does not match bytes", []formPart{frame("image/png", jpegImage(8, 8))}, "invalid_image"},
		{"too many pixels", []formPart{frame("image/png", pngImage(2048, 2049))}, "invalid_image"},
		{"frame over 2 MiB", []formPart{frame("image/png", oversized)}, "invalid_image"},
		{"second frame bad", []formPart{jpegFrame, frame("image/webp", pngImage(8, 8)), jpegFrame}, "invalid_image"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spectest.CheckError(t, identify(t, carol, tt.parts...), "identifyGame", 400, tt.code)
		})
	}
	if calls, _ := classifier.seen(); calls != 0 {
		t.Fatalf("the classifier was asked %d times about refused requests", calls)
	}

	// The limits themselves are accepted: five frames, each type, the pixel
	// cap, a frame of exactly 2 MiB, and parts that are not frames.
	bob := f.SignedIn(w.bob.ID)
	atLimit := append(pngImage(64, 64), make([]byte, identifyMaxFrameBytes)...)[:identifyMaxFrameBytes]
	identified(t, identify(t, bob,
		frame("image/jpeg", jpegImage(1920, 1080)),
		formPart{field: "note", data: []byte("ignored")},
		frame("image/png", pngImage(2048, 2048)),
		frame("IMAGE/WebP; q=1", webpImage(1280, 720)),
		frame("image/png", atLimit),
		jpegFrame,
	))
	if calls, frames := classifier.seen(); calls != 1 || frames != 5 {
		t.Fatalf("classifier calls = %d with %d frames, want 1 with 5", calls, frames)
	}

	// A body over 10 MiB is refused whatever it holds, here a bad frame
	// followed by padding.
	padding := formPart{field: "padding", data: make([]byte, identifyMaxBodyBytes)}
	spectest.CheckError(t, identify(t, bob, frame("image/png", []byte("bad")), padding), "identifyGame", 413, "payload_too_large")
	spectest.CheckError(t, identify(t, bob, append(repeat(frame("image/png", atLimit), 5), jpegFrame)...), "identifyGame", 413, "payload_too_large")
}

func TestIdentifyGameMatching(t *testing.T) {
	t.Parallel()
	classifier := newFakeML(t)
	f := setupWith(t, false, classifier.server.URL, 5*time.Second)
	w := seed(t, f.Pool)
	carol := f.SignedIn(w.carol.ID)

	// Out of distribution: no suggestions, even if the classifier listed some.
	for _, body := range []string{classification(true), classification(true, prediction("alpha-strike", "Alpha Strike", 0.2))} {
		classifier.answer(200, body)
		res := identify(t, carol, jpegFrame)
		out := identified(t, res)
		if !out.IsOutOfDistribution || out.ModelName != "alloy-game-v1" || !strings.Contains(string(res.Body), `"items":[]`) {
			t.Fatalf("out of distribution = %s", res.Body)
		}
	}
	// In distribution without a prediction above the classifier's threshold.
	classifier.answer(200, classification(false))
	if res := identify(t, carol, jpegFrame); identified(t, res).IsOutOfDistribution || !strings.Contains(string(res.Body), `"items":[]`) {
		t.Fatalf("no predictions = %s", res.Body)
	}

	// Found only after normalization: the catalogue name carries a mark.
	betaTwo := insertGame(t, f.Pool, nil, "custom", "Beta Quest II®", "beta-quest-ii")
	f.sgdb.Data("/search/autocomplete/Celeste", `[
		{"id": 901, "name": "Celeste Classic"},
		{"id": 900, "name": "Celeste", "release_date": 1516838400, "types": ["game"], "verified": true}]`)
	f.sgdb.Data("/icons/game/900", `[{"id": 1, "url": "https://cdn2.steamgriddb.com/icon/celeste.png"}]`)
	f.sgdb.Data("/search/autocomplete/Counter-Strike%202", `[{"id": 910, "name": "Counter-Strike"}, {"id": 911, "name": "CS2"}]`)
	f.sgdb.Data("/logos/game/911", `[{"id": 2, "url": "https://cdn2.steamgriddb.com/logo/cs2.png"}]`)
	f.sgdb.Status("/search/autocomplete/Outage", 500)
	classifier.answer(200, classification(false,
		`{"slug":"alpha-strike","name":"ALPHA STRIKE","steamAppId":730,"score":0.61,"aliases":[]}`,
		prediction("beta-quest-2", "beta quest ii", 0.2),
		prediction("celeste", "Celeste", 0.09),
		prediction("counter-strike-2", "Counter-Strike 2", 0.05, "CS2"),
		prediction("outage", "Outage", 0.02),
	))
	gameRows := func() int { return f.Count(`select count(*) from game`) }
	before := gameRows()
	out := identified(t, identify(t, carol, jpegFrame, jpegFrame))
	if _, frames := classifier.seen(); frames != 2 {
		t.Errorf("classifier got %d frames, want 2", frames)
	}
	if out.IsOutOfDistribution || len(out.Items) != 5 {
		t.Fatalf("suggestions = %+v", out)
	}
	alpha, beta, celeste, cs2, outage := out.Items[0], out.Items[1], out.Items[2], out.Items[3], out.Items[4]
	if alpha.Name != "ALPHA STRIKE" || alpha.Slug != "alpha-strike" || alpha.Confidence != 0.61 ||
		alpha.SteamAppID == nil || *alpha.SteamAppID != 730 || alpha.Game == nil || alpha.Game.ID != w.alpha || alpha.CatalogMatch != nil {
		t.Errorf("exact catalogue match = %+v", alpha)
	}
	if beta.SteamAppID != nil || beta.Game == nil || beta.Game.ID != betaTwo || beta.CatalogMatch != nil {
		t.Errorf("normalized catalogue match = %+v", beta)
	}
	if celeste.Game != nil || celeste.CatalogMatch == nil || celeste.CatalogMatch.ID != 900 || celeste.CatalogMatch.Name != "Celeste" ||
		celeste.CatalogMatch.IconURL == nil || *celeste.CatalogMatch.IconURL != "https://cdn2.steamgriddb.com/icon/celeste.png" {
		t.Errorf("SteamGridDB match = %+v (%+v)", celeste, celeste.CatalogMatch)
	}
	if cs2.Game != nil || cs2.CatalogMatch == nil || cs2.CatalogMatch.ID != 911 || cs2.CatalogMatch.IconURL != nil ||
		cs2.CatalogMatch.LogoURL == nil || *cs2.CatalogMatch.LogoURL != "https://cdn2.steamgriddb.com/logo/cs2.png" {
		t.Errorf("SteamGridDB alias match = %+v (%+v)", cs2, cs2.CatalogMatch)
	}
	// A SteamGridDB failure leaves the suggestion without a match.
	if outage.Name != "Outage" || outage.Game != nil || outage.CatalogMatch != nil {
		t.Errorf("suggestion after a SteamGridDB failure = %+v", outage)
	}
	if after := gameRows(); after != before {
		t.Errorf("games = %d, want %d: identifying created rows", after, before)
	}

	// Nothing found anywhere, a catalogue match through an alias, and the
	// best-ranked SteamGridDB result when no name matches.
	f.sgdb.Data("/search/autocomplete/Obscure", `[{"id": 920, "name": "Something Else"}, {"id": 921, "name": "Another"}]`)
	classifier.answer(200, classification(false,
		prediction("unknown", "Unknown Game", 0.5),
		prediction("gamma-2", "Gamma II", 0.3, "Gamma"),
		prediction("obscure", "Obscure", 0.1),
	))
	out = identified(t, identify(t, carol, jpegFrame))
	if len(out.Items) != 3 || out.Items[0].Game != nil || out.Items[0].CatalogMatch != nil ||
		out.Items[1].Game == nil || out.Items[1].Game.ID != w.gamma ||
		out.Items[2].CatalogMatch == nil || out.Items[2].CatalogMatch.ID != 920 {
		t.Fatalf("suggestions = %+v", out.Items)
	}

	// At most five suggestions, one per slug.
	classifier.answer(200, classification(false,
		prediction("a", "A", 0.3), prediction("a", "A again", 0.2), prediction("b", "B", 0.1), prediction("c", "C", 0.1),
		prediction("d", "D", 0.1), prediction("e", "E", 0.1), prediction("f", "F", 0.05),
	))
	out = identified(t, identify(t, carol, jpegFrame))
	var slugs []string
	for _, item := range out.Items {
		slugs = append(slugs, item.Slug)
	}
	if strings.Join(slugs, "") != "abcde" || out.Items[0].Name != "A" {
		t.Fatalf("slugs = %v", slugs)
	}
}

func TestIdentifyGameClassifierFailures(t *testing.T) {
	t.Parallel()
	classifier := newFakeML(t)
	f := setupWith(t, false, classifier.server.URL, 5*time.Second)
	w := seed(t, f.Pool)
	carol := f.SignedIn(w.carol.ID)

	tests := []struct {
		status int
		body   string
		want   int
		code   string
	}{
		{500, `{"detail":"boom"}`, 503, "upstream_unavailable"},
		{503, `{"detail":"Model is not available offline."}`, 503, "upstream_unavailable"},
		{404, `{"detail":"Model 'alloy-game-v1' was not found."}`, 502, "upstream_error"},
		{400, `{"detail":"Frame 1 is not a valid image."}`, 502, "upstream_error"},
		{200, `not json`, 502, "upstream_error"},
		{200, `{"game-classification":{"modelName":"alloy-game-v1"}}`, 502, "upstream_error"},
	}
	for _, tt := range tests {
		classifier.answer(tt.status, tt.body)
		res := identify(t, carol, jpegFrame)
		spectest.CheckError(t, res, "identifyGame", tt.want, tt.code)
		// The classifier's own words stay in the log.
		if strings.Contains(string(res.Body), "detail") || strings.Contains(string(res.Body), "Model") {
			t.Errorf("response leaks the classifier's answer: %s", res.Body)
		}
	}

	// A classifier that does not answer in time.
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body) //nolint:errcheck
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	t.Cleanup(stalled.Close)
	slow := setupWith(t, false, stalled.URL, 100*time.Millisecond)
	user := testutil.CreateUser(t, slow.Pool, testutil.UserOptions{})
	spectest.CheckError(t, identify(t, slow.SignedIn(user.ID), jpegFrame), "identifyGame", 503, "upstream_unavailable")

	// And one that is not there at all.
	stalled.Close()
	spectest.CheckError(t, identify(t, slow.SignedIn(user.ID), jpegFrame), "identifyGame", 503, "upstream_unavailable")
}

func TestIdentifyGameRateLimit(t *testing.T) {
	t.Parallel()
	classifier := newFakeML(t)
	f := setupWith(t, false, classifier.server.URL, 5*time.Second)
	w := seed(t, f.Pool)
	carol := f.SignedIn(w.carol.ID)

	// 20 per minute per viewer, counted whatever the outcome.
	for i := range 20 {
		if res := identify(t, carol); res.StatusCode != 400 {
			t.Fatalf("request %d: status %d: %s", i+1, res.StatusCode, res.Body)
		}
	}
	limited := identify(t, carol, jpegFrame)
	spectest.CheckError(t, limited, "identifyGame", 429, "rate_limited")
	if limited.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After on the 429")
	}
	// Another viewer has their own bucket.
	identified(t, identify(t, f.SignedIn(w.bob.ID), jpegFrame))
}
