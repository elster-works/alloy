package clipsapi_test

import (
	"testing"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// TestStatementCounts records the statements each operation sends through
// HTTP, session lookup and BEGIN/COMMIT included, and pins them so a change
// that adds a round trip shows up here.
func TestStatementCounts(t *testing.T) {
	f := newFixture(t)
	owner, client := f.NewUser(testutil.UserOptions{})
	_, admin := f.NewUser(testutil.UserOptions{Role: "admin"})
	friend := testutil.CreateUser(t, f.Pool, testutil.UserOptions{})
	client.Get(clipPath(missingID)) // warm the pool's connections

	ready := f.clip(clipSeed{Author: owner.ID})
	f.rendition(ready, "720p60", true)
	failed := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusFailed})
	victim := f.clip(clipSeed{Author: owner.ID})
	f.hooks.SetResult(1)

	cases := []struct {
		name string
		want int64
		run  func() *testutil.Response
	}{
		// session, load, BEGIN, update, COMMIT, load response
		{"updateClip title", 6, func() *testutil.Response {
			return client.Do("PATCH", clipPath(ready), map[string]any{"title": "t"})
		}},
		// + delete and insert for each of mentions and tags
		{"updateClip all lists", 10, func() *testutil.Response {
			return client.Do("PATCH", clipPath(ready), map[string]any{"mentionedUserIds": []string{friend.ID}, "tags": []string{"a"}})
		}},
		// session, load, BEGIN, lock, update, delete renditions, enqueue,
		// media request, COMMIT, load response
		{"trimClip", 10, func() *testutil.Response {
			return client.Do("POST", clipPath(ready, "/trim"), trimBody(1000, 5000))
		}},
		// session, load, BEGIN, reset, media request, COMMIT, load response
		{"reEncodeClip failed", 7, func() *testutil.Response {
			return client.Do("POST", clipPath(failed, "/re-encode"), nil)
		}},
		// session, load, BEGIN, lock, renditions, delete tickets and row,
		// enqueue, COMMIT
		{"deleteClip", 8, func() *testutil.Response {
			return client.Do("DELETE", clipPath(victim), nil)
		}},
		{"dismissClipFromQueue", 2, func() *testutil.Response {
			return client.Do("POST", clipPath(ready, "/queue-dismissal"), nil)
		}},
		// session; the webhook claim belongs to the publisher
		{"reannounceClip (fake publisher)", 1, func() *testutil.Response {
			return admin.Do("POST", clipPath(ready, "/reannounce"), nil)
		}},
	}
	for _, tc := range cases {
		var res *testutil.Response
		n := f.statements(func() { res = tc.run() })
		if res.StatusCode >= 300 {
			t.Fatalf("%s: %d %s", tc.name, res.StatusCode, res.Body)
		}
		t.Logf("%-32s %d statements (status %d)", tc.name, n, res.StatusCode)
		if n != tc.want {
			t.Errorf("%s ran %d statements, want %d", tc.name, n, tc.want)
		}
	}
}
