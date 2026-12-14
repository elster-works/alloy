package storage

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const testClipID = "0123abcd-1111-4222-8333-444455556666"

func TestKeyShapes(t *testing.T) {
	if got := ClipAssetDir(testClipID); got != "01/23/"+testClipID {
		t.Errorf("ClipAssetDir = %q", got)
	}
	key, err := VersionedAssetKey(testClipID, AssetAvatar, "AAAABBBB-CCCC-4DDD-8EEE-FFFF00001111")
	if err != nil || key != "01/23/"+testClipID+"/avatar-aaaabbbbcccc4ddd8eeeffff00001111.webp" {
		t.Errorf("VersionedAssetKey = %q, %v", key, err)
	}
	if _, err := VersionedAssetKey(testClipID, AssetHero, "not-a-uuid"); err == nil {
		t.Error("VersionedAssetKey accepted a bad version")
	}
	if got := AssetRoleKeyBase(testClipID, AssetGrid); got != "01/23/"+testClipID+"/grid" {
		t.Errorf("AssetRoleKeyBase = %q", got)
	}
	at := time.UnixMilli(1_700_000_000_000)
	if got := UserAssetURL("k.webp", at); got != "/api/v1/assets/users/k.webp?v=loyw3v28" {
		t.Errorf("UserAssetURL = %q", got)
	}
	run := "fedcba98-7654-4321-8000-000000000000"
	if got := RunScopedThumbKey(testClipID, run); got != "01/23/"+testClipID+"/thumb-fedcba987654.jpg" {
		t.Errorf("thumb key = %s", got)
	}
	if got := RunScopedRenditionKey(testClipID, run, "720p"); got != "01/23/"+testClipID+"/rendition-720p-fedcba987654.mp4" {
		t.Errorf("rendition key = %s", got)
	}
}

func TestThumbnailVariants(t *testing.T) {
	thumb := "01/23/" + testClipID + "/thumb-abc.jpg"
	keys := ThumbnailVariantKeys(thumb)
	if len(keys) != 3 || keys[0] != thumb+".w320.webp" || keys[2] != thumb+".w1280.webp" {
		t.Fatalf("ThumbnailVariantKeys = %v", keys)
	}
	if ThumbnailVariantKeys(keys[1]) != nil {
		t.Error("a variant has variants")
	}
	for key, want := range map[string]string{
		thumb + ".w640.webp":  thumb,
		thumb + ".w641.webp":  "",
		thumb + ".w0640.webp": "",
		thumb + ".w.webp":     "",
		thumb + ".w640.jpg":   "",
		thumb:                 "",
	} {
		base, ok := ThumbnailVariantBase(key)
		if base != want || ok != (want != "") {
			t.Errorf("ThumbnailVariantBase(%q) = %q, %v", key, base, ok)
		}
	}
}

