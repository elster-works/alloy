// Package users holds the public shapes of a user that other domains embed
// in their responses (UserSummary and PublicUser), with the columns and scan
// targets to read them in the same query as the row that references the
// user. Account management (profile assets, themes, deletion) lives in
// internal/accounts, credentials and sign-in in internal/identity.
package users

import "github.com/elster-works/funkbild/server/internal/httpx"

// Summary is a user wherever one is referenced inline (the UserSummary
// schema): clip mentions, search results, creators.
type Summary struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	DisplayName *string `json:"displayName"`
	Image       *string `json:"image"`
}

// SummaryColumns lists the "user" columns behind a Summary, qualified with
// the alias u, in the order ScanTargets reads them.
const SummaryColumns = `u.id, u.username, u.display_name, u.image`

// ScanTargets returns the destinations for SummaryColumns.
func (s *Summary) ScanTargets() []any {
	return []any{&s.ID, &s.Username, &s.DisplayName, &s.Image}
}

// Public is a user's public profile identity (the PublicUser schema).
type Public struct {
	ID          string     `json:"id"`
	Username    string     `json:"username"`
	DisplayName *string    `json:"displayName"`
	Image       *string    `json:"image"`
	Banner      *string    `json:"banner"`
	CreatedAt   httpx.Time `json:"createdAt"`
	UpdatedAt   httpx.Time `json:"updatedAt"`
}

// PublicColumns lists the "user" columns behind a Public, qualified with the
// alias u, in the order ScanTargets reads them.
const PublicColumns = `u.id, u.username, u.display_name, u.image, u.banner, u.created_at, u.updated_at`

// ScanTargets returns the destinations for PublicColumns.
func (p *Public) ScanTargets() []any {
	return []any{&p.ID, &p.Username, &p.DisplayName, &p.Image, &p.Banner, &p.CreatedAt, &p.UpdatedAt}
}
