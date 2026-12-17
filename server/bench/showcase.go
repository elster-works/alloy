package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/env"
	"github.com/zekurio/alloy/server/internal/media"
	"github.com/zekurio/alloy/server/internal/storage"
)

const (
	showcaseCount   = 3
	showcaseSeconds = 30
	showcaseFPS     = 60
)

// showcaseMedia is one production-shaped clip: a capture-like 1080p60 source
// and the poster, poster variants and renditions the real pipeline makes
// from it. The browser journey plays and scrubs it. The two-second test
// pattern behind every other clip fits in one packet train, so it says
// nothing about playback start or seeking.
type showcaseMedia struct {
	sourcePath string
	sourceSize int64
	source     *media.MediaProbe
	posterPath string
	blurHash   string
	variants   []media.ThumbnailVariant
	renditions []showcaseRendition
}

type showcaseRendition struct {
	step media.LadderStep
	out  *media.EncodedRendition
}

// buildShowcase encodes through internal/media with the built-in settings,
// so a change to the pipeline (GOP, ladder, poster size) shows up in the
// journey after a re-seed.
func buildShowcase(ctx context.Context, work string) (*showcaseMedia, error) {
	dir := filepath.Join(work, "showcase")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	source := filepath.Join(dir, "source.mp4")
	duration := fmt.Sprint(showcaseSeconds)
	// Noise over the moving pattern keeps the encoders at their rate caps,
	// as gameplay does. The source keeps x264's default long GOP, like a
	// capture tool's output; the renditions get the pipeline's short one.
	if err := runFFmpeg(dir,
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=duration=%s:size=1920x1080:rate=%d,noise=alls=10:allf=t", duration, showcaseFPS),
		"-f", "lavfi", "-i", "sine=frequency=330:duration="+duration,
		"-c:v", "libx264", "-preset", "ultrafast", "-b:v", "12M", "-maxrate", "12M", "-bufsize", "24M",
		"-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "160k", "-shortest", "-movflags", "+faststart",
		source,
	); err != nil {
		return nil, err
	}

	tools := media.NewTools(env.Transcode{})
	out := &showcaseMedia{sourcePath: source}
	var err error
	if out.sourceSize, err = fileSize(source); err != nil {
		return nil, err
	}
	if out.source, err = tools.ProbeMedia(ctx, source); err != nil {
		return nil, fmt.Errorf("probe showcase source: %w", err)
	}

	poster, err := tools.ExtractPoster(ctx, source, dir, media.PosterOptions{DurationMs: out.source.DurationMs})
	if err != nil {
		return nil, fmt.Errorf("showcase poster: %w", err)
	}
	if poster == nil {
		return nil, errors.New("showcase poster: no usable frame")
	}
	out.posterPath, out.blurHash = poster.JPEGPath, poster.BlurHash
	if out.variants, err = tools.ThumbnailVariants(ctx, poster.JPEGPath, dir); err != nil {
		return nil, fmt.Errorf("showcase poster variants: %w", err)
	}

	settings := media.DefaultSettings()
	fps := float64(showcaseFPS)
	for _, step := range media.EffectiveLadder(settings, out.source.Height, &fps) {
		encoded, err := tools.EncodeRendition(ctx, media.EncodeOptions{
			SrcPath:    source,
			OutDir:     filepath.Join(dir, step.Name),
			Settings:   settings,
			Step:       step,
			DurationMs: out.source.DurationMs,
		})
		if err != nil {
			return nil, fmt.Errorf("showcase rendition %s: %w", step.Name, err)
		}
		out.renditions = append(out.renditions, showcaseRendition{step: step, out: encoded})
	}
	return out, nil
}

// showcaseRows links the showcase files under fresh clip ids and returns
// their clip and rendition rows. The clips are the newest and the most
// viewed, so they lead both feed orders.
func (s *benchmarkSeed) showcaseRows(newID func() string, authorID string, game seedGame, clipsRoot, thumbsRoot string, m *showcaseMedia) (clipRows, renditionRows [][]any, err error) {
	for i := range showcaseCount {
		id := newID()
		dir, stamp := storage.ClipAssetDir(id), clipStamp(id)
		sourceKey, thumbKey := dir+"/source-"+stamp, dir+"/thumb-"+stamp+".jpg"
		if err := linkOrCopy(m.sourcePath, clipsRoot, sourceKey); err != nil {
			return nil, nil, err
		}
		if err := linkOrCopy(m.posterPath, thumbsRoot, thumbKey); err != nil {
			return nil, nil, err
		}
		for _, variant := range m.variants {
			if err := linkOrCopy(variant.Path, thumbsRoot, media.ThumbnailVariantKey(thumbKey, variant.Width)); err != nil {
				return nil, nil, err
			}
		}
		publishedAt := seedBaseTime.Add(time.Duration(showcaseCount-i) * time.Minute)
		for _, rendition := range m.renditions {
			key := dir + "/rendition-" + rendition.step.Name + "-" + stamp + ".mp4"
			if err := linkOrCopy(rendition.out.Path, clipsRoot, key); err != nil {
				return nil, nil, err
			}
			renditionRows = append(renditionRows, []any{
				newID(), id, rendition.step.Name, rendition.step.OG, rendition.out.Height, rendition.out.Width,
				rendition.out.FPS, key, rendition.out.Codecs, rendition.out.SizeBytes, publishedAt,
			})
		}
		clipRows = append(clipRows, []any{
			id, "video", authorID, fmt.Sprintf("Bench Showcase %d", i), nil, game.name, game.id,
			"public", sourceKey, "video/mp4", m.source.VideoCodec, db.NullIfEmpty(m.source.AudioCodec), db.NullIfEmpty(m.source.SourceCodecs()),
			m.sourceSize, m.source.DurationMs, showcaseFPS, m.source.DurationMs, m.source.Width, m.source.Height,
			thumbKey, m.blurHash, 30000 - i, "ready", publishedAt, publishedAt.Add(-time.Hour), publishedAt,
			1, nil,
		})
		s.data.ShowcaseClipIDs = append(s.data.ShowcaseClipIDs, id)
	}
	s.data.ShowcaseGameSlug = s.data.GameSlugs[0]
	for _, rendition := range m.renditions {
		s.data.ShowcaseRenditions = append(s.data.ShowcaseRenditions, rendition.step.Name)
	}
	return clipRows, renditionRows, nil
}
