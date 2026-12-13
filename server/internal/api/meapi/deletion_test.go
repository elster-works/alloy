package meapi_test

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/zekurio/alloy/server/internal/spectest"
	"github.com/zekurio/alloy/server/internal/storage"
	"github.com/zekurio/alloy/server/internal/testutil"
)

func TestDeleteMe(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.user(testutil.UserOptions{})
	other, _ := f.user(testutil.UserOptions{})

	avatarKey, _ := storage.VersionedAssetKey(user.ID, storage.AssetAvatar, "11111111-1111-4111-8111-111111111111")
	bannerKey, _ := storage.VersionedAssetKey(user.ID, storage.AssetBanner, "22222222-2222-4222-8222-222222222222")
	now := time.Now()
	f.exec(`update "user" set image = $2, banner = $3 where id = $1`,
		user.ID, storage.UserAssetURL(avatarKey, now), storage.UserAssetURL(bannerKey, now))

	clipA := f.insertClip(user.ID, "a", "aa/bb/a/source.mp4", "video/mp4", 10, now)
	f.insertClip(user.ID, "b", "aa/bb/b/source.png", "image/png", 10, now)
	theirs := f.insertClip(other.ID, "theirs", "", "", 0, now)
	f.exec(`insert into clip_view (clip_id, viewer_key, user_id) values ($1, 'user:' || $2::text, $2::uuid), ($3, 'user:' || $2::text, $2::uuid)`,
		clipA, user.ID, theirs)
	f.exec(`insert into user_theme (user_id, id, name, variants) values ($1, 'custom-00000001', 'T', '[{"id":"a","name":null,"appearance":"dark","colors":{}}]')`, user.ID)
	f.exec(`insert into user_passkey (user_id, credential_id, public_key, counter, device_type, backed_up)
		values ($1, 'cred', 'key', 0, 'singleDevice', false)`, user.ID)

	res := spectest.Check(t, client.Do("DELETE", "/api/v1/me", nil).Expect(t, 204), "deleteMe")
	cleared := clearedCookies(res)
	for _, name := range []string{"alloy_session", "alloy_is_authenticated", "alloy_account_reactivation"} {
		if !cleared[name] {
			t.Fatalf("cookie %s not cleared: %v", name, res.Header.Values("Set-Cookie"))
		}
	}

	if n := f.count(`select count(*) from "user" where id = $1`, user.ID); n != 0 {
		t.Fatal("user row remains")
	}
	for table, column := range map[string]string{
		"clip": "author_id", "auth_session": "user_id", "user_theme": "user_id", "user_passkey": "user_id", "clip_view": "user_id",
	} {
		if n := f.count(`select count(*) from `+table+` where `+column+` = $1`, user.ID); n != 0 {
			t.Fatalf("%d %s rows remain", n, table)
		}
	}
	if len(f.clips.calls()) != 2 {
		t.Fatalf("clip deleter calls: %v", f.clips.calls())
	}
	// The view of another user's clip is kept, detached.
	if n := f.count(`select count(*) from clip_view where clip_id = $1 and user_id is null and viewer_key like 'deleted:%'`, theirs); n != 1 {
		t.Fatal("view of another user's clip not anonymised")
	}
	for _, object := range []storage.ObjectRef{
		{Namespace: storage.NamespaceAssets, Key: avatarKey},
		{Namespace: storage.NamespaceAssets, Key: bannerKey},
		{Namespace: storage.NamespaceClips, Key: "aa/bb/a/source.mp4"},
		{Namespace: storage.NamespaceClips, Key: "aa/bb/b/source.png"},
	} {
		if !f.pendingDeletion(object.Namespace, object.Key) {
			t.Fatalf("no deletion queued for %s %s", object.Namespace, object.Key)
		}
	}
	if n := f.count(`select count(*) from storage_deletion where source_type = 'account-deletion' and source_id = $1`, user.ID); n != 2 {
		t.Fatalf("%d account-deletion intents", n)
	}

	spectest.Check(t, f.anon.Do("DELETE", "/api/v1/me", nil).Expect(t, 401), "deleteMe")
}

func TestDeleteMeWithDisabledSession(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.user(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, client.Do("DELETE", "/api/v1/me", nil).Expect(t, 204), "deleteMe")
	if n := f.count(`select count(*) from "user" where id = $1`, user.ID); n != 0 {
		t.Fatal("user row remains")
	}
}

func TestDeleteMeLastAdmin(t *testing.T) {
	f := newFixture(t, nil)
	admin, client := f.user(testutil.UserOptions{Role: "admin"})
	f.insertClip(admin.ID, "kept", "", "", 0, time.Now())

	res := spectest.Check(t, client.Do("DELETE", "/api/v1/me", nil).Expect(t, 400), "deleteMe")
	if res.ErrorCode() != "last_admin_sign_in" {
		t.Fatalf("code %q", res.ErrorCode())
	}
	if n := f.count(`select count(*) from "user" where id = $1 and status = 'active'`, admin.ID); n != 1 {
		t.Fatal("admin changed")
	}
	if n := f.count(`select count(*) from clip where author_id = $1`, admin.ID); n != 1 || len(f.clips.calls()) != 0 {
		t.Fatal("clips were deleted")
	}
}

func TestDeleteMeRateLimit(t *testing.T) {
	f := newFixture(t, nil)
	// The bucket is shared with updateMe.
	_, client := f.user(testutil.UserOptions{})
	for range 30 {
		client.Do("PATCH", "/api/v1/me", map[string]any{}).Expect(t, 200)
	}
	spectest.Check(t, client.Do("DELETE", "/api/v1/me", nil).Expect(t, 429), "deleteMe")
}

func TestDeleteRevokesSessionBeforeClipCleanup(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.user(testutil.UserOptions{})
	f.insertClip(user.ID, "slow", "", "", 0, time.Now())
	f.clips.block = make(chan struct{})
	unblock := sync.OnceFunc(func() { close(f.clips.block) })
	defer unblock()
	f.clips.entered = make(chan string, 1)

	done := make(chan int, 1)
	go func() {
		status, err := rawDo(client, http.MethodDelete, "/api/v1/me")
		if err != nil {
			t.Error(err)
		}
		done <- status
	}()
	select {
	case <-f.clips.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("deletion never reached the clips")
	}
	if !f.accounts.Deletions().Active(user.ID) {
		t.Fatal("deletion not registered")
	}

	spectest.Check(t, client.Do("POST", "/api/v1/me/reactivate", nil).Expect(t, 401), "reactivateMe")
	spectest.Check(t, client.Do("DELETE", "/api/v1/me", nil).Expect(t, 401), "deleteMe")
	if n := f.count(`select count(*) from "user" where id = $1 and status = 'disabled'`, user.ID); n != 1 {
		t.Fatal("account not disabled during deletion")
	}

	unblock()
	select {
	case status := <-done:
		if status != 204 {
			t.Fatalf("delete status %d", status)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("deletion did not finish")
	}
	if n := f.count(`select count(*) from "user" where id = $1`, user.ID); n != 0 {
		t.Fatal("user row remains")
	}
}
