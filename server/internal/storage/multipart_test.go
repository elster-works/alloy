package storage

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func readObject(t *testing.T, store *Store, key string) string {
	t.Helper()
	full, _ := store.Path(key)
	data, err := os.ReadFile(full)
	if err != nil {
		t.Fatalf("read %s: %v", key, err)
	}
	return string(data)
}

func TestUploadProtocol(t *testing.T) {
	store := newTestStore(t)
	key := "uploads/rec/attempt/source.mp4"
	const partSize, total = 4, 10 // parts of 4, 4, 2

	write := func(part int64, body string) error {
		_, err := store.WriteUploadPart(key, part, partSize, total, strings.NewReader(body))
		return err
	}

	// Invalid writes must leave nothing staged, including overflow attempts.
	for _, tc := range []struct {
		part int64
		body string
		want error
	}{
		{1, "abcde", ErrPartTooLarge},
		{1, "abc", ErrPartSizeMismatch},
		{3, "xyz", ErrPartTooLarge},
		{4, "zz", ErrPartOutOfRange},
		{1 << 62, "", ErrPartOutOfRange},
		{0, "abcd", ErrInvalidPartNumber},
		{-1, "abcd", ErrInvalidPartNumber},
	} {
		if err := write(tc.part, tc.body); !errors.Is(err, tc.want) {
			t.Errorf("part %d, %d bytes: got %v, want %v", tc.part, len(tc.body), err, tc.want)
		}
	}
	full, _ := store.Path(key)
	entries, _ := os.ReadDir(full + ".parts")
	if len(entries) != 0 {
		t.Fatalf("rejected parts left files: %v", entries)
	}

	// A body that fails mid-stream is not staged either.
	if _, err := store.WriteUploadPart(key, 1, partSize, total,
		io.MultiReader(strings.NewReader("ab"), iotest.ErrReader(errors.New("reset")))); err == nil {
		t.Fatal("failed body accepted")
	}

	// Completing with a part missing fails and publishes nothing.
	testutil.NoError(t, write(1, "AAAA"))
	testutil.NoError(t, write(3, "cc"))
	if err := store.CompleteUpload(key, total, partSize); err == nil {
		t.Fatal("completed with part 2 missing")
	}
	if ok, _ := store.Exists(key); ok {
		t.Fatal("object published despite failed completion")
	}

	// A retried part replaces the earlier one.
	testutil.NoError(t, write(1, "aaaa"))
	testutil.NoError(t, write(2, "bbbb"))
	testutil.NoError(t, store.CompleteUpload(key, total, partSize))
	if got := readObject(t, store, key); got != "aaaabbbbcc" {
		t.Fatalf("joined object = %q", got)
	}
	if _, err := os.Stat(full + ".parts"); !os.IsNotExist(err) {
		t.Fatalf("parts not removed after completion: %v", err)
	}

	// A second completion finds the object in place.
	if err := store.CompleteUpload(key, total, partSize); !errors.Is(err, ErrUploadAlreadyCompleted) {
		t.Fatalf("repeated completion: %v", err)
	}
}

func TestCompleteRejectsWrongStagedSize(t *testing.T) {
	store := newTestStore(t)
	key := "uploads/r/a/source.mp4"
	if _, err := store.WriteUploadPart(key, 1, 4, 8, strings.NewReader("aaaa")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteUploadPart(key, 2, 4, 8, strings.NewReader("bbbb")); err != nil {
		t.Fatal(err)
	}
	// Completing with a different declared size than the parts were
	// written for: part 2 is expected to hold 2 bytes.
	if err := store.CompleteUpload(key, 6, 4); !errors.Is(err, ErrPartSizeMismatch) {
		t.Fatalf("complete with wrong size: %v", err)
	}
	if ok, _ := store.Exists(key); ok {
		t.Fatal("object published")
	}
	full, _ := store.Path(key)
	entries, _ := os.ReadDir(full + ".parts")
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("joined temp file left behind: %s", entry.Name())
		}
	}
}

func TestAbortUpload(t *testing.T) {
	store := newTestStore(t)
	key := "uploads/r/a/source.mp4"
	if _, err := store.WriteUploadPart(key, 1, 4, 8, strings.NewReader("aaaa")); err != nil {
		t.Fatal(err)
	}
	testutil.NoError(t, store.AbortUpload(key))
	full, _ := store.Path(key)
	if _, err := os.Stat(full + ".parts"); !os.IsNotExist(err) {
		t.Fatalf("parts survive abort: %v", err)
	}
	if err := store.AbortUpload(key); err != nil {
		t.Fatalf("aborting twice: %v", err)
	}
	if err := store.CompleteUpload(key, 8, 4); err == nil {
		t.Fatal("completed an aborted upload")
	}
}

