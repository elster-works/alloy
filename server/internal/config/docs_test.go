package config

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/env"
)

// documentedVariable is one table row of docs/environment.md.
type documentedVariable struct {
	name, kind, fallback, required, purpose string
}

// documentedVariables reads the tables an operator configures the server
// from: everything above the variables only tests read.
func documentedVariables(t *testing.T) []documentedVariable {
	t.Helper()
	content, err := os.ReadFile(filepath.FromSlash("../../../docs/environment.md"))
	if err != nil {
		t.Fatal(err)
	}
	operator, _, found := strings.Cut(string(content), "\n## Test-only\n")
	if !found {
		t.Fatal("docs/environment.md has no Test-only section")
	}
	var rows []documentedVariable
	for line := range strings.Lines(operator) {
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		if len(cells) != 5 {
			continue
		}
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		name, ok := code(cells[0])
		if !ok {
			continue // The header or its separator.
		}
		rows = append(rows, documentedVariable{name, cells[1], cells[2], cells[3], cells[4]})
	}
	return rows
}

// code returns the content of a cell that is one code span.
func code(cell string) (string, bool) {
	inner, opened := strings.CutPrefix(cell, "`")
	inner, closed := strings.CutSuffix(inner, "`")
	return inner, opened && closed && !strings.Contains(inner, "`")
}

// parsedSettings parses vars the way startup does and returns every
// resulting setting as JSON, by path.
func parsedSettings(vars map[string]string) (settings map[string]string, read map[string]bool, err error) {
	read = map[string]bool{}
	e, err := env.Parse(func(name string) (string, bool) {
		read[name] = true
		value, ok := vars[name]
		return value, ok
	})
	if err != nil {
		return nil, read, err
	}
	defaults, err := parseEnv(e)
	if err != nil {
		return nil, read, err
	}
	settings = map[string]string{"clientSecret": string(marshalJSON(defaults.oidcClientSecret))}
	flatten("env", sectionTree(e), settings)
	for _, section := range Sections {
		flatten(string(section), sectionTree(defaults.values.section(section)), settings)
	}
	return settings, read, nil
}

func flatten(path string, values tree, into map[string]string) {
	for key, value := range values {
		// Request parameters are one setting, whatever keys they hold.
		if nested, ok := value.(tree); ok && key != "authParams" {
			flatten(path+"."+key, nested, into)
			continue
		}
		into[path+"."+key] = string(marshalJSON(value))
	}
}

