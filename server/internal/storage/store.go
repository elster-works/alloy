package storage

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ErrNotFound is returned when a key names no regular file.
var ErrNotFound = errors.New("storage object not found")

// ErrKeyEscapesRoot is returned for a key that would resolve outside the
// store's root.
var ErrKeyEscapesRoot = errors.New("storage key escapes storage root")

// Store is object storage on the local filesystem under one root. Keys are
// "/"-separated paths relative to the root.
type Store struct {
	root string // absolute, cleaned, no trailing slash
	// openJoin opens an upload's first part to append the others; tests
	// replace it to fail partway.
	openJoin func(path string) (joinFile, error)
}

// NewStore binds a store to root, which is made absolute.
func NewStore(root string) (*Store, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve storage root %q: %w", root, err)
	}
	return &Store{root: filepath.ToSlash(abs), openJoin: openJoinFile}, nil
}

// Root returns the absolute root directory.
func (s *Store) Root() string { return s.root }

// Path resolves a key against the root. A backslash separates and a drive
// prefix makes a key absolute on every platform, so one key never names
// different files on different hosts; any key that would leave the root is
// rejected.
func (s *Store) Path(key string) (string, error) {
	slashKey := strings.ReplaceAll(key, "\\", "/")
	if strings.HasPrefix(slashKey, "/") || filepath.IsAbs(slashKey) || hasDrivePrefix(slashKey) {
		return "", ErrKeyEscapesRoot
	}
	resolved := filepath.ToSlash(filepath.Join(s.root, slashKey))
	if resolved != s.root && !strings.HasPrefix(resolved, s.root+"/") {
		return "", ErrKeyEscapesRoot
	}
	return resolved, nil
}

func hasDrivePrefix(key string) bool {
	if len(key) < 3 || key[1] != ':' || key[2] != '/' {
		return false
	}
	c := key[0] | 0x20
	return c >= 'a' && c <= 'z'
}

// Info describes a stored object.
type Info struct {
	Size        int64
	ModTime     time.Time
	ContentType string
}

// Object is an opened stored object. File is a plain *os.File so serving it
// through http.ResponseWriter uses sendfile; the caller seeks for a Range and
// must close it.
type Object struct {
	File *os.File
	Info
}

// Stat describes the object at key without opening it, for HEAD and for
// checks of staged uploads. It returns ErrNotFound when the key names no
// regular file.
func (s *Store) Stat(key string) (Info, error) {
	full, err := s.Path(key)
	if err != nil {
		return Info{}, err
	}
	st, err := os.Stat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return Info{}, ErrNotFound
	}
	if err != nil {
		return Info{}, err
	}
	if !st.Mode().IsRegular() {
		return Info{}, ErrNotFound
	}
	return Info{Size: st.Size(), ModTime: st.ModTime(), ContentType: ContentType(full)}, nil
}

// Open opens the object at key for reading. Size and modification time come
// from the open descriptor, so they describe exactly the bytes the file
// yields. It returns ErrNotFound when the key names no regular file.
func (s *Store) Open(key string) (*Object, error) {
	full, err := s.Path(key)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(full)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	st, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !st.Mode().IsRegular() {
		file.Close()
		return nil, ErrNotFound
	}
	return &Object{
		File: file,
		Info: Info{Size: st.Size(), ModTime: st.ModTime(), ContentType: ContentType(full)},
	}, nil
}

