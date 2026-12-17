package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/storage"
	"github.com/zekurio/alloy/server/migrations"
)

const (
	seedPRNG      = int64(0x5eeda110)
	seedBaseDay   = 180
	clipCount     = 5000
	userCount     = 200
	gameCount     = 60
	tagCount      = 40
	viewCount     = 50000
	sessionCount  = 20
	thumbnailHash = "LEHV6nWB2yk8pyo0adR*.7kCMdnj"
)

// seedBaseTime is fixed, not time.Now(): the same PRNG and the same base make
// two seeds produce byte-identical rows.
var seedBaseTime = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

type seedData struct {
	ClipIDs     []string `json:"clip_ids"`
	ViewClipIDs []string `json:"view_clip_ids"`
	Usernames   []string `json:"usernames"`
	GameSlugs   []string `json:"game_slugs"`
	Tags        []string `json:"tags"`
	SearchTerms []string `json:"search_terms"`
	// The showcase clips carry production-shaped media; see showcase.go.
	ShowcaseClipIDs    []string `json:"showcase_clip_ids"`
	ShowcaseGameSlug   string   `json:"showcase_game_slug"`
	ShowcaseRenditions []string `json:"showcase_renditions"`
}

type sessionsData struct {
	Tokens []string `json:"tokens"`
	Users  []string `json:"users"`
}

func runSeed(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("seed", flag.ContinueOnError)
	databaseURL := fl.String("database-url", "", "admin database URL")
	name := fl.String("name", "alloy_bench_seed", "template database name")
	storage := fl.String("storage", "", "storage root")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *databaseURL == "" || *storage == "" {
		return errors.New("seed needs --database-url and --storage")
	}
	storageRoot, err := filepath.Abs(*storage)
	if err != nil {
		return err
	}

	if err := createTemplateDatabase(ctx, *databaseURL, *name); err != nil {
		return err
	}
	conn, err := connectDatabase(ctx, *databaseURL, *name)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())

	if _, err := db.Migrate(ctx, conn, migrations.FS); err != nil {
		return err
	}
	media, err := buildMediaFiles(storageRoot)
	if err != nil {
		return err
	}
	defer os.RemoveAll(filepath.Join(storageRoot, ".media-build"))
	showcase, err := buildShowcase(ctx, filepath.Join(storageRoot, ".media-build"))
	if err != nil {
		return err
	}
	var seed benchmarkSeed
	if err := seed.generate(storageRoot, media, showcase); err != nil {
		return err
	}
	counts, err := seed.insert(ctx, conn)
	if err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(storageRoot, "seed.json"), seed.data); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(storageRoot, "sessions.json"), seed.sessions); err != nil {
		return err
	}
	bytes, files, err := storageUsage(storageRoot)
	if err != nil {
		return err
	}

	fmt.Printf("seeded database %s\n", *name)
	for _, line := range counts {
		fmt.Println(line)
	}
	fmt.Printf("media: %d files, %d bytes under %s\n", files, bytes, storageRoot)
	return nil
}

func createTemplateDatabase(ctx context.Context, adminURL, name string) error {
	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		return fmt.Errorf("connect admin database: %w", err)
	}
	defer conn.Close(context.Background())

	quoted := pgx.Identifier{name}.Sanitize()
	if _, err := conn.Exec(ctx, "drop database if exists "+quoted+" with (force)"); err != nil {
		return fmt.Errorf("drop database %s: %w", name, err)
	}
	if _, err := conn.Exec(ctx, "create database "+quoted); err != nil {
		return fmt.Errorf("create database %s: %w", name, err)
	}
	return nil
}

func connectDatabase(ctx context.Context, adminURL, name string) (*pgx.Conn, error) {
	config, err := pgx.ParseConfig(adminURL)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	config.Database = name
	config.RuntimeParams["timezone"] = "UTC"
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("connect database %s: %w", name, err)
	}
	return conn, nil
}

type mediaFiles struct {
	videoPath string
	jpegPath  string
	jpegSize  int64
	videoSize int64
	variants  map[int]string
}

