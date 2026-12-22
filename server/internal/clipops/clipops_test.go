package clipops_test

import (
	"context"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clipops"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// TestRecordViewMatchesEvaluate keeps the view statement's inline policy in
// step with clips.Evaluate under PolicyEngagement.
func TestRecordViewMatchesEvaluate(t *testing.T) {
	pool := testutil.DB(t)
	ops := &clipops.Service{Pool: pool}
	ctx := context.Background()
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	disabledAuthor := testutil.CreateUser(t, pool, testutil.UserOptions{Status: "disabled"})
	admin := testutil.CreateUser(t, pool, testutil.UserOptions{Role: "admin"})
	disabledAdmin := testutil.CreateUser(t, pool, testutil.UserOptions{Role: "admin", Status: "disabled"})
	stranger := testutil.CreateUser(t, pool, testutil.UserOptions{})

	viewers := map[string]*auth.User{
		"anonymous": nil, "author": &author, "disabled author": &disabledAuthor,
		"admin": &admin, "disabled admin": &disabledAdmin, "stranger": &stranger,
	}
	for _, owner := range []auth.User{author, disabledAuthor} {
		for _, status := range []string{clips.StatusPending, clips.StatusProcessing, clips.StatusReady, clips.StatusFailed} {
			for _, privacy := range []string{clips.PrivacyPublic, clips.PrivacyUnlisted, clips.PrivacyPrivate} {
				id := testutil.Value[string](t, pool, `
					insert into clip (author_id, title, status, privacy, source_key, source_content_type)
					values ($1, 'c', $2, $3, 'x/source.mp4', 'video/mp4') returning id`, owner.ID, status, privacy)
				for name, viewer := range viewers {
					_, policyErr := clips.Evaluate(clips.PolicyEngagement, viewer, clips.Subject{
						AuthorID: owner.ID, Privacy: privacy, Status: status, AuthorDisabled: owner.Status == "disabled",
					})
					err := ops.RecordView(ctx, id, clipops.ResolveViewer(viewer, ""))
					if (err == nil) != (policyErr == nil) {
						t.Errorf("owner %s, %s %s, viewer %s: RecordView %v, Evaluate %v",
							owner.Status, status, privacy, name, err, policyErr)
					}
				}
			}
		}
	}
}