// failingJoin is part 1 of an upload whose join fails at one step.
type failingJoin struct {
	*os.File
	step   string
	writes int
}

var errDisk = errors.New("disk failure")

func (f *failingJoin) Write(p []byte) (int, error) {
	f.writes++
	if f.step == "append" && f.writes == 2 {
		// Part of the third part still made it to the disk.
		n, _ := f.File.Write(p[:len(p)/2])
		return n, errDisk
	}
	return f.File.Write(p)
}

// ReadFrom hides the file's own, which would copy around Write.
func (f *failingJoin) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{f}, r)
}

func (f *failingJoin) Sync() error {
	if f.step == "sync" {
		return errDisk
	}
	return f.File.Sync()
}

func (f *failingJoin) Close() error {
	if err := f.File.Close(); err != nil || f.step != "close" {
		return err
	}
	return errDisk
}

func TestFailedJoinKeepsEveryPart(t *testing.T) {
	const partSize, total = 4, 10
	key := "uploads/r/a/source.mp4"
	staged := func(t *testing.T) (*Store, string) {
		store := newTestStore(t)
		for i, body := range []string{"aaaa", "bbbb", "cc"} {
			_, err := store.WriteUploadPart(key, int64(i+1), partSize, total, strings.NewReader(body))
			testutil.NoError(t, err)
		}
		full, err := store.Path(key)
		testutil.NoError(t, err)
		return store, full
	}
	// resume repeats the completion that failed, without sending any part.
	resume := func(t *testing.T, store *Store, full string) {
		t.Helper()
		parts, err := store.ListUploadedParts(key, partSize, total)
		if err != nil || !slices.Equal(parts, []int64{1, 2, 3}) {
			t.Fatalf("staged parts = %v, %v", parts, err)
		}
		if err := store.CompleteUpload(key, total, partSize); err != nil {
			t.Fatalf("repeated completion: %v", err)
		}
		if got := readObject(t, store, key); got != "aaaabbbbcc" {
			t.Fatalf("joined object = %q", got)
		}
		if _, err := os.Stat(full + ".parts"); !os.IsNotExist(err) {
			t.Fatalf("parts not removed after completion: %v", err)
		}
	}
	// restored checks that the failed join left nothing but the parts.
	restored := func(t *testing.T, full string) {
		t.Helper()
		entries, err := os.ReadDir(full + ".parts")
		testutil.NoError(t, err)
		for i, want := range []string{"aaaa", "bbbb", "cc"} {
			data, err := os.ReadFile(partPath(full+".parts", int64(i+1)))
			if err != nil || string(data) != want || len(entries) != 3 {
				t.Fatalf("part %d = %q, %v; files %v", i+1, data, err, entries)
			}
		}
	}

	for _, step := range []string{"append", "sync", "close"} {
		t.Run(step, func(t *testing.T) {
			store, full := staged(t)
			store.openJoin = func(path string) (joinFile, error) {
				file, err := os.OpenFile(path, os.O_WRONLY, 0)
				return &failingJoin{File: file, step: step}, err
			}
			if err := store.CompleteUpload(key, total, partSize); !errors.Is(err, errDisk) {
				t.Fatalf("complete = %v", err)
			}
			if ok, _ := store.Exists(key); ok {
				t.Fatal("object published")
			}
			restored(t, full)
			store.openJoin = openJoinFile
			resume(t, store, full)
		})
	}

	t.Run("rename", func(t *testing.T) {
		store, full := staged(t)
		// A directory in the way fails the rename and nothing before it.
		testutil.NoError(t, os.Mkdir(full, 0o755))
		if err := store.CompleteUpload(key, total, partSize); err == nil {
			t.Fatal("completed over a directory")
		}
		restored(t, full)
		testutil.NoError(t, os.Remove(full))
		resume(t, store, full)
	})

	// The process dies partway, or right before the rename.
	for name, body := range map[string]string{"crash while appending": "aaaabb", "crash after appending": "aaaabbbbcc"} {
		t.Run(name, func(t *testing.T) {
			store, full := staged(t)
			testutil.NoError(t, os.WriteFile(partPath(full+".parts", 1), []byte(body), 0o644))
			resume(t, store, full)
		})
	}

	// A resent first part replaces the one a crash left longer.
	t.Run("part sent again after a crash", func(t *testing.T) {
		store, full := staged(t)
		testutil.NoError(t, os.WriteFile(partPath(full+".parts", 1), []byte("aaaabbbbc"), 0o644))
		_, err := store.WriteUploadPart(key, 1, partSize, total, strings.NewReader("aaaa"))
		testutil.NoError(t, err)
		restored(t, full)
		resume(t, store, full)
	})
}