func buildMediaFiles(storageRoot string) (*mediaFiles, error) {
	work := filepath.Join(storageRoot, ".media-build")
	if err := os.RemoveAll(work); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		return nil, err
	}

	video := filepath.Join(work, "clip.mp4")
	jpeg := filepath.Join(work, "thumb.jpg")
	if err := runFFmpeg(work,
		"-f", "lavfi", "-i", "testsrc=duration=2:size=320x180:rate=30",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "64k", "-shortest", "-movflags", "+faststart",
		video,
	); err != nil {
		return nil, err
	}
	if err := runFFmpeg(work,
		"-f", "lavfi", "-i", "testsrc=size=640x360:rate=1",
		"-frames:v", "1", "-q:v", "3", jpeg,
	); err != nil {
		return nil, err
	}

	files := &mediaFiles{videoPath: video, jpegPath: jpeg, variants: map[int]string{}}
	var err error
	if files.videoSize, err = fileSize(video); err != nil {
		return nil, err
	}
	if files.jpegSize, err = fileSize(jpeg); err != nil {
		return nil, err
	}
	for _, width := range []int{320, 640, 1280} {
		out := filepath.Join(work, fmt.Sprintf("thumb.w%d.webp", width))
		scale := fmt.Sprintf("%d:-2", width)
		if err := runFFmpeg(work,
			"-i", jpeg, "-vf", "scale="+scale, "-frames:v", "1",
			"-c:v", "libwebp", "-quality", "75", out,
		); err != nil {
			// The thumbnail route falls back to the JPEG, so a codec-less
			// ffmpeg only costs bandwidth; keep seeding.
			fmt.Fprintf(os.Stderr, "bench: webp variant %d unavailable (%v); using JPEG bytes\n", width, err)
			if err := copyFile(jpeg, out); err != nil {
				return nil, err
			}
		}
		files.variants[width] = out
	}
	return files, nil
}

