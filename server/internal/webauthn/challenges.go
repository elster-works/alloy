package webauthn

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// auth_challenge holds single-use rows with a deadline: OAuth state and
// pending links, WebAuthn challenges, account reactivation tokens and passkey
// links. The expiry worker sweeps them; reads also ignore expired rows, so a
// late sweep never lets one through.

// Challenge contains the values a sign-in flow needs after consumption.
type Challenge struct {
	UserID    *string
	Challenge string
	Payload   json.RawMessage
}

// NewChallengeRow is a challenge to store.
type NewChallengeRow struct {
	Purpose    string
	Identifier string
	Challenge  string
	// Payload is marshalled to the jsonb payload column; nil stores {}.
	Payload any
	// UserID ties the row to an account, so deleting the account removes
	// it. Empty for none (sign-up has no account yet).
	UserID string
	TTL    time.Duration
}

// ChallengeMatch selects a challenge of one purpose either by ID, or by
// Identifier and Challenge together when ID is empty.
type ChallengeMatch struct {
	Purpose    string
	ID         string
	Identifier string
	Challenge  string
}

// Challenges stores auth_challenge rows.
type Challenges struct {
	wake func()
}

// NewChallenges returns a store. wake, which may be nil, is called after
// every insert so the expiry worker learns about the new deadline; its
// startup and reconcile passes cover inserts made before it ran.
func NewChallenges(wake func()) *Challenges {
	return &Challenges{wake: wake}
}

// Insert stores a challenge and returns its id.
func (c *Challenges) Insert(ctx context.Context, q db.Querier, in NewChallengeRow) (string, error) {
	payload := []byte("{}")
	if in.Payload != nil {
		var err error
		if payload, err = json.Marshal(in.Payload); err != nil {
			return "", fmt.Errorf("encode challenge payload: %w", err)
		}
	}
	var id string
	err := q.QueryRow(ctx,
		`insert into auth_challenge (user_id, purpose, identifier, challenge, payload, expires_at)
		 values ($1, $2, $3, $4, $5, now() + $6 * interval '1 millisecond')
		 returning id::text`,
		db.NullIfEmpty(in.UserID), in.Purpose, in.Identifier, in.Challenge, payload, in.TTL.Milliseconds(),
	).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("insert auth challenge: %w", err)
	}
	if c.wake != nil {
		c.wake()
	}
	return id, nil
}

// Consume deletes the matching unexpired challenge and returns it, or
// returns ErrChallengeExpired. Of concurrent consumers exactly one gets the
// row. A match by identifier and challenge deletes every matching row and
// returns one of them.
func (c *Challenges) Consume(ctx context.Context, q db.Querier, m ChallengeMatch) (*Challenge, error) {
	where := `identifier = $2 and challenge = $3`
	args := []any{m.Purpose, m.Identifier, m.Challenge}
	if m.ID != "" {
		if !httpx.IsUUID(m.ID) {
			return nil, ErrChallengeExpired
		}
		where = `id = $2`
		args = []any{m.Purpose, m.ID}
	}
	var ch Challenge
	err := q.QueryRow(ctx, `delete from auth_challenge
		where purpose = $1 and expires_at > now() and `+where+`
		returning user_id::text, challenge, payload`, args...).Scan(&ch.UserID, &ch.Challenge, &ch.Payload)
	if db.IsNoRows(err) {
		return nil, ErrChallengeExpired
	}
	if err != nil {
		return nil, fmt.Errorf("consume auth challenge: %w", err)
	}
	return &ch, nil
}
