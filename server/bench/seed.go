package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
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

type seedMeta struct {
	ClipIDs     []string `json:"clip_ids"`
	ViewClipIDs []string `json:"view_clip_ids"`
	Usernames   []string `json:"usernames"`
	GameSlugs   []string `json:"game_slugs"`
	Tags        []string `json:"tags"`
	SearchTerms []string `json:"search_terms"`
}

type sessionsMeta struct {
	Tokens []string `json:"tokens"`
	Users  []string `json:"users"`
}

type userRec struct {
	ID       string
	Username string
}

type gameRec struct {
	ID   string
	Name string
	Slug string
}

type clipRec struct {
	ID          string
	MediaKind   string
	Status      string
	Privacy     string
	Author      int
	Game        int
	SourceKey   string
	ThumbKey    string
	PublishedAt time.Time
	Ready       bool
	Public      bool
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
	meta, sessions, counts, err := insertSeedData(ctx, conn, storageRoot, media)
	if err != nil {
		return err
	}
	if err := writeSeedMetadata(storageRoot, meta, sessions); err != nil {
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

func linkOrCopy(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	_ = os.Remove(dst)
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	return copyFile(src, dst)
}

func insertSeedData(ctx context.Context, conn *pgx.Conn, storageRoot string, media *mediaFiles) (seedMeta, sessionsMeta, []string, error) {
	r := rand.New(rand.NewSource(seedPRNG))
	var meta seedMeta
	var sessions sessionsMeta

	clipsRoot := filepath.Join(storageRoot, "clips")
	thumbsRoot := filepath.Join(storageRoot, "thumbnails")
	assetsRoot := filepath.Join(storageRoot, "assets")
	for _, dir := range []string{clipsRoot, thumbsRoot, assetsRoot} {
		if err := os.RemoveAll(dir); err != nil {
			return meta, sessions, nil, err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return meta, sessions, nil, err
		}
	}

	users := make([]userRec, userCount)
	for i := range users {
		users[i] = userRec{ID: randomUUID(r), Username: fmt.Sprintf("bench_user_%03d", i)}
	}
	games := make([]gameRec, gameCount)
	for i := range games {
		games[i] = gameRec{
			ID:   randomUUID(r),
			Name: fmt.Sprintf("Bench Game %02d", i),
			Slug: fmt.Sprintf("bench-game-%02d", i),
		}
	}
	tags := make([]string, tagCount)
	for i := range tags {
		tags[i] = fmt.Sprintf("bench_tag_%02d", i)
	}

	clipRows := make([][]any, 0, clipCount)
	clips := make([]clipRec, 0, clipCount)
	var renditionRows [][]any
	var tagRows [][]any
	var mentionRows [][]any
	var publicReady []string
	var publicReadyVideo []string
	var historyClips []string
	usedTags := map[string]bool{}
	publicVideoIndex := 0

	for i := 0; i < clipCount; i++ {
		forcedTag := ""
		id := randomUUID(r)
		rec := clipRec{
			ID:     id,
			Author: i % userCount,
			Game:   i % gameCount,
		}
		switch {
		case i < 4200:
			rec.MediaKind, rec.Status, rec.Privacy = "video", "ready", "public"
		case i < 4500:
			rec.MediaKind, rec.Status, rec.Privacy = "image", "ready", "public"
		case i < 4700:
			rec.MediaKind, rec.Status, rec.Privacy = "video", "ready", "unlisted"
		case i < 4800:
			rec.MediaKind, rec.Status, rec.Privacy = "video", "ready", "private"
		case i < 4900:
			rec.MediaKind, rec.Status, rec.Privacy = "video", "pending", "public"
		default:
			rec.MediaKind, rec.Status, rec.Privacy = "video", "failed", "public"
		}
		rec.Ready = rec.Status == "ready"
		rec.Public = rec.Privacy == "public" && rec.Status == "ready"

		title := fmt.Sprintf("Bench Clip %04d %s", i, []string{"ace", "clutch", "defense", "escape", "finish"}[i%5])
		var description any
		if i%7 == 0 {
			description = fmt.Sprintf("Seeded benchmark description for clip %04d.", i)
		}
		game := games[rec.Game]

		var sourceKey, thumbKey, sourceType any
		var sourceVideo, sourceAudio, sourceCodecs, failure any
		var sourceSize any
		var sourceDuration, sourceFPS, duration, width, height any
		var thumbHash any
		var publishedAt any
		createdAt := seedBaseTime.Add(-time.Duration(1+r.Intn(48)) * time.Hour)
		updatedAt := createdAt
		viewCount := 0
		if rec.Ready {
			rec.PublishedAt = seedBaseTime.Add(-time.Duration(r.Intn(seedBaseDay*24*60)) * time.Minute)
			publishedAt = rec.PublishedAt
			createdAt = rec.PublishedAt.Add(-time.Duration(1+r.Intn(48)) * time.Hour)
			updatedAt = rec.PublishedAt.Add(time.Duration(r.Intn(8)) * time.Hour)
			thumbKey = storage.ClipAssetDir(rec.ID) + "/thumb-" + clipStamp(rec.ID) + ".jpg"
			rec.ThumbKey = thumbKey.(string)
			thumbHash = thumbnailHash
			viewCount = r.Intn(25000)
			if rec.MediaKind == "video" {
				rec.SourceKey = storage.ClipAssetDir(rec.ID) + "/source-" + clipStamp(rec.ID)
				sourceKey = rec.SourceKey
				sourceType = "video/mp4"
				sourceVideo = "h264"
				sourceAudio = "aac"
				sourceCodecs = "avc1.640028,mp4a.40.2"
				sourceSize = media.videoSize
				sourceDuration = 2000
				sourceFPS = 30
				duration = 2000
				width = 320
				height = 180
			} else {
				rec.SourceKey = storage.ClipAssetDir(rec.ID) + "/source-" + clipStamp(rec.ID)
				sourceKey = rec.SourceKey
				sourceType = "image/jpeg"
				sourceSize = media.jpegSize
				width = 640
				height = 360
			}
		} else if rec.Status == "failed" {
			failure = "seeded failure"
		}

		clipRows = append(clipRows, []any{
			id, rec.MediaKind, users[rec.Author].ID, title, description, game.Name, game.ID,
			rec.Privacy, sourceKey, sourceType, sourceVideo, sourceAudio, sourceCodecs,
			sourceSize, sourceDuration, sourceFPS, duration, width, height,
			thumbKey, thumbHash, viewCount, rec.Status, publishedAt, createdAt, updatedAt,
			1, failure,
		})
		clips = append(clips, rec)

		if rec.MediaKind == "video" && rec.Ready {
			dir := storage.ClipAssetDir(rec.ID)
			stamp := clipStamp(rec.ID)
			for _, tier := range []struct {
				name   string
				og     bool
				width  int
				height int
				key    string
			}{
				{"1080p", true, 1920, 1080, dir + "/rendition-1080p-" + stamp + ".mp4"},
				{"720p", false, 1280, 720, dir + "/rendition-720p-" + stamp + ".mp4"},
			} {
				if err := linkOrCopy(media.videoPath, filepath.Join(clipsRoot, filepath.FromSlash(tier.key))); err != nil {
					return meta, sessions, nil, err
				}
				renditionRows = append(renditionRows, []any{
					randomUUID(r), rec.ID, tier.name, tier.og, tier.height, tier.width, 30,
					tier.key, "avc1.640028,mp4a.40.2", media.videoSize, rec.PublishedAt,
				})
			}
			if rec.Public {
				publicReadyVideo = append(publicReadyVideo, rec.ID)
				if rec.Author != 0 && len(historyClips) < 300 {
					historyClips = append(historyClips, rec.ID)
				}
				if publicVideoIndex < tagCount {
					// Guarantee every tag has at least one public clip so the
					// tag_clips scenario always verifies.
					forcedTag = tags[publicVideoIndex]
					usedTags[forcedTag] = true
				}
				publicVideoIndex++
			}
		}
		if rec.Ready {
			if err := linkOrCopy(media.jpegPath, filepath.Join(thumbsRoot, filepath.FromSlash(rec.ThumbKey))); err != nil {
				return meta, sessions, nil, err
			}
			for width, path := range media.variants {
				key := rec.ThumbKey + fmt.Sprintf(".w%d.webp", width)
				if err := linkOrCopy(path, filepath.Join(thumbsRoot, filepath.FromSlash(key))); err != nil {
					return meta, sessions, nil, err
				}
			}
			if rec.MediaKind == "video" {
				if err := linkOrCopy(media.videoPath, filepath.Join(clipsRoot, filepath.FromSlash(rec.SourceKey))); err != nil {
					return meta, sessions, nil, err
				}
			} else {
				if err := linkOrCopy(media.jpegPath, filepath.Join(clipsRoot, filepath.FromSlash(rec.SourceKey))); err != nil {
					return meta, sessions, nil, err
				}
			}
		}
		if rec.Public {
			publicReady = append(publicReady, rec.ID)
		}

		// Every clip gets 0-5 tags; public clips at least one.
		count := r.Intn(3)
		if rec.Public {
			count = 1 + r.Intn(5)
		}
		selected := map[string]bool{}
		if forcedTag != "" {
			selected[forcedTag] = true
		}
		for len(selected) < count {
			tag := tags[r.Intn(tagCount)]
			if selected[tag] {
				continue
			}
			selected[tag] = true
			tagRows = append(tagRows, []any{rec.ID, tag})
			usedTags[tag] = true
		}
	}

	// Duplicate keys in tagRows are possible because the forced tag above may
	// also be chosen randomly; dedupe before copying.
	tagRows = dedupeTagRows(tagRows)

	for i := 0; i < 40 && i < len(publicReadyVideo); i++ {
		clipID := publicReadyVideo[i]
		clip := clips[indexByID(clips, clipID)]
		mentioned := (clip.Author + 1 + r.Intn(userCount-1)) % userCount
		if mentioned == clip.Author {
			mentioned = (mentioned + 1) % userCount
		}
		mentionRows = append(mentionRows, []any{clipID, users[mentioned].ID})
	}

	viewRows := make([][]any, 0, viewCount)
	for i := 0; i < viewCount; i++ {
		var clipID string
		var viewerKey string
		var userID any
		if i < len(historyClips) {
			clipID = historyClips[i]
			viewerKey = "user:" + users[0].ID
			userID = users[0].ID
		} else {
			clipID = publicReady[i%len(publicReady)]
			viewerKey = "anon:" + randomUUID(r)
		}
		created := seedBaseTime.Add(-time.Duration(r.Intn(seedBaseDay*24*60)) * time.Minute)
		viewRows = append(viewRows, []any{clipID, viewerKey, userID, created})
	}

	blockRows := make([][]any, 0, 20)
	for i := 0; i < 20; i++ {
		blocker := (10 + i) % userCount
		blocked := (100 + i) % userCount
		if blocker == blocked {
			blocked = (blocked + 1) % userCount
		}
		blockRows = append(blockRows, []any{randomUUID(r), users[blocker].ID, users[blocked].ID, seedBaseTime})
	}

	sessionRows := make([][]any, 0, sessionCount)
	for i := 0; i < sessionCount; i++ {
		token := fmt.Sprintf("bench-session-token-%03d-0123456789abcdef", i)
		sessions.Tokens = append(sessions.Tokens, token)
		sessions.Users = append(sessions.Users, users[i].Username)
		sessionRows = append(sessionRows, []any{
			randomUUID(r), auth.HashToken(token), users[i].ID, seedBaseTime.AddDate(50, 0, 0),
			"127.0.0.1", "alloy-bench", seedBaseTime, seedBaseTime, seedBaseTime,
		})
	}

	// The seeded admin gets a (never-used) passkey row, so the instance has
	// an active admin with a sign-in method, as a real one does.
	passkeyRows := [][]any{{
		randomUUID(r), users[0].ID, "bench-admin-credential",
		"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", 0, "Bench admin passkey",
		"multiDevice", true, "internal", nil, seedBaseTime, seedBaseTime,
	}}

	tx, err := conn.Begin(ctx)
	if err != nil {
		return meta, sessions, nil, err
	}
	defer tx.Rollback(context.Background()) //nolint:errcheck

	userRows := make([][]any, 0, len(users))
	for i, u := range users {
		var displayName any
		if i%4 == 0 {
			displayName = fmt.Sprintf("Bench Player %03d", i)
		}
		role := "user"
		if i == 0 {
			role = "admin"
		}
		created := seedBaseTime.Add(-time.Duration(i%90) * 24 * time.Hour)
		userRows = append(userRows, []any{u.ID, u.Username, displayName, role, "active", created, created})
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"user"}, []string{
		"id", "username", "display_name", "role", "status", "created_at", "updated_at",
	}, pgx.CopyFromRows(userRows)); err != nil {
		return meta, sessions, nil, fmt.Errorf("insert users: %w", err)
	}

	gameRows := make([][]any, 0, len(games))
	for i, g := range games {
		created := seedBaseTime.Add(-time.Duration(i%90) * 24 * time.Hour)
		gameRows = append(gameRows, []any{
			g.ID, int32(900000 + i), "steamgriddb", g.Name, g.Slug,
			created, created, time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC), int32(0),
		})
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"game"}, []string{
		"id", "steamgriddb_id", "source", "name", "slug", "created_at", "updated_at",
		"refresh_after", "refresh_failures",
	}, pgx.CopyFromRows(gameRows)); err != nil {
		return meta, sessions, nil, fmt.Errorf("insert games: %w", err)
	}

	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"clip"}, clipColumns(), pgx.CopyFromRows(clipRows)); err != nil {
		return meta, sessions, nil, fmt.Errorf("insert clips: %w", err)
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"clip_rendition"}, renditionColumns(), pgx.CopyFromRows(renditionRows)); err != nil {
		return meta, sessions, nil, fmt.Errorf("insert renditions: %w", err)
	}
	if len(tagRows) > 0 {
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"clip_tag"}, []string{"clip_id", "tag"}, pgx.CopyFromRows(tagRows)); err != nil {
			return meta, sessions, nil, fmt.Errorf("insert tags: %w", err)
		}
	}
	if len(mentionRows) > 0 {
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"clip_mention"}, []string{"clip_id", "mentioned_user_id"}, pgx.CopyFromRows(mentionRows)); err != nil {
			return meta, sessions, nil, fmt.Errorf("insert mentions: %w", err)
		}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"clip_view"}, []string{"clip_id", "viewer_key", "user_id", "created_at"}, pgx.CopyFromRows(viewRows)); err != nil {
		return meta, sessions, nil, fmt.Errorf("insert views: %w", err)
	}
	if len(blockRows) > 0 {
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"block"}, []string{"id", "blocker_id", "blocked_id", "created_at"}, pgx.CopyFromRows(blockRows)); err != nil {
			return meta, sessions, nil, fmt.Errorf("insert blocks: %w", err)
		}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"auth_session"}, []string{
		"id", "token_hash", "user_id", "expires_at", "ip_address", "user_agent", "created_at", "updated_at", "last_seen_at",
	}, pgx.CopyFromRows(sessionRows)); err != nil {
		return meta, sessions, nil, fmt.Errorf("insert sessions: %w", err)
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"user_passkey"}, []string{
		"id", "user_id", "credential_id", "public_key", "counter", "name",
		"device_type", "backed_up", "transports", "aaguid", "created_at", "updated_at",
	}, pgx.CopyFromRows(passkeyRows)); err != nil {
		return meta, sessions, nil, fmt.Errorf("insert passkey: %w", err)
	}
	if _, err := tx.Exec(ctx, `insert into instance_setting (key, value, updated_at)
		values ('setup', '{"setupComplete":true}'::jsonb, $1)`, seedBaseTime); err != nil {
		return meta, sessions, nil, fmt.Errorf("insert setup setting: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return meta, sessions, nil, err
	}

	meta.ClipIDs = publicReadyVideo
	meta.ViewClipIDs = publicReady
	for _, u := range users {
		meta.Usernames = append(meta.Usernames, u.Username)
	}
	for _, g := range games {
		meta.GameSlugs = append(meta.GameSlugs, g.Slug)
	}
	for _, tag := range tags {
		if usedTags[tag] {
			meta.Tags = append(meta.Tags, tag)
		}
	}
	meta.SearchTerms = []string{"bench", "clip", "game", "user"}

	counts, err := rowCounts(ctx, conn)
	if err != nil {
		return meta, sessions, nil, err
	}
	return meta, sessions, counts, nil
}

