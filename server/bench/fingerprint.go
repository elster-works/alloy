package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// mediaFingerprint hashes every file under the storage root's media
// directories: its path, and its bytes. Two runs that read the same seed
// rows but different files (another encoder, a changed ladder) do not
// compare, and this is how they tell.
func mediaFingerprint(root string) (string, error) {
	all := sha256.New()
	// Seeded objects are hard links to a handful of files; hash each once.
	seen := map[[2]uint64][]byte{}
	for _, name := range []string{"clips", "thumbnails", "assets"} {
		base := filepath.Join(root, name)
		// WalkDir visits in lexical order, so the hash does not depend on
		// how the directory happens to be laid out on disk.
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return walkErr
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			key, linked := [2]uint64{}, false
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				key, linked = [2]uint64{uint64(st.Dev), st.Ino}, true
			}
			sum, ok := seen[key]
			if !linked || !ok {
				if sum, err = hashFile(path); err != nil {
					return err
				}
				if linked {
					seen[key] = sum
				}
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			fmt.Fprintf(all, "%s\x00%x\n", filepath.ToSlash(rel), sum)
			return nil
		})
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("fingerprint %s: %w", base, err)
		}
	}
	return hex.EncodeToString(all.Sum(nil)[:6]), nil
}

func hashFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return nil, err
	}
	return sum.Sum(nil), nil
}

// runFingerprint prints the media fingerprint, for the browser journey,
// which records the same one as the HTTP run.
func runFingerprint(args []string) error {
	fl := flag.NewFlagSet("fingerprint", flag.ContinueOnError)
	storage := fl.String("storage", "", "storage root written by seed")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *storage == "" {
		return errors.New("fingerprint needs --storage")
	}
	sum, err := mediaFingerprint(*storage)
	if err != nil {
		return err
	}
	fmt.Println(sum)
	return nil
}
