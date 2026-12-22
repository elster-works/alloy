// Package mediatest builds media dependencies against real test storage.
package mediatest

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// Setup loads settings, temporary storage and tools from the same environment.
func Setup(t testing.TB, pool *pgxpool.Pool, overrides map[string]string) (*config.Store, *storage.Storage, *media.Tools) {
	t.Helper()
	e := testutil.Env(t, pool.Config().ConnString(), overrides)
	log := logx.Discard()
	cfg, err := config.Load(t.Context(), pool, e, log)
	testutil.NoError(t, err)
	st, err := storage.New(e.Storage, pool, log)
	testutil.NoError(t, err)
	t.Cleanup(st.Deletions.Stop)
	tools := media.NewTools(e.Transcode)
	tools.Logger = log
	return cfg, st, tools
}

// gradient gives encoders an opaque, non-uniform image.
func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 4), B: 128, A: 255})
		}
	}
	return img
}

func PNG(t testing.TB, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	testutil.NoError(t, png.Encode(&buf, gradient(w, h)))
	return buf.Bytes()
}

func JPEG(t testing.TB, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	testutil.NoError(t, jpeg.Encode(&buf, gradient(w, h), &jpeg.Options{Quality: 85}))
	return buf.Bytes()
}
