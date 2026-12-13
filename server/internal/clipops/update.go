package clipops

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
)

// Limits of the clip text fields, in UTF-16 code units.
const (
	TitleMaxLength       = 100
	DescriptionMaxLength = 2000
	// tagInputMaxLength bounds one raw tag: the leading "#" plus a little
	// slack, before sanitizing trims it to clips.TagMaxLength.
	tagInputMaxLength = clips.TagMaxLength + 1
)

// UpdateRequest is the UpdateClipRequest body. Absent fields stay
// unchanged; null is accepted only for gameId.
type UpdateRequest struct {
	Title            httpx.Optional[string]   `json:"title"`
	Description      httpx.Optional[string]   `json:"description"`
	GameID           httpx.Optional[string]   `json:"gameId"`
	Privacy          httpx.Optional[string]   `json:"privacy"`
	MentionedUserIDs httpx.Optional[[]string] `json:"mentionedUserIds"`
	Tags             httpx.Optional[[]string] `json:"tags"`
}

// update is a validated UpdateRequest.
type update struct {
	title *string
	// description is set when descriptionSet; nil clears it.
	descriptionSet bool
	description    *string
	// gameID is set when gameSet; nil detaches the game.
	gameSet     bool
	gameID      *string
	privacy     *string
	mentionsSet bool
	mentions    []string
	tagsSet     bool
	tags        []string
}

// validate applies the UpdateBody rules: title trimmed to 1..100,
// description trimmed to at most 2000 with "" meaning null, gameId a UUID
// or null, privacy one of the three values, mentions UUIDs (lowercased),
// and at most 10 raw tags of at most 51 characters. Raw tags are only
// bounded here; normalizing happens after.
func (req *UpdateRequest) validate() (update, error) {
	v := httpx.NewValidator("request body")
	var u update
	notNull := func(set, null bool, path string) bool {
		return v.Check(!(set && null), path, "Must not be null")
	}

	if notNull(req.Title.Set, req.Title.Null, "title") && req.Title.Set {
		title := strings.TrimSpace(req.Title.Value)
		n := httpx.JSLength(title)
		if v.Check(n >= 1, "title", "Must not be empty") &&
			v.Check(n <= TitleMaxLength, "title", "Must be at most "+strconv.Itoa(TitleMaxLength)+" characters") {
			u.title = &title
		}
	}
	if notNull(req.Description.Set, req.Description.Null, "description") && req.Description.Set {
		description := strings.TrimSpace(req.Description.Value)
		if v.Check(httpx.JSLength(description) <= DescriptionMaxLength, "description",
			"Must be at most "+strconv.Itoa(DescriptionMaxLength)+" characters") {
			u.descriptionSet = true
			if description != "" {
				u.description = &description
			}
		}
	}
	if req.GameID.Set {
		u.gameSet = true
		if !req.GameID.Null {
			id := req.GameID.Value
			if v.Check(httpx.IsUUID(id), "gameId", "Expected a UUID") {
				id = strings.ToLower(id)
				u.gameID = &id
			}
		}
	}
	if notNull(req.Privacy.Set, req.Privacy.Null, "privacy") && req.Privacy.Set {
		switch p := req.Privacy.Value; p {
		case clips.PrivacyPublic, clips.PrivacyUnlisted, clips.PrivacyPrivate:
			u.privacy = &p
		default:
			v.Add("privacy", "Must be one of: public, unlisted, private")
		}
	}
	if notNull(req.MentionedUserIDs.Set, req.MentionedUserIDs.Null, "mentionedUserIds") && req.MentionedUserIDs.Set {
		u.mentionsSet = true
		u.mentions = make([]string, 0, len(req.MentionedUserIDs.Value))
		for i, id := range req.MentionedUserIDs.Value {
			if v.Check(httpx.IsUUID(id), "mentionedUserIds."+strconv.Itoa(i), "Expected a UUID") {
				u.mentions = append(u.mentions, strings.ToLower(id))
			}
		}
	}
	if notNull(req.Tags.Set, req.Tags.Null, "tags") && req.Tags.Set {
		raw := req.Tags.Value
		v.Check(len(raw) <= clips.TagsMax, "tags", "Must have at most "+strconv.Itoa(clips.TagsMax)+" items")
		for i, tag := range raw {
			v.Check(httpx.JSLength(tag) <= tagInputMaxLength, "tags."+strconv.Itoa(i),
				"Must be at most "+strconv.Itoa(tagInputMaxLength)+" characters")
		}
		u.tagsSet = true
		u.tags = raw
	}
	return u, v.Err()
}

