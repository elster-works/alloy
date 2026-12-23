package clips

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// MentionsMax caps how many users may be mentioned on a single clip.
const MentionsMax = 50

// MetadataInput is shared by createClip and updateClip. On update,
// an absent field is left alone. Explicit null clears nullable fields
// (description and gameId).
type MetadataInput struct {
	Title            httpx.Optional[string]   `json:"title"`
	Description      httpx.Optional[string]   `json:"description"`
	GameID           httpx.Optional[string]   `json:"gameId"`
	Privacy          httpx.Optional[string]   `json:"privacy"`
	MentionedUserIDs httpx.Optional[[]string] `json:"mentionedUserIds"`
	Tags             httpx.Optional[[]string] `json:"tags"`
}

// Metadata holds the validated values. A blank description clears it.
// The caller uses the input's Set flags to distinguish clears from omissions.
type Metadata struct {
	Title            *string
	Description      *string
	GameID           *string
	Privacy          *string
	MentionedUserIDs []string
	Tags             []string
}

// Validate checks clip fields in wire order. Creation requires a title,
// defaults to public and reports type-specific errors for null values.
func (r *MetadataInput) Validate(v *httpx.Validator, create bool) Metadata {
	const (
		titleMax       = 100
		descriptionMax = 2000
		rawTagMax      = TagMaxLength + 1 // allow the leading "#"
	)
	var out Metadata
	stringError, arrayError, tagUnit := "Must not be null", "Must not be null", "items"
	if create {
		stringError, arrayError, tagUnit = "Expected string", "Expected array", "entries"
		out.Privacy = new(PrivacyPublic)
	}
	checkLength := func(path, value string, max int) {
		if utf8.RuneCountInString(value) > max {
			v.Add(path, fmt.Sprintf("Must be at most %d characters", max))
		}
	}
	switch {
	case create && (!r.Title.Set || r.Title.Null):
		v.Add("title", "Required")
	case r.Title.Null:
		v.Add("title", stringError)
	case r.Title.Set:
		title := strings.TrimSpace(r.Title.Value)
		v.Check(title != "", "title", "Must not be empty")
		checkLength("title", title, titleMax)
		out.Title = &title
	}
	if r.Description.Set && !r.Description.Null {
		if description := strings.TrimSpace(r.Description.Value); description != "" {
			checkLength("description", description, descriptionMax)
			out.Description = &description
		}
	}
	if id := r.GameID.Ptr(); id != nil && v.Check(httpx.IsUUID(*id), "gameId", "Expected a UUID") {
		out.GameID = new(strings.ToLower(*id))
	}
	if r.Privacy.Null {
		v.Add("privacy", stringError)
	} else if r.Privacy.Set {
		switch r.Privacy.Value {
		case PrivacyPublic, PrivacyUnlisted, PrivacyPrivate:
			out.Privacy = r.Privacy.Ptr()
		default:
			v.Add("privacy", "Must be one of: public, unlisted, private")
		}
	}
	if r.MentionedUserIDs.Null {
		v.Add("mentionedUserIds", arrayError)
	} else if len(r.MentionedUserIDs.Value) > MentionsMax {
		v.Add("mentionedUserIds", fmt.Sprintf("Must have at most %d %s", MentionsMax, tagUnit))
	}
	if create || !r.MentionedUserIDs.Null {
		out.MentionedUserIDs = r.MentionedUserIDs.Value
		for i, id := range out.MentionedUserIDs {
			v.Check(httpx.IsUUID(id), fmt.Sprintf("mentionedUserIds.%d", i), "Expected a UUID")
		}
	}
	if r.Tags.Null {
		v.Add("tags", arrayError)
	} else if len(r.Tags.Value) > TagsMax {
		v.Add("tags", fmt.Sprintf("Must have at most %d %s", TagsMax, tagUnit))
	}
	if create || !r.Tags.Null {
		out.Tags = r.Tags.Value
		for i, tag := range out.Tags {
			checkLength(fmt.Sprintf("tags.%d", i), tag, rawTagMax)
		}
	}
	return out
}

// GameName resolves the denormalized display name before the clip write.
func (m *Metadata) GameName(ctx context.Context, catalog *games.Service) (*string, error) {
	if m.GameID == nil {
		return nil, nil
	}
	ref, err := catalog.GetByID(ctx, *m.GameID)
	if err != nil {
		return nil, err
	}
	if ref == nil {
		return nil, httpx.BadRequest("Unknown game")
	}
	return &ref.Name, nil
}

// InsertRelations adds mentions and tags to a new clip or after the changed
// lists have been cleared. Selecting users by UUID drops unknown IDs and
// duplicates (including case variants), and excludes the clip's author.
func (m *Metadata) InsertRelations(ctx context.Context, tx pgx.Tx, clipID, authorID string) error {
	if len(m.MentionedUserIDs) > 0 {
		if _, err := tx.Exec(ctx, `
			insert into clip_mention (clip_id, mentioned_user_id)
			select $1, id from "user" where id = any($2::uuid[]) and id <> $3`, clipID, m.MentionedUserIDs, authorID); err != nil {
			return fmt.Errorf("insert clip mentions: %w", err)
		}
	}
	if tags := NormalizeTags(m.Tags); len(tags) > 0 {
		if _, err := tx.Exec(ctx, `insert into clip_tag (clip_id, tag) select $1, unnest($2::text[])`, clipID, tags); err != nil {
			return fmt.Errorf("insert clip tags: %w", err)
		}
	}
	return nil
}
