package db

import "testing"

func TestSetsStatementCache(t *testing.T) {
	for url, want := range map[string]bool{
		"postgres://u@h/funkbild":                                              false,
		"postgres://u@h/funkbild?statement_cache_capacity=128":                 true,
		"postgresql://u@h/funkbild?sslmode=disable&statement_cache_capacity=0": true,
		// Percent-encoding does not hide the parameter.
		"postgres://u@h/funkbild?statement%5Fcache%5Fcapacity=128": true,
		// Only the parameter counts, not the same words elsewhere.
		"postgres://u@h/statement_cache_capacity":                           false,
		"postgres://u@h/funkbild?application_name=statement_cache_capacity": false,
		"host=h dbname=funkbild":                                            false,
		"host=h dbname=funkbild statement_cache_capacity=128":               true,
		"host=h dbname=statement_cache_capacity":                            false,
		// Keyword strings allow spaces around the sign and quoted values.
		"host=h dbname=funkbild statement_cache_capacity = 128":                    true,
		"host=h application_name='x statement_cache_capacity=128' dbname=funkbild": false,
	} {
		if got := setsStatementCache(url); got != want {
			t.Errorf("%s: %v, want %v", url, got, want)
		}
	}
}

func TestCleanText(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"plain", "plain"},
		{"a\x00b\x00", "ab"},
		{"\xff\xfeok\xc3", "\uFFFDok\uFFFD"},
		{"äöü€𝄞z", "äöü€𝄞z"},
		{"äöü€𝄞zz", "äöü€𝄞z"}, // cut between characters, not bytes
		{"\x00\x00abcdef", "abcdef"},
		{"\xed\xa0\x80 half a surrogate pair", "\uFFFD half"},
	} {
		if got := CleanText(tc.in, 6); got != tc.want {
			t.Errorf("CleanText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
