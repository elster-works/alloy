package db

import "testing"

func TestSetsStatementCache(t *testing.T) {
	for url, want := range map[string]bool{
		"postgres://u@h/alloy":                                              false,
		"postgres://u@h/alloy?statement_cache_capacity=128":                 true,
		"postgresql://u@h/alloy?sslmode=disable&statement_cache_capacity=0": true,
		// Percent-encoding does not hide the parameter.
		"postgres://u@h/alloy?statement%5Fcache%5Fcapacity=128": true,
		// Only the parameter counts, not the same words elsewhere.
		"postgres://u@h/statement_cache_capacity":                        false,
		"postgres://u@h/alloy?application_name=statement_cache_capacity": false,
		"host=h dbname=alloy":                                            false,
		"host=h dbname=alloy statement_cache_capacity=128":               true,
		"host=h dbname=statement_cache_capacity":                         false,
		// Keyword strings allow spaces around the sign and quoted values.
		"host=h dbname=alloy statement_cache_capacity = 128":                    true,
		"host=h application_name='x statement_cache_capacity=128' dbname=alloy": false,
	} {
		if got := setsStatementCache(url); got != want {
			t.Errorf("%s: %v, want %v", url, got, want)
		}
	}
}
