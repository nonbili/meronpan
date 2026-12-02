//go:build !android && !ios

package bergamot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

var embeddedHelperState struct {
	mu   sync.Mutex
	path string
}

// hasEmbeddedHelper reports whether this binary carries the helper itself.
func hasEmbeddedHelper() bool {
	return len(embeddedHelper) > 0
}

// embeddedHelperPath writes the embedded helper to the user cache directory
// (once per content hash) and returns its path. The file name includes the
// content hash, so a new release never runs an older engine, and leftovers
// from previous versions are removed.
func embeddedHelperPath() (string, error) {
	if !hasEmbeddedHelper() {
		return "", nil
	}
	embeddedHelperState.mu.Lock()
	defer embeddedHelperState.mu.Unlock()

	if p := embeddedHelperState.path; p != "" {
		if info, err := os.Stat(p); err == nil && info.Size() == int64(len(embeddedHelper)) {
			return p, nil
		}
	}

	sum := sha256.Sum256(embeddedHelper)
	id := hex.EncodeToString(sum[:])[:16]
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("locate cache directory: %w", err)
	}
	root := filepath.Join(cache, "meronpan", "bergamot-helper")
	dir := filepath.Join(root, id)
	path := filepath.Join(dir, helperBinaryName())

	if !fileHasSHA256(path, sum[:]) {
		if err := writeHelperAtomically(dir, path); err != nil {
			return "", err
		}
	}
	pruneOldHelpers(root, id)
	embeddedHelperState.path = path
	return path, nil
}

func fileHasSHA256(path string, want []byte) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return bytes.Equal(h.Sum(nil), want)
}

func writeHelperAtomically(dir, path string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create helper directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".helper-*")
	if err != nil {
		return fmt.Errorf("stage helper: %w", err)
	}
	tmpName := tmp.Name()
	_, writeErr := tmp.Write(embeddedHelper)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write helper: %w", err)
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("mark helper executable: %w", err)
	}
	// A corrupt file from an interrupted earlier write may be in the way;
	// Windows will not rename over an existing file.
	_ = os.Remove(path)
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("install helper: %w", err)
	}
	return nil
}

// pruneOldHelpers removes helpers written by other versions. A helper that is
// still running (Windows) cannot be removed; that is retried next time.
func pruneOldHelpers(root, keep string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() && e.Name() != keep {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}