func TestClipKeyNamespace(t *testing.T) {
	dir := "01/23/" + testClipID
	for key, want := range map[string]Namespace{
		dir + "/thumb-1.jpg":           NamespaceThumbnails,
		dir + "/THUMB-1.JPG":           NamespaceThumbnails,
		dir + "/thumb-1.jpg.w320.webp": NamespaceThumbnails,
		dir + "/source.mp4":            NamespaceClips,
		dir + "/thumb-1.png":           NamespaceClips,
		"uploads/r/a/source.mp4":       NamespaceClips,
	} {
		if got := ClipKeyNamespace(key); got != want {
			t.Errorf("ClipKeyNamespace(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestValidateKey(t *testing.T) {
	for _, key := range []string{"a", "a/b.mp4", "aa/bb/id/source.mp4.parts/1.part"} {
		if err := ValidateKey(key); err != nil {
			t.Errorf("ValidateKey(%q): %v", key, err)
		}
	}
	for _, key := range []string{"", "/a", "a/", "a//b", "a/./b", "a/../b", "..", "a\\b", "a\x00b", "a?b", "a#b", strings.Repeat("x", 2049)} {
		if err := ValidateKey(key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ValidateKey(%q) = %v, want ErrInvalidKey", key, err)
		}
	}
}

func TestClipKeyClipID(t *testing.T) {
	for key, want := range map[string]string{
		"01/23/" + testClipID + "/source.mp4":                  testClipID,
		"01/23/" + strings.ToUpper(testClipID) + "/source.mp4": testClipID,
		"01/24/" + testClipID + "/source.mp4":                  "",
		"01/23/" + testClipID + "/sub/source.mp4":              "",
		"01/23/" + testClipID + "/":                            "",
		"uploads/r/a/source.mp4":                               "",
	} {
		got, ok := clipKeyClipID(key)
		if got != want || ok != (want != "") {
			t.Errorf("clipKeyClipID(%q) = %q, %v", key, got, ok)
		}
	}
}

func TestProducers(t *testing.T) {
	dir := "01/23/" + testClipID
	intents := ClipDeletionIntents(ClipDeletionSnapshot{
		ClipID:        testClipID,
		SourceKey:     dir + "/source.mp4",
		ThumbKey:      dir + "/thumb-1.jpg",
		RenditionKeys: []string{dir + "/720p.mp4", dir + "/source.mp4"},
		StoredObjects: []ObjectRef{{NamespaceThumbnails, dir + "/thumb-1.jpg"}, {NamespaceClips, dir + "/orphan.mp4"}},
	})
	var got []string
	for _, intent := range intents {
		got = append(got, string(intent.Namespace)+":"+intent.Key[len(dir)+1:])
		if intent.Reason != "clip deleted" || intent.Source != (DeletionSource{"clip", testClipID}) {
			t.Errorf("intent %+v", intent)
		}
	}
	if strings.Join(got, ",") != "clips:source.mp4,clips:720p.mp4,thumbnails:thumb-1.jpg,clips:orphan.mp4" {
		t.Errorf("ClipDeletionIntents = %v", got)
	}

	media := MediaAssetDeletionIntents([]string{"", dir + "/thumb-2.jpg", dir + "/A.mp4"}, []string{dir + "/a.MP4"}, "r", DeletionSource{Type: "x"})
	if len(media) != 1 || media[0].Namespace != NamespaceThumbnails {
		t.Errorf("MediaAssetDeletionIntents = %+v", media)
	}

	poster := PosterDeletionIntents(dir+"/thumb-old.jpg", dir+"/thumb-new.jpg", true, "att")
	if len(poster) != 1 || poster[0].Key != dir+"/thumb-old.jpg" || poster[0].Reason != "poster replaced" {
		t.Errorf("accepted poster = %+v", poster)
	}
	poster = PosterDeletionIntents(dir+"/thumb-old.jpg", dir+"/thumb-new.jpg", false, "att")
	if len(poster) != 1 || poster[0].Key != dir+"/thumb-new.jpg" || poster[0].Reason != "poster update rejected" {
		t.Errorf("rejected poster = %+v", poster)
	}
}

func TestManagedAssetDeletionIntents(t *testing.T) {
	owner := testClipID
	key, _ := VersionedAssetKey(owner, AssetAvatar, "aaaabbbbccccdddd1111222233334444")
	other, _ := VersionedAssetKey("ffff0000-1111-4222-8333-444455556666", AssetAvatar, "aaaabbbbccccdddd1111222233334444")
	banner, _ := VersionedAssetKey(owner, AssetBanner, "aaaabbbbccccdddd1111222233334444")
	tests := []struct {
		url, retained string
		want          string
	}{
		{UserAssetPathPrefix + key + "?v=abc", "", key},
		{UserAssetPathPrefix + key, "", key},
		{UserAssetPathPrefix + key, strings.ToUpper(key), ""},
		{"/api/assets/users/" + key, "", ""},
		{GameAssetPathPrefix + key, "", ""},
		{"https://cdn.example/" + key, "", ""},
		{UserAssetPathPrefix + other, "", ""},
		{UserAssetPathPrefix + banner, "", ""},
		{UserAssetPathPrefix + strings.TrimSuffix(key, ".webp") + ".png", "", ""},
		{"", "", ""},
	}
	for _, tt := range tests {
		intents := ManagedAssetDeletionIntents(UserAssetPathPrefix, owner, ManagedAssetDeletion{
			Role: AssetAvatar, PreviousURL: tt.url, RetainedKey: tt.retained,
			Reason: "avatar replaced", Source: DeletionSource{Type: "user-asset", ID: owner},
		})
		got := ""
		if len(intents) == 1 {
			got = intents[0].Key
			if intents[0].Namespace != NamespaceAssets {
				t.Errorf("namespace %q", intents[0].Namespace)
			}
		}
		if got != tt.want || len(intents) > 1 {
			t.Errorf("ManagedAssetDeletionIntents(%q, retained %q) = %+v, want %q", tt.url, tt.retained, intents, tt.want)
		}
	}
}
