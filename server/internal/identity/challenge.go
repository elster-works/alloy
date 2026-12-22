package identity

import (
	"context"
	"encoding/json"
	"time"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// auth_challenge holds single-use rows with a deadline: OAuth state and
// pending links, WebAuthn challenges, account reactivation tokens and
// passkey links. This package uses three purposes; the expiry sweeper
// deletes rows past their deadline, and every lookup ignores them.
const (
	purposeReactivation     = "account-reactivation"
	purposePasskeyLink      = "passkey-link"
	purposeOAuthPendingLink = "oauth-pending-link"
)

type challengeRow struct {
	ID      string
	UserID  *string
	Payload json.RawMessage
}

// insertChallenge stores a challenge and returns its id.
func (s *Service) insertChallenge(ctx context.Context, q db.Querier, purpose, identifier, challenge string, payload any, userID *string, ttl time.Duration) (string, error) {
	if payload == nil {
		payload = struct{}{}
	}
	body, err := marshalPayload(payload)
	if err != nil {
		return "", err
	}
	var id string
	err = q.QueryRow(ctx,
		`insert into auth_challenge (user_id, purpose, identifier, challenge, payload, expires_at)
		 values ($1, $2, $3, $4, $5::jsonb, $6)
		 returning id`,
		userID, purpose, identifier, challenge, body, s.now().Add(ttl),
	).Scan(&id)
	if err != nil {
		return "", err
	}
	if s.wakeChallenges != nil {
		s.wakeChallenges()
	}
	return id, nil
}

// findChallenge returns the unexpired challenge matching identifier and
// challenge without using it up, or nil.
func (s *Service) findChallenge(ctx context.Context, purpose, identifier, challenge string) (*challengeRow, error) {
	var row challengeRow
	err := s.pool.QueryRow(ctx,
		`select id, user_id, payload from auth_challenge
		 where purpose = $1 and identifier = $2 and challenge = $3 and expires_at > $4
		 limit 1`,
		purpose, identifier, challenge, s.now(),
	).Scan(&row.ID, &row.UserID, &row.Payload)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// consumeChallenge deletes and returns the unexpired challenge matching
// identifier and challenge, or nil.
func (s *Service) consumeChallenge(ctx context.Context, q db.Querier, purpose, identifier, challenge string) (*challengeRow, error) {
	return scanConsumed(q.QueryRow(ctx,
		`delete from auth_challenge
		 where purpose = $1 and identifier = $2 and challenge = $3 and expires_at > $4
		 returning id, user_id, payload`,
		purpose, identifier, challenge, s.now(),
	))
}

// consumeChallengeByID deletes and returns the unexpired challenge with this
// id, or nil.
func (s *Service) consumeChallengeByID(ctx context.Context, q db.Querier, purpose, id string) (*challengeRow, error) {
	if !httpx.IsUUID(id) {
		return nil, nil
	}
	return scanConsumed(q.QueryRow(ctx,
		`delete from auth_challenge
		 where purpose = $1 and id = $2 and expires_at > $3
		 returning id, user_id, payload`,
		purpose, id, s.now(),
	))
}

func scanConsumed(row interface{ Scan(...any) error }) (*challengeRow, error) {
	var out challengeRow
	err := row.Scan(&out.ID, &out.UserID, &out.Payload)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}