// changed lists the settings two parses disagree on. A setting that JSON
// omits while empty counts as an empty string.
func changed(before, after map[string]string) []string {
	all := maps.Clone(before)
	maps.Copy(all, after)
	var paths []string
	for path := range all {
		if orEmpty(before[path]) != orEmpty(after[path]) {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return paths
}

// orEmpty gives every spelling of "nothing set" the same value.
func orEmpty(value string) string {
	switch value {
	case "", "null", "[]", "{}", `""`:
		return `""`
	}
	return value
}

// minimalEnvironment is the least the server starts with while name keeps its
// default. PUBLIC_SERVER_URL's own default is for development only.
func minimalEnvironment(name string) map[string]string {
	vars := map[string]string{"DATABASE_URL": "postgres://localhost/unused"}
	if name == "FUNKBILD_ENV" {
		vars["PUBLIC_SERVER_URL"] = "https://funkbild.example"
	} else {
		vars["FUNKBILD_ENV"] = "development"
	}
	return vars
}

func TestDocumentedVariablesAreTheOnesTheServerReads(t *testing.T) {
	_, read, err := parsedSettings(minimalEnvironment(""))
	if err != nil {
		t.Fatal(err)
	}
	documented := map[string]bool{}
	for _, row := range documentedVariables(t) {
		if documented[row.name] {
			t.Errorf("docs/environment.md lists %s twice", row.name)
		}
		documented[row.name] = true
		if !read[row.name] {
			t.Errorf("docs/environment.md lists %s, which the server does not read", row.name)
		}
	}
	for name := range read {
		if !documented[name] {
			t.Errorf("docs/environment.md does not list %s", name)
		}
	}
}

// Setting a variable to its documented default must change nothing, and a
// default documented as empty or none must be empty.
func TestDocumentedDefaultsMatchTheParser(t *testing.T) {
	probeFile := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(probeFile, []byte("probe"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A valid value for each kind of variable that has no default.
	probes := map[string]string{
		"string":                       "probe",
		"path":                         probeFile,
		"URL":                          "https://probe.example/path",
		"integer":                      "1234567",
		"`http://` or `https://` URL":  "https://probe.example/path",
		"comma-separated IPs or CIDRs": "192.0.2.0/24",
		"string, at least 32 chars":    strings.Repeat("probe", 8),
	}

	for _, row := range documentedVariables(t) {
		t.Run(row.name, func(t *testing.T) {
			vars := minimalEnvironment(row.name)
			if row.required == "Yes" {
				delete(vars, row.name)
				if _, _, err := parsedSettings(vars); err == nil || !strings.Contains(err.Error(), row.name+" is required") {
					t.Errorf("documented as required, but parsing without it gives %v", err)
				}
				return
			}
			before, _, err := parsedSettings(vars)
			if err != nil {
				t.Fatalf("documented as optional: %v", err)
			}

			switch row.name {
			case "FUNKBILD_TRANSCODE_TIERS":
				// Documented by height, not as the JSON the variable takes.
				var heights []string
				for _, tier := range builtinValues().Transcoding.Tiers {
					heights = append(heights, fmt.Sprintf("%dp", tier.Height))
				}
				if got := strings.Join(heights, ", "); row.fallback != got {
					t.Errorf("documented default %s, built-in tiers are %s", row.fallback, got)
				}
				return
			case "TRUSTED_ORIGINS":
				// The server adds its own origin, so the parsed list is never
				// empty.
				if before["env.TrustedOrigins"] != `["http://localhost:2552"]` {
					t.Errorf("trusted origins without the variable: %s", before["env.TrustedOrigins"])
				}
				return
			case "LOG_FORMAT":
				if before["env.LogJSON"] != "false" {
					t.Error("logs are JSON without the variable")
				}
				return
			}

			value, literal := code(row.fallback)
			if !literal {
				if row.fallback != "empty" && row.fallback != "none" {
					t.Fatalf("the default %q is neither a code span, empty nor none", row.fallback)
				}
				probe, ok := probes[row.kind]
				if !ok {
					t.Fatalf("no value to probe a %q variable with", row.kind)
				}
				value = probe
			}
			vars[row.name] = value
			after, _, err := parsedSettings(vars)
			if err != nil {
				t.Fatalf("the server refuses %q: %v", value, err)
			}
			paths := changed(before, after)
			if literal && len(paths) > 0 {
				t.Errorf("documented default %s, but the server uses %s for %s", value, before[paths[0]], paths[0])
			}
			if !literal && len(paths) == 0 {
				t.Errorf("setting it to %q changes nothing", value)
			}
			if !literal {
				for _, path := range paths {
					if orEmpty(before[path]) != `""` {
						t.Errorf("documented default is %s, but the server uses %s for %s", row.fallback, before[path], path)
					}
				}
			}
		})
	}
}

var documentedRange = regexp.MustCompile(`^integer, (\d+) to (\d+)$`)

func TestDocumentedRangesMatchTheParser(t *testing.T) {
	checked := 0
	for _, row := range documentedVariables(t) {
		bounds := documentedRange.FindStringSubmatch(row.kind)
		if bounds == nil {
			continue
		}
		checked++
		low, _ := strconv.Atoi(bounds[1])
		high, _ := strconv.Atoi(bounds[2])
		for value, valid := range map[int]bool{low - 1: false, low: true, high: true, high + 1: false} {
			vars := minimalEnvironment(row.name)
			vars[row.name] = strconv.Itoa(value)
			if _, _, err := parsedSettings(vars); (err == nil) != valid {
				t.Errorf("%s is documented as %s, but parsing %d gives %v", row.name, row.kind, value, err)
			}
		}
	}
	if checked == 0 {
		t.Error("docs/environment.md documents no integer range")
	}
}

// The server lock holds a connection outside the pool, so an operator has to
// budget one more than the pool's size.
func TestDocumentedConnectionBudget(t *testing.T) {
	e, err := env.Parse(func(name string) (string, bool) {
		value, ok := minimalEnvironment("")[name]
		return value, ok
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range documentedVariables(t) {
		if row.name == "FUNKBILD_DB_POOL_MAX" && !strings.Contains(row.purpose, strconv.Itoa(e.DBPoolMax+1)) {
			t.Errorf("the budget for a pool of %d is not %d: %s", e.DBPoolMax, e.DBPoolMax+1, row.purpose)
		}
	}
}