func runFFmpeg(dir string, args ...string) error {
	cmd := exec.Command("ffmpeg", append([]string{"-y", "-hide_banner", "-loglevel", "error"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("ffmpeg not found; run this inside `nix develop`")
		}
		return fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func fileSize(path string) (int64, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func linkOrCopy(src, root, key string) error {
	dst := filepath.Join(root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	_ = os.Remove(dst)
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	return copyFile(src, dst)
}

type seedTable struct {
	name    string
	columns []string
	rows    [][]any
}

type benchmarkSeed struct {
	data     seedData
	sessions sessionsData
	tables   []seedTable
}

func (s *benchmarkSeed) addTable(name, columns string, rows [][]any) {
	s.tables = append(s.tables, seedTable{name, strings.Fields(columns), rows})
}

type seedGame struct{ id, name string }

func (s *benchmarkSeed) generate(storageRoot string, media *mediaFiles, showcase *showcaseMedia) error {
	r := rand.New(rand.NewSource(seedPRNG))
	userIDs := make([]string, userCount)
	userRows := make([][]any, userCount)
	for i := range userIDs {
		userIDs[i] = randomUUID(r)
		name := fmt.Sprintf("bench_user_%03d", i)
		s.data.Usernames = append(s.data.Usernames, name)
		var displayName any
		if i%4 == 0 {
			displayName = fmt.Sprintf("Bench Player %03d", i)
		}
		created := seedBaseTime.Add(-time.Duration(i%90) * 24 * time.Hour)
		userRows[i] = []any{userIDs[i], name, displayName, "active", created, created}
	}
	s.addTable("user", "id username display_name status created_at updated_at", userRows)

	games := make([]seedGame, gameCount)
	gameRows := make([][]any, gameCount)
	for i := range games {
		game := &games[i]
		game.id, game.name = randomUUID(r), fmt.Sprintf("Bench Game %02d", i)
		slug := fmt.Sprintf("bench-game-%02d", i)
		s.data.GameSlugs = append(s.data.GameSlugs, slug)
		created := seedBaseTime.Add(-time.Duration(i%90) * 24 * time.Hour)
		gameRows[i] = []any{
			game.id, int32(900000 + i), "steamgriddb", game.name, slug,
			created, created, time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC), int32(0),
		}
	}
	s.addTable("game", `id steamgriddb_id source name slug created_at updated_at
			refresh_after refresh_failures`, gameRows)

	if err := s.addClips(r, userIDs, games, storageRoot, media, showcase); err != nil {
		return err
	}

	blockRows := make([][]any, 20)
	for i := range blockRows {
		blockRows[i] = []any{randomUUID(r), userIDs[10+i], userIDs[100+i], seedBaseTime}
	}
	s.addTable("block", "id blocker_id blocked_id created_at", blockRows)

	sessionRows := make([][]any, sessionCount)
	for i := range sessionCount {
		token := fmt.Sprintf("bench-session-token-%03d-0123456789abcdef", i)
		s.sessions.Tokens = append(s.sessions.Tokens, token)
		s.sessions.Users = append(s.sessions.Users, s.data.Usernames[i])
		sessionRows[i] = []any{
			randomUUID(r), auth.HashToken(token), userIDs[i], seedBaseTime.AddDate(50, 0, 0),
			"127.0.0.1", "alloy-bench", seedBaseTime, seedBaseTime, seedBaseTime,
		}
	}
	s.addTable("auth_session", `id token_hash user_id expires_at ip_address user_agent
			created_at updated_at last_seen_at`, sessionRows)

	// The seeded admin gets a (never-used) passkey row, so the instance has
	// an active admin with a sign-in method, as a real one does.
	passkeyRows := [][]any{{
		randomUUID(r), userIDs[0], "bench-admin-credential",
		"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", 0, "Bench admin passkey",
		"multiDevice", true, "internal", nil, seedBaseTime, seedBaseTime,
	}}
	s.addTable("user_passkey", `id user_id credential_id public_key counter name device_type
			backed_up transports aaguid created_at updated_at`, passkeyRows)
	s.addTable("instance_setting", "key value updated_at", [][]any{{"setup", `{"setupComplete":true}`, seedBaseTime}})
	s.data.SearchTerms = []string{"bench", "clip", "game", "user"}
	return nil
}

// Keep clip metadata, related rows and the files they reference in step.
func (s *benchmarkSeed) addClips(r *rand.Rand, userIDs []string, games []seedGame, storageRoot string, media *mediaFiles, showcase *showcaseMedia) error {
	clipsRoot := filepath.Join(storageRoot, "clips")
	thumbsRoot := filepath.Join(storageRoot, "thumbnails")
	assetsRoot := filepath.Join(storageRoot, "assets")
	for _, dir := range []string{clipsRoot, thumbsRoot, assetsRoot} {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	for i := range tagCount {
		s.data.Tags = append(s.data.Tags, fmt.Sprintf("bench_tag_%02d", i))
	}

	clipRows := make([][]any, clipCount)
	var renditionRows, tagRows [][]any
	var historyClips []string
	var mentionAuthors []int
	for i := range clipCount {
		id, author := randomUUID(r), i%userCount
		game := games[i%gameCount]
		kind, status, privacy := "video", "ready", "public"
		switch {
		case i >= 4900:
			status = "failed"
		case i >= 4800:
			status = "pending"
		case i >= 4700:
			privacy = "private"
		case i >= 4500:
			privacy = "unlisted"
		case i >= 4200:
			kind = "image"
		}
		public := privacy == "public" && status == "ready"
		title := fmt.Sprintf("Bench Clip %04d %s", i, []string{"ace", "clutch", "defense", "escape", "finish"}[i%5])
		var description any
		if i%7 == 0 {
			description = fmt.Sprintf("Seeded benchmark description for clip %04d.", i)
		}

		var sourceKey, thumbKey string
		var sourceType, sourceSize, sourceVideo, sourceAudio, sourceCodecs any
		var duration, sourceFPS, width, height, thumbHash, failure any
		var publishedAt *time.Time
		createdAt := seedBaseTime.Add(-time.Duration(1+r.Intn(48)) * time.Hour)
		updatedAt := createdAt
		views := 0
		if status == "ready" {
			publishedAt = new(seedBaseTime.Add(-time.Duration(r.Intn(seedBaseDay*24*60)) * time.Minute))
			createdAt = publishedAt.Add(-time.Duration(1+r.Intn(48)) * time.Hour)
			updatedAt = publishedAt.Add(time.Duration(r.Intn(8)) * time.Hour)
			views = r.Intn(25000)
			dir, stamp := storage.ClipAssetDir(id), clipStamp(id)
			thumbKey, thumbHash = dir+"/thumb-"+stamp+".jpg", thumbnailHash
			sourceKey = dir + "/source-" + stamp
			source := media.jpegPath
			if kind == "video" {
				source = media.videoPath
				sourceType, sourceSize = "video/mp4", media.videoSize
				sourceVideo, sourceAudio, sourceCodecs = "h264", "aac", "avc1.640028,mp4a.40.2"
				duration, sourceFPS, width, height = 2000, 30, 320, 180
				for _, tier := range []struct {
					name          string
					width, height int
				}{{"1080p", 1920, 1080}, {"720p", 1280, 720}} {
					key := dir + "/rendition-" + tier.name + "-" + stamp + ".mp4"
					if err := linkOrCopy(source, clipsRoot, key); err != nil {
						return err
					}
					renditionRows = append(renditionRows, []any{
						randomUUID(r), id, tier.name, tier.name == "1080p", tier.height, tier.width, 30,
						key, sourceCodecs, media.videoSize, *publishedAt,
					})
				}
			} else {
				sourceType, sourceSize, width, height = "image/jpeg", media.jpegSize, 640, 360
			}
			if err := linkOrCopy(source, clipsRoot, sourceKey); err != nil {
				return err
			}
			if err := linkOrCopy(media.jpegPath, thumbsRoot, thumbKey); err != nil {
				return err
			}
			for width, path := range media.variants {
				if err := linkOrCopy(path, thumbsRoot, fmt.Sprintf("%s.w%d.webp", thumbKey, width)); err != nil {
					return err
				}
			}
		} else if status == "failed" {
			failure = "seeded failure"
		}
		clipRows[i] = []any{
			id, kind, userIDs[author], title, description, game.name, game.id,
			privacy, db.NullIfEmpty(sourceKey), sourceType, sourceVideo, sourceAudio, sourceCodecs,
			sourceSize, duration, sourceFPS, duration, width, height,
			db.NullIfEmpty(thumbKey), thumbHash, views, status, publishedAt, createdAt, updatedAt,
			1, failure,
		}

		count := r.Intn(3)
		var selected []string
		if public {
			s.data.ViewClipIDs = append(s.data.ViewClipIDs, id)
			count = 1 + r.Intn(5)
			if kind == "video" {
				// Give every benchmark tag at least one publicly visible clip.
				if n := len(s.data.ClipIDs); n < len(s.data.Tags) {
					selected = append(selected, s.data.Tags[n])
				}
				s.data.ClipIDs = append(s.data.ClipIDs, id)
				if author != 0 && len(historyClips) < 300 {
					historyClips = append(historyClips, id)
				}
				if len(mentionAuthors) < 40 {
					mentionAuthors = append(mentionAuthors, author)
				}
			}
		}
		for len(selected) < count {
			if tag := s.data.Tags[r.Intn(tagCount)]; !slices.Contains(selected, tag) {
				selected = append(selected, tag)
			}
		}
		for _, tag := range selected {
			tagRows = append(tagRows, []any{id, tag})
		}
	}

	showcaseClips, showcaseRenditions, err := s.showcaseRows(func() string { return randomUUID(r) }, userIDs[1], games[0], clipsRoot, thumbsRoot, showcase)
	if err != nil {
		return err
	}
	clipRows = append(clipRows, showcaseClips...)
	renditionRows = append(renditionRows, showcaseRenditions...)

	mentionRows := make([][]any, len(mentionAuthors))
	for i, author := range mentionAuthors {
		mentioned := (author + 1 + r.Intn(userCount-1)) % userCount
		mentionRows[i] = []any{s.data.ClipIDs[i], userIDs[mentioned]}
	}

	viewRows := make([][]any, viewCount)
	for i := range viewCount {
		var clipID, viewerKey string
		var userID any
		if i < len(historyClips) {
			clipID = historyClips[i]
			viewerKey = "user:" + userIDs[0]
			userID = userIDs[0]
		} else {
			clipID = s.data.ViewClipIDs[i%len(s.data.ViewClipIDs)]
			viewerKey = "anon:" + randomUUID(r)
		}
		created := seedBaseTime.Add(-time.Duration(r.Intn(seedBaseDay*24*60)) * time.Minute)
		viewRows[i] = []any{clipID, viewerKey, userID, created}
	}
	s.addTable("clip", `id media_kind author_id title description game game_id
			privacy source_key source_content_type source_video_codec source_audio_codec
			source_codecs source_size_bytes source_duration_ms source_fps duration_ms
			width height thumb_key thumb_blur_hash view_count status published_at
			created_at updated_at encode_generation failure_reason`, clipRows)
	s.addTable("clip_rendition", `id clip_id name is_og height width fps storage_key
			codecs size_bytes created_at`, renditionRows)
	s.addTable("clip_tag", "clip_id tag", tagRows)
	s.addTable("clip_mention", "clip_id mentioned_user_id", mentionRows)
	s.addTable("clip_view", "clip_id viewer_key user_id created_at", viewRows)
	return nil
}

func (s *benchmarkSeed) insert(ctx context.Context, conn *pgx.Conn) ([]string, error) {
	err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		for _, t := range s.tables {
			_, err := tx.CopyFrom(ctx, pgx.Identifier{t.name}, t.columns, pgx.CopyFromRows(t.rows))
			if err != nil {
				return fmt.Errorf("seed %s: %w", t.name, err)
			}
		}
		// The groups come from the migration with generated ids, so membership
		// is joined on the slug: the first user is the instance's admin (the
		// server refuses to start without one who can sign in) and everyone
		// else is in the default group, as after a real sign-up.
		_, err := tx.Exec(ctx,
			`insert into user_group (user_id, group_id)
			 select u.id, g.id from "user" u
			 join permission_group g
			   on case when u.username = $1 then g.slug = 'admin' else g.is_default end`,
			s.data.Usernames[0],
		)
		if err != nil {
			return fmt.Errorf("seed user_group: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// The first run may clone the database before autovacuum has collected
	// any statistics. Collect them once so every clone starts with the same estimates.
	if _, err := conn.Exec(ctx, "analyze"); err != nil {
		return nil, fmt.Errorf("analyze seed: %w", err)
	}
	var counts []string
	for _, t := range s.tables {
		var n int64
		query := "select count(*) from " + pgx.Identifier{t.name}.Sanitize()
		if err := conn.QueryRow(ctx, query).Scan(&n); err != nil {
			return nil, fmt.Errorf("count %s: %w", t.name, err)
		}
		counts = append(counts, fmt.Sprintf("  %-16s %d", t.name, n))
	}
	return counts, nil
}

func storageUsage(root string) (bytes, files int64, err error) {
	seen := map[[2]uint64]bool{}
	for _, name := range []string{"clips", "thumbnails", "assets"} {
		base := filepath.Join(root, name)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			files++
			// Seeded objects are hard links to a handful of inodes. Count each
			// inode once so the summary reflects disk use, not apparent size.
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				key := [2]uint64{uint64(st.Dev), st.Ino}
				if seen[key] {
					return nil
				}
				seen[key] = true
			}
			bytes += info.Size()
			return nil
		})
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, 0, err
		}
	}
	return bytes, files, nil
}
