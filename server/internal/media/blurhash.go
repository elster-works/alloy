package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/elster-works/funkbild/server/internal/blurhash"
)

// blurHashSampleSize bounds the sample a BlurHash is computed from: the
// image fits inside it, never enlarged.
const blurHashSampleSize = 128

// blurHashMaxPixels is the decode cap for images hashed without a stricter
// caller limit.
const blurHashMaxPixels = 0x3FFF * 0x3FFF

// sampleOutputLimit bounds a raw sample read from ffmpeg's stdout.
const sampleOutputLimit = 1 << 20

// blurHashFromSample encodes a decoded RGBA sample.
func blurHashFromSample(img rawImage) (string, error) {
	if img.Depth != 4 {
		return "", errors.New("blurhash sample is not RGBA")
	}
	x, y := blurhash.Components(img.Width, img.Height)
	return blurhash.Encode(img.Pixels, img.Width, img.Height, x, y), nil
}

// blurHashSampleChain scales a frame into the BlurHash sample.
func blurHashSampleChain() string {
	return insideFilter(blurHashSampleSize, blurHashSampleSize) + ",format=rgba"
}

// ImageBlurHash computes the BlurHash of a JPEG, PNG or WebP file. The image
// is decoded and downscaled by ffmpeg; Go only sees the 128px sample.
func (t *Tools) ImageBlurHash(ctx context.Context, path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return "", err
	}
	header, ok := ParseImageHeader(file, info.Size())
	file.Close()
	if !ok {
		return "", ErrUnsupportedImage
	}
	if header.Width < 1 || header.Height < 1 {
		return "", ErrImageDimensions
	}
	if int64(header.Width)*int64(header.Height) > blurHashMaxPixels {
		return "", ErrImageTooLarge
	}
	input, err := imageInputArgs(path, header)
	if err != nil {
		return "", err
	}
	chain := strings.Join(append(orientationFilters(header.Orientation), blurHashSampleChain()), ",")
	out := &limitedBuffer{limit: sampleOutputLimit}
	args := append(input, "-filter_complex", "[0:v]"+chain+"[out]", "-map", "[out]", "-frames:v", "1",
		"-c:v", "pam", "-f", "image2pipe", "pipe:1")
	if err := t.runFFmpegQuiet(ctx, args, imageTimeout, Process{Stdout: out}); err != nil {
		return "", err
	}
	img, err := parsePAM(out.buf.Bytes())
	if err != nil {
		return "", fmt.Errorf("blurhash sample: %w", err)
	}
	return blurHashFromSample(img)
}

// RemoteImageBlurHash downloads an http(s) image through FetchRemoteImage's
// guard (public addresses only, redirects followed and re-checked, size and
// time bounded) into a temporary file and hashes it.
func (t *Tools) RemoteImageBlurHash(ctx context.Context, rawURL, label string) (string, error) {
	file, err := os.CreateTemp("", "funkbild-remote-image-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, err = FetchRemoteImage(ctx, rawURL, file, RemoteImageOptions{Label: label})
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	return t.ImageBlurHash(ctx, file.Name())
}
