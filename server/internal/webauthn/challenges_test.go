package webauthn

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestChallengeStore(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	var wakes atomic.Int32
	store := NewChallenges(func() { wakes.Add(1) })
	user := testutil.CreateUser(t, pool, testutil.UserOptions{})

	username := "zoe"
	id, err := store.Insert(ctx, pool, NewChallengeRow{
		Purpose: PurposeRegistration, Identifier: "zoe", Challenge: "c1",
		Payload: RegistrationPayload{Username: &username, Context: testCtx},
		UserID:  user.ID, TTL: RegistrationTTL,
	})
	testutil.NoError(t, err)
	if wakes.Load() != 1 {
		t.Fatalf("wake called %d times", wakes.Load())
	}

	expires := testutil.Value[time.Time](t, pool, `select expires_at from auth_challenge where id=$1 and identifier='zoe'`, id)
	if d := time.Until(expires); d < 14*time.Minute || d > 16*time.Minute {
		t.Fatalf("expires in %v", d)
	}

	if _, err := store.Consume(ctx, pool, ChallengeMatch{Purpose: PurposeAuthentication, ID: id}); !errors.Is(err, ErrChallengeExpired) {
		t.Fatalf("wrong purpose: %v", err)
	}
	match := ChallengeMatch{Purpose: PurposeRegistration, ID: id}
	found, err := store.Consume(ctx, pool, match)
	testutil.NoError(t, err)
	if found.Challenge != "c1" || found.UserID == nil || *found.UserID != user.ID {
		t.Fatalf("%+v", found)
	}
	payload, err := ParseRegistrationPayload(found.Payload)
	if err != nil || *payload.Username != "zoe" || payload.Context != testCtx {
		t.Fatalf("%+v %v", payload, err)
	}

	if _, err := store.Consume(ctx, pool, match); !errors.Is(err, ErrChallengeExpired) {
		t.Fatalf("second consume: %v", err)
	}
	// Not a uuid: no match, no query error.
	if _, err := store.Consume(ctx, pool, ChallengeMatch{Purpose: PurposeRegistration, ID: "nope"}); !errors.Is(err, ErrChallengeExpired) {
		t.Fatalf("non-uuid id: %v", err)
	}
}

func TestChallengeStoreExpiry(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	store := NewChallenges(nil)

	input := NewChallengeRow{Purpose: PurposeAuthentication, Identifier: DiscoverableIdentifier, Challenge: "c", TTL: -time.Second}
	expired, err := store.Insert(ctx, pool, input)
	testutil.NoError(t, err)
	if _, err := store.Consume(ctx, pool, ChallengeMatch{Purpose: input.Purpose, ID: expired}); !errors.Is(err, ErrChallengeExpired) {
		t.Fatalf("expired consume: %v", err)
	}

	// A text match consumes every live duplicate but leaves the expired
	// challenge for the worker. A nil payload is stored as {}.
	match := ChallengeMatch{Purpose: input.Purpose, Identifier: input.Identifier, Challenge: input.Challenge}
	input.TTL = AuthenticationTTL
	for range 2 {
		_, err := store.Insert(ctx, pool, input)
		testutil.NoError(t, err)
	}
	row, err := store.Consume(ctx, pool, match)
	if err != nil || row.UserID != nil || string(row.Payload) != "{}" {
		t.Fatalf("%+v %v", row, err)
	}
	if left := testutil.Value[[]string](t, pool, `select array_agg(id::text) from auth_challenge`); len(left) != 1 || left[0] != expired {
		t.Fatalf("remaining challenges: %v", left)
	}
}

func TestChallengeConsumeIsExclusive(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	store := NewChallenges(nil)
	id, err := store.Insert(ctx, pool, NewChallengeRow{Purpose: PurposeAuthentication, Identifier: DiscoverableIdentifier, Challenge: "c", TTL: time.Minute})
	testutil.NoError(t, err)
	results := testutil.Concurrent(8, func(int) error {
		_, err := store.Consume(ctx, pool, ChallengeMatch{Purpose: PurposeAuthentication, ID: id})
		return err
	})
	won := 0
	for _, err := range results {
		if err == nil {
			won++
		} else if !errors.Is(err, ErrChallengeExpired) {
			t.Fatal(err)
		}
	}
	if won != 1 {
		t.Fatalf("%d consumers got the challenge", won)
	}
}
