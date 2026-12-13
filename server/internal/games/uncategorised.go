package games

import "strings"

// The synthetic Uncategorised game collects publicly listed clips without a
// game id. It has no row; listings and the game pages synthesise it.
const (
	UncategorisedID   = "00000000-0000-4000-8000-000000000000"
	UncategorisedSlug = "uncategorised"
	UncategorisedName = "Uncategorised"
)

// UncategorisedRef is the placeholder game: source custom, no artwork.
func UncategorisedRef() Ref {
	return Ref{
		ID:     UncategorisedID,
		Source: SourceCustom,
		Name:   UncategorisedName,
		Slug:   UncategorisedSlug,
	}
}

// IsUncategorised reports whether a slug path parameter (or a game id filter)
// names the placeholder: the game pages accept its slug and its id.
func IsUncategorised(slugOrID string) bool {
	return slugOrID == UncategorisedSlug || slugOrID == UncategorisedID
}

// ClipGameName is the human label for a clip's game (webhook messages),
// covering clips without a game.
func ClipGameName(gameID, game *string) string {
	if gameID == nil {
		if game != nil {
			if trimmed := strings.TrimSpace(*game); trimmed != "" {
				return trimmed
			}
		}
		return UncategorisedName
	}
	return snapshotName(game)
}

func snapshotName(name *string) string {
	if name != nil {
		if trimmed := strings.TrimSpace(*name); trimmed != "" {
			return trimmed
		}
	}
	return "Game"
}