func clipColumns() []string {
	return []string{
		"id", "media_kind", "author_id", "title", "description", "game", "game_id",
		"privacy", "source_key", "source_content_type", "source_video_codec",
		"source_audio_codec", "source_codecs", "source_size_bytes", "source_duration_ms",
		"source_fps", "duration_ms", "width", "height", "thumb_key", "thumb_blur_hash",
		"view_count", "status", "published_at", "created_at", "updated_at",
		"encode_generation", "failure_reason",
	}
}

func renditionColumns() []string {
	return []string{
		"id", "clip_id", "name", "is_og", "height", "width", "fps",
		"storage_key", "codecs", "size_bytes", "created_at",
	}
}

func dedupeTagRows(rows [][]any) [][]any {
	seen := map[string]bool{}
	out := rows[:0]
	for _, row := range rows {
		key := row[0].(string) + "\x00" + row[1].(string)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, row)
	}
	return out
}

func indexByID(clips []clipRec, id string) int {
	for i := range clips {
		if clips[i].ID == id {
			return i
		}
	}
	return 0
}

func writeSeedMetadata(storageRoot string, meta seedMeta, sessions sessionsMeta) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(storageRoot, "seed.json"), append(data, '\n'), 0o644); err != nil {
		return err
	}
	data, err = json.MarshalIndent(sessions, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(storageRoot, "sessions.json"), append(data, '\n'), 0o644)
}

func rowCounts(ctx context.Context, conn *pgx.Conn) ([]string, error) {
	tables := []string{"user", "game", "clip", "clip_rendition", "clip_tag", "clip_mention", "clip_view", "block", "auth_session", "user_passkey", "instance_setting"}
	var out []string
	for _, table := range tables {
		var count int64
		query := "select count(*) from " + pgx.Identifier{table}.Sanitize()
		if err := conn.QueryRow(ctx, query).Scan(&count); err != nil {
			return nil, fmt.Errorf("count %s: %w", table, err)
		}
		out = append(out, fmt.Sprintf("  %-16s %d", table, count))
	}
	return out, nil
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