// Update changes a clip's metadata as its author or an admin, in any
// status, and returns the clip. viewer is the session's active account.
func (s *Service) Update(ctx context.Context, viewer *auth.User, clipID string, req UpdateRequest) (*clips.Clip, error) {
	u, err := req.validate()
	if err != nil {
		return nil, err
	}
	row, err := loadMutable(ctx, s.pool, clipID, viewer, mutableRule{allowAdmin: true})
	if err != nil {
		return nil, err
	}

	var gameName *string
	if u.gameID != nil {
		ref, err := s.games.GetByID(ctx, *u.gameID)
		if err != nil {
			return nil, fmt.Errorf("look up game: %w", err)
		}
		if ref == nil {
			return nil, httpx.BadRequest("Unknown game")
		}
		gameName = &ref.Name
	}

	var mentions []string
	if u.mentionsSet {
		mentions = mentionCandidates(u.mentions, row.AuthorID)
	}
	var tags []string
	if u.tagsSet {
		tags = clips.NormalizeTags(u.tags)
	}

	// Write-once: a privacy round trip keeps the first stamp, so publishing
	// again cannot move the clip up the feed.
	publishRequested := u.privacy != nil && *u.privacy == clips.PrivacyPublic && row.Privacy != clips.PrivacyPublic

	set := []string{"updated_at = now()"}
	args := []any{clipID}
	assign := func(column string, value any) {
		args = append(args, value)
		set = append(set, column+" = $"+strconv.Itoa(len(args)))
	}
	if u.title != nil {
		assign("title", *u.title)
	}
	if u.descriptionSet {
		assign("description", u.description)
	}
	if u.gameSet {
		assign("game_id", u.gameID)
		assign("game", gameName)
	}
	if u.privacy != nil {
		assign("privacy", *u.privacy)
		if *u.privacy == clips.PrivacyPublic {
			// Decided under the row lock this update takes: a processing
			// clip can turn ready between the read above and this write.
			// The media pipeline stamps clips that are not ready yet.
			set = append(set, `published_at = case when status = 'ready'
				then coalesce(published_at, now()) else published_at end`)
		}
	}
	updateSQL := "update clip set " + strings.Join(set, ", ") + " where id = $1"

	claimed, err := db.TxValue(ctx, s.pool, func(tx pgx.Tx) (int, error) {
		tag, err := tx.Exec(ctx, updateSQL, args...)
		if err != nil {
			return 0, fmt.Errorf("update clip: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return 0, httpx.NotFound()
		}
		if u.mentionsSet {
			if err := replaceMentions(ctx, tx, clipID, mentions); err != nil {
				return 0, err
			}
		}
		if u.tagsSet {
			if err := replaceTags(ctx, tx, clipID, tags); err != nil {
				return 0, err
			}
		}
		if !publishRequested {
			return 0, nil
		}
		return s.webhooks.ClaimClipPublishedDeliveries(ctx, tx, clipID, "")
	})
	if err != nil {
		return nil, err
	}
	s.webhooks.WakeClaimedClipPublishedDeliveries(claimed)
	s.publishUpsert(ctx, row.AuthorID, clipID)
	return s.loadUpdated(ctx, clipID)
}

// mentionCandidates drops duplicates and the author. Unknown users are
// dropped by the insert.
func mentionCandidates(ids []string, authorID string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == authorID {
			continue
		}
		dup := false
		for _, seen := range out {
			dup = dup || seen == id
		}
		if !dup {
			out = append(out, id)
		}
	}
	return out
}

func replaceMentions(ctx context.Context, tx pgx.Tx, clipID string, userIDs []string) error {
	if _, err := tx.Exec(ctx, `delete from clip_mention where clip_id = $1`, clipID); err != nil {
		return fmt.Errorf("clear mentions: %w", err)
	}
	if len(userIDs) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `
		insert into clip_mention (clip_id, mentioned_user_id)
		select $1, u.id from "user" u where u.id = any($2::uuid[])`, clipID, userIDs)
	if err != nil {
		return fmt.Errorf("insert mentions: %w", err)
	}
	return nil
}

func replaceTags(ctx context.Context, tx pgx.Tx, clipID string, tags []string) error {
	if _, err := tx.Exec(ctx, `delete from clip_tag where clip_id = $1`, clipID); err != nil {
		return fmt.Errorf("clear tags: %w", err)
	}
	if len(tags) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `insert into clip_tag (clip_id, tag) select $1, unnest($2::text[])`, clipID, tags)
	if err != nil {
		return fmt.Errorf("insert tags: %w", err)
	}
	return nil
}

// errNotPersisted means the clip vanished between a committed change and the
// response read.
var errNotPersisted = errors.New("clip update did not persist")

// loadUpdated reads the clip for the owner's response after a change.
func (s *Service) loadUpdated(ctx context.Context, clipID string) (*clips.Clip, error) {
	c, err := clips.Load(ctx, s.pool, clipID)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, httpx.Internal(errNotPersisted)
	}
	return c, nil
}
