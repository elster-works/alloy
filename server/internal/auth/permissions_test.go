package auth_test

import (
	"slices"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
)

func TestPermSetImplicationsAndIntersection(t *testing.T) {
	uploadOnly, ok := auth.ParsePermSet([]string{auth.PermClipsUpload})
	if !ok {
		t.Fatal("failed to parse clips:upload")
	}
	draftOnly, _ := auth.ParsePermSet([]string{auth.PermClipsUploadDraft})

	if !uploadOnly.Has(auth.PermClipsUploadDraft) {
		t.Error("clips:upload must imply clips:upload_draft")
	}
	if draftOnly.Has(auth.PermClipsUpload) {
		t.Error("clips:upload_draft must not imply clips:upload")
	}

	// User holds clips:upload, token requests clips:upload_draft -> stays draft-only.
	got := auth.IntersectPerms(uploadOnly, draftOnly)
	if !slices.Equal(got.Names(), []string{auth.PermClipsUploadDraft}) {
		t.Errorf("Intersect(upload, draft) = %v, want [clips:upload_draft]", got.Names())
	}
	// User holds clips:upload, token requests clips:upload -> stays clips:upload.
	got = auth.IntersectPerms(uploadOnly, uploadOnly)
	if !slices.Equal(got.Names(), []string{auth.PermClipsUpload}) {
		t.Errorf("Intersect(upload, upload) = %v, want [clips:upload]", got.Names())
	}
	// User downgraded to clips:upload_draft, token had clips:upload -> gracefully capped to draft.
	got = auth.IntersectPerms(draftOnly, uploadOnly)
	if !slices.Equal(got.Names(), []string{auth.PermClipsUploadDraft}) {
		t.Errorf("Intersect(draft, upload) = %v, want [clips:upload_draft]", got.Names())
	}
}

func TestParseScopeParam(t *testing.T) {
	names, set, ok := auth.ParseScopeParam("clips:write  clips:read clips:write")
	if !ok || !slices.Equal(names, []string{auth.PermClipsRead, auth.PermClipsWrite}) || !set.HasAll(auth.PermClipsRead, auth.PermClipsWrite) {
		t.Fatalf("ParseScopeParam valid = (%v, %v, %v)", names, set, ok)
	}
	for _, bad := range []string{"", "   ", "unknown:perm", "clips:read nope"} {
		if _, _, ok := auth.ParseScopeParam(bad); ok {
			t.Errorf("ParseScopeParam(%q) accepted", bad)
		}
	}
}
