package server_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// TestGameRoutesAreReserved walks both route tables. A fixed segment where the
// slug of a game goes makes the game with that slug unreachable, so each one
// must be in games.reservedSlugs.
func TestGameRoutesAreReserved(t *testing.T) {
	var api []string
	for _, route := range startTestApp(t, testutil.DatabaseURL(t)).app.Router.Routes() {
		api = append(api, route.Path)
	}
	checkGameSegments(t, "API", api, "{slug}", "search")

	_, file, _, _ := runtime.Caller(0)
	source, err := os.ReadFile(filepath.Join(filepath.Dir(file), "../../../web/src/router.tsx"))
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("no web app sources here")
	}
	testutil.NoError(t, err)
	checkGameSegments(t, "web app", webRoutes(string(source)), ":gameId", ":gameId")
}

// checkGameSegments fails for fixed segments below /games that no slug is kept
// from taking, and when the paths lack one of the known segments, because then
// this test no longer reads the route table right.
func checkGameSegments(t *testing.T, table string, paths []string, known ...string) {
	t.Helper()
	var segments []string
	for _, path := range paths {
		if rest, ok := strings.CutPrefix(path, "/games/"); ok {
			segment, _, _ := strings.Cut(rest, "/")
			segments = append(segments, segment)
		}
	}
	for _, segment := range known {
		if !slices.Contains(segments, segment) {
			t.Errorf("the %s has no /games/%s, only %v", table, segment, segments)
		}
	}
	for _, segment := range segments {
		if segment != "" && !strings.ContainsAny(segment[:1], "{:*") && !games.IsReservedSlug(segment) {
			t.Errorf("the %s routes /games/%s, but a game can still get the slug %q", table, segment, segment)
		}
	}
}

var routeToken = regexp.MustCompile(`[{}]|\bpath: "([^"]*)"`)

// webRoutes reads the full paths out of the web app's route table, where a
// nested object's path continues that of the object around it.
func webRoutes(source string) []string {
	var paths []string
	open := []string{""}
	for _, token := range routeToken.FindAllStringSubmatch(source, -1) {
		switch token[0] {
		case "{":
			open = append(open, "")
		case "}":
			open = open[:len(open)-1]
		default:
			open[len(open)-1] = strings.TrimSuffix(token[1], "/")
			paths = append(paths, strings.Join(open, ""))
		}
	}
	return paths
}

func TestWebRoutes(t *testing.T) {
	got := webRoutes(`[{ path: "/games", preload: ({ params }) => { x(params) }, children: [
		{ path: "/" }, { path: "/:gameId", children: [{ path: "/clips/:clipId" }] }, { path: "/new" },
	] }, { path: "/games/old" }]`)
	want := []string{"/games", "/games", "/games/:gameId", "/games/:gameId/clips/:clipId", "/games/new", "/games/old"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
