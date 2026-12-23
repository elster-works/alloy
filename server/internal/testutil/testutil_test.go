package testutil_test

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

// Deployments run on UTF-8. On a cluster whose default is SQL_ASCII, length
// checks and case folding in SQL would otherwise count and compare bytes.
func TestDatabasesAreUTF8(t *testing.T) {
	for name, databaseURL := range map[string]func(testing.TB) string{
		"migrated": testutil.DatabaseURL,
		"empty":    testutil.EmptyDatabaseURL,
	} {
		t.Run(name, func(t *testing.T) {
			conn, err := pgx.Connect(t.Context(), databaseURL(t))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close(t.Context())
			if encoding := testutil.Value[string](t, conn, `show server_encoding`); encoding != "UTF8" {
				t.Errorf("server_encoding = %s, want UTF8", encoding)
			}
			if length := testutil.Value[int](t, conn, `select char_length($1::text)`, "Größe"); length != 5 {
				t.Errorf("char_length = %d, want 5", length)
			}
		})
	}
}
