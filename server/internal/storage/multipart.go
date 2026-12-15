package storage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// UploadPartSize is the size of every upload part but the last.
const UploadPartSize int64 = 32 * 1024 * 1024

var (
	// ErrInvalidPartNumber is a part number below 1.
	ErrInvalidPartNumber = errors.New("invalid upload part number")
	// ErrPartOutOfRange is a part that starts at or after the declared size.
	ErrPartOutOfRange = errors.New("upload part is outside declared size")
	// ErrPartTooLarge is a part body longer than its expected size (413).
	ErrPartTooLarge = errors.New("upload part exceeded expected size")
	// ErrPartSizeMismatch is a part body shorter than its expected size, or
	// a staged part of the wrong size at completion.
	ErrPartSizeMismatch = errors.New("upload part size did not match expected size")
	// ErrUploadSizeMismatch is a joined upload whose size is not the
	// declared size.
	ErrUploadSizeMismatch = errors.New("upload size did not match declared size")
	// ErrUploadAlreadyCompleted is a completion whose destination already
	// holds an object.
	ErrUploadAlreadyCompleted = errors.New("upload ticket has already been used")
)

// PartExpectedBytes is the exact size part partNumber (1-based) must have
// in an upload of maxBytes split into partSize parts.
func PartExpectedBytes(partNumber, partSize, maxBytes int64) (int64, error) {
	if partNumber <= 0 {
		return 0, ErrInvalidPartNumber
	}
	if partSize <= 0 || partNumber-1 >= (maxBytes+partSize-1)/partSize {
		return 0, ErrPartOutOfRange
	}
	offset := (partNumber - 1) * partSize
	return min(partSize, maxBytes-offset), nil
}

func (s *Store) partDir(key string) (string, error) {
	full, err := s.Path(key)
	if err != nil {
		return "", err
	}
	return full + ".parts", nil
}

func partPath(partDir string, partNumber int64) string {
	return partDir + "/" + strconv.FormatInt(partNumber, 10) + ".part"
}

// WriteUploadPart streams one numbered part of a resumable upload into the
// key's staging folder. The body must be exactly the part's expected size:
// reading stops as soon as it runs over (ErrPartTooLarge), and a short body
// is ErrPartSizeMismatch. The part is staged under a unique name and renamed
// into place, so a retried part replaces an earlier one only when it is
// whole, and concurrent retries never interleave.
func (s *Store) WriteUploadPart(key string, partNumber, partSize, maxBytes int64, body io.Reader) (int64, error) {
	expected, err := PartExpectedBytes(partNumber, partSize, maxBytes)
	if err != nil {
		return 0, err
	}
	dir, err := s.partDir(key)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	final := partPath(dir, partNumber)
	tmp := final + "." + randomName() + ".tmp"
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}

	// One byte past the expected size is enough to tell an oversized part
	// without reading the rest of it.
	size, err := io.Copy(file, io.LimitReader(body, expected+1))
	if err == nil && size > expected {
		err = ErrPartTooLarge
	} else if err == nil && size != expected {
		err = ErrPartSizeMismatch
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, final)
	}
	if err != nil {
		os.Remove(tmp) //nolint:errcheck
		return 0, err
	}
	return size, nil
}

// CompleteUpload joins the staged parts of an upload of maxBytes into the
// object under key. Every part must be present with its exact expected size
// and the joined file must be exactly maxBytes. It fails with
// ErrUploadAlreadyCompleted when the key already holds an object; callers
// check that object against the ticket to answer a repeated completion.
func (s *Store) CompleteUpload(key string, maxBytes, partSize int64) error {
	dst, err := s.Path(key)
	if err != nil {
		return err
	}
	if exists, err := regularFileExists(dst); err != nil {
		return err
	} else if exists {
		return ErrUploadAlreadyCompleted
	}
	if partSize <= 0 || maxBytes <= 0 {
		return ErrUploadSizeMismatch
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	dir := dst + ".parts"
	partCount := (maxBytes + partSize - 1) / partSize
	// Check every part before writing anything: a missing or short part is
	// the common failure and needs no copy to find.
	for n := int64(1); n <= partCount; n++ {
		st, err := os.Stat(partPath(dir, n))
		if err != nil {
			return fmt.Errorf("upload part %d: %w", n, err)
		}
		expected, _ := PartExpectedBytes(n, partSize, maxBytes)
		if !st.Mode().IsRegular() || st.Size() != expected {
			return fmt.Errorf("upload part %d: %w", n, ErrPartSizeMismatch)
		}
	}
	// Single-part uploads (≤ 32 MiB) rename directly into place with zero
	// byte copies and no extra disk space.
	if partCount == 1 {
		if err := os.Rename(partPath(dir, 1), dst); err != nil {
			return err
		}
		return os.RemoveAll(dir)
	}
	// The joined file is written among the parts, so deleting or aborting
	// the key removes it even when the process dies before the rename.
	tmp := dir + "/" + randomName() + ".tmp"
	if err := joinParts(dir, tmp, partCount, maxBytes, partSize); err != nil {
		os.Remove(tmp) //nolint:errcheck
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp) //nolint:errcheck
		return err
	}
	return os.RemoveAll(dir)
}

func joinParts(dir, tmp string, partCount, maxBytes, partSize int64) error {
	// Move part 1 into tmp and append parts 2..N so the first 32 MiB skips
	// copying. On failure, move tmp back to 1.part if possible so retries stay
	// resumable.
	part1 := partPath(dir, 1)
	if err := os.Rename(part1, tmp); err != nil {
		return err
	}
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		_ = os.Rename(tmp, part1)
		return err
	}
	total, _ := PartExpectedBytes(1, partSize, maxBytes)
	for n := int64(2); n <= partCount && err == nil; n++ {
		var in *os.File
		in, err = os.Open(partPath(dir, n))
		if err != nil {
			break
		}
		// File to file, io.Copy uses copy_file_range: no bytes pass through
		// user space.
		var copied int64
		copied, err = io.Copy(out, in)
		total += copied
		in.Close()
		if err == nil {
			expected, _ := PartExpectedBytes(n, partSize, maxBytes)
			if copied != expected {
				err = fmt.Errorf("upload part %d: %w", n, ErrPartSizeMismatch)
			}
		}
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && total != maxBytes {
		err = ErrUploadSizeMismatch
	}
	return err
}

// ListUploadedParts returns the sorted 1-based part numbers currently staged
// on disk for key with their exact expected byte length.
func (s *Store) ListUploadedParts(key string, partSize, maxBytes int64) ([]int64, error) {
	dir, err := s.partDir(key)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []int64{}, nil
	}
	if err != nil {
		return nil, err
	}
	parts := make([]int64, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		numStr, ok := strings.CutSuffix(name, ".part")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(numStr, 10, 64)
		if err != nil || n < 1 {
			continue
		}
		expected, err := PartExpectedBytes(n, partSize, maxBytes)
		if err != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() != expected {
			continue
		}
		parts = append(parts, n)
	}
	slices.Sort(parts)
	return parts, nil
}

// AbortUpload removes an upload's staged parts. A missing upload is not an
// error.
func (s *Store) AbortUpload(key string) error {
	dir, err := s.partDir(key)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

func regularFileExists(path string) (bool, error) {
	st, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return st.Mode().IsRegular(), nil
}
