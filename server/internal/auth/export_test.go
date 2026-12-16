package auth

import "slices"

// Test hooks for the external test package, which can use testutil.

// SessionLookupSQL is the session lookup's select list and join.
const SessionLookupSQL = `select ` + sessionLookupColumns + `, ` + UserColumns + `, ` + userPermsSubquery + `
	from auth_session s join "user" u on u.id = s.user_id where s.token_hash = $1`

// SessionRowScanner returns the fast decoder for the lookup's row.
func SessionRowScanner(d *SessionData) any { return sessionRow{d} }

// SessionRowScanSlow scans the same row using standard pgx destinations.
func SessionRowScanSlow(d *SessionData, scan func(...any) error) error {
	var sessionPermsCSV, userPermsCSV string
	targets := slices.Concat(
		sessionScanTargets(&d.Session),
		[]any{&sessionPermsCSV},
		UserScanTargets(&d.User),
		[]any{&userPermsCSV},
	)
	if err := scan(targets...); err != nil {
		return err
	}
	d.Session.Perms = ParsePermCSV(sessionPermsCSV)
	d.Session.Permissions = d.Session.Perms.Names()
	d.User.Perms = ParsePermCSV(userPermsCSV)
	return nil
}