// Exists reports whether key names a regular file.
func (s *Store) Exists(key string) (bool, error) {
	_, err := s.Stat(key)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Put writes body under key and returns the number of bytes written. The
// bytes are staged in the key's staging folder and renamed into place, so a
// reader, or a process that dies mid-write, never sees a partial object
// under the key.
func (s *Store) Put(key string, body io.Reader) (int64, error) {
	full, err := s.Path(key)
	if err != nil {
		return 0, err
	}
	partDir := full + ".parts"
	if err := os.MkdirAll(partDir, 0o755); err != nil {
		return 0, err
	}
	// Left in place only while another write to the key still stages there.
	defer os.Remove(partDir) //nolint:errcheck
	tmp := partDir + "/" + randomName() + ".tmp"
	size, err := writeFile(tmp, body)
	if err == nil {
		err = os.Rename(tmp, full)
	}
	if err != nil {
		os.Remove(tmp) //nolint:errcheck
		return 0, err
	}
	return size, nil
}

func writeFile(path string, body io.Reader) (int64, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	size, err := io.Copy(file, body)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return size, err
}

// LocalPath returns the stored file itself, for media tools that only read
// it (a poster grab, say), instead of a copy. The caller must not write to
// it. A missing object is reported here rather than as a tool failure later.
func (s *Store) LocalPath(key string) (string, error) {
	full, err := s.Path(key)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(full); err != nil {
		return "", err
	}
	return full, nil
}

// DownloadToFile materializes a stored object at destPath for media
// processing, hardlinking where possible and copying otherwise.
func (s *Store) DownloadToFile(key, destPath string) error {
	src, err := s.Path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	err = os.Remove(destPath)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		err = os.Link(src, destPath)
	}
	if err == nil {
		return nil
	}
	if !isCopyFallback(err) {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = writeFile(destPath, in)
	return err
}

// UploadFromFile publishes a local file under key, hardlinking where
// possible, and returns the committed size.
func (s *Store) UploadFromFile(localPath, key string) (int64, error) {
	dst, err := s.Path(key)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	if err := os.Link(localPath, dst); err != nil {
		if !isCopyFallback(err) {
			return 0, err
		}
		return s.PutFile(key, localPath)
	}
	// A hardlink shares its source's timestamps. Mark when it was published.
	now := time.Now()
	if err := os.Chtimes(dst, now, now); err != nil {
		return 0, err
	}
	st, err := os.Stat(dst)
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

// PutFile copies a local file through the same staging area as Put.
func (s *Store) PutFile(key, path string) (int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	return s.Put(key, file)
}

// Delete removes the object at key and its staging folder, then prunes
// folders the removal left empty. A missing key is not an error.
func (s *Store) Delete(key string) error {
	full, err := s.Path(key)
	if err != nil {
		return err
	}
	if full == s.root {
		return fmt.Errorf("%w: cannot delete the storage root", ErrInvalidKey)
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(full + ".parts"); err != nil {
		return err
	}
	return s.pruneEmptyAncestors(filepath.ToSlash(filepath.Dir(full)))
}

func (s *Store) pruneEmptyAncestors(dir string) error {
	for dir != s.root && strings.HasPrefix(dir, s.root+"/") {
		if err := os.Remove(dir); err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
				return nil
			}
			return err
		}
		dir = filepath.ToSlash(filepath.Dir(dir))
	}
	return nil
}

// List yields the keys of regular files beneath a folder. Missing folders,
// non-directory prefixes and files that disappear during the walk are skipped.
func (s *Store) List(prefix string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		start, err := s.Path(prefix)
		if err != nil {
			yield("", err)
			return
		}
		st, err := os.Stat(start)
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		if err != nil {
			yield("", err)
			return
		}
		if !st.IsDir() {
			return
		}
		err = filepath.WalkDir(start, func(path string, entry fs.DirEntry, err error) error {
			if err == nil {
				if !entry.Type().IsRegular() {
					return nil
				}
				// Skip a file removed after its directory was read.
				_, err = entry.Info()
			}
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(s.root, path)
			if err != nil {
				return err
			}
			if !yield(filepath.ToSlash(rel), nil) {
				return fs.SkipAll
			}
			return nil
		})
		if err != nil {
			yield("", err)
		}
	}
}

// ContentType derives a stored object's Content-Type from its extension.
func ContentType(path string) string {
	switch strings.ToLower(extname(path)) {
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".mkv":
		return "video/x-matroska"
	case ".webm":
		return "video/webm"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	}
	return "application/octet-stream"
}

// extname is the extension of the last path segment; a leading dot (a
// dotfile) is not an extension.
func extname(path string) string {
	base := path[strings.LastIndex(path, "/")+1:]
	i := strings.LastIndex(base, ".")
	if i <= 0 {
		return ""
	}
	return base[i:]
}

// IsDiskFull reports whether err means the filesystem or the user's quota on
// it is out of space, which a handler answers with 507.
func IsDiskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

func isCopyFallback(err error) bool {
	return errors.Is(err, syscall.EXDEV) || errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOSYS)
}

func randomName() string {
	var raw [16]byte
	rand.Read(raw[:]) //nolint:errcheck
	return hex.EncodeToString(raw[:])
}
