package bergamot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	// Pinned Firefox Remote Settings record version and expected SHA-256 hash
	// for the fastText language identification model (lid.176.ftz).
	lidModelRecordName    = "lid.176.ftz"
	lidModelRecordVersion = "1.0"
	DefaultLIDModelSHA256 = "8f3472cfe8738a7b6099e8e999c3cbfae0dcd15696aac7d7738a8039db603e83"
)

// RuntimeHashes pins the expected SHA-256 digest for the downloaded fastText LID model.
type RuntimeHashes struct {
	LIDModel string
}

// DefaultRuntimeHashes returns the pinned SHA-256 digest for lid.176.ftz.
func DefaultRuntimeHashes() RuntimeHashes {
	return RuntimeHashes{
		LIDModel: DefaultLIDModelSHA256,
	}
}

// VerifyLIDOnlyDir verifies that rtDir contains lid.176.ftz matching the
// expected SHA-256 digest.
func VerifyLIDOnlyDir(rtDir string, lidHash string) error {
	p := filepath.Join(rtDir, "lid.176.ftz")
	got, err := fileSHA256(p)
	if err != nil {
		return fmt.Errorf("verify lid.176.ftz: %w", err)
	}
	if lidHash == "" || !strings.EqualFold(got, lidHash) {
		return fmt.Errorf("verify lid.176.ftz: sha256 mismatch: got %s, want %s", got, lidHash)
	}
	return nil
}

// CleanupStaleWasmRuntime deletes leftover WASM runtime files downloaded by
// older desktop versions (bergamot-translator.wasm, fasttext_wasm.wasm,
// runtime-meta.json) while keeping lid.176.ftz intact.
func (s *Store) CleanupStaleWasmRuntime() {
	if s == nil {
		return
	}
	rtDir := filepath.Join(s.rootDir, "runtime")
	for _, name := range []string{"bergamot-translator.wasm", "fasttext_wasm.wasm", "runtime-meta.json"} {
		_ = os.Remove(filepath.Join(rtDir, name))
	}
}

type rsRecordsResp struct {
	Data []rsRecord `json:"data"`
}

type rsRecord struct {
	Name       string       `json:"name"`
	Version    string       `json:"version"`
	Attachment rsAttachment `json:"attachment"`
}

type rsAttachment struct {
	Filename string `json:"filename"`
	Hash     string `json:"hash"`
	Size     int64  `json:"size"`
	Location string `json:"location"`
}

// EnsureRuntime ensures lid.176.ftz is downloaded and SHA-256 verified under
// <rootDir>/runtime/. If it is already present on disk (or bundled on mobile),
// it works completely offline.
func (s *Store) EnsureRuntime(ctx context.Context, onProgress ProgressFunc) (RuntimeFiles, error) {
	s.rtLock.Lock()
	defer s.rtLock.Unlock()

	rtDir := filepath.Join(s.rootDir, "runtime")
	lidPath := filepath.Join(rtDir, "lid.176.ftz")

	files := RuntimeFiles{
		LIDModel: "runtime/lid.176.ftz",
	}

	if s.bundledRuntime {
		return files, nil
	}

	if fileNonEmpty(lidPath) {
		return files, nil
	}

	updateBG, endBG := s.beginDownload("runtime")
	defer endBG()

	lidRecs, err := s.fetchRemoteSettingsRecords(ctx, "translations-identification-models")
	if err != nil {
		return RuntimeFiles{}, err
	}

	lidRec, ok := findRSRecord(lidRecs, lidModelRecordName, lidModelRecordVersion)
	if !ok {
		return RuntimeFiles{}, fmt.Errorf("remote settings missing %s %s", lidModelRecordName, lidModelRecordVersion)
	}

	pinnedHash := s.pinnedHashes.LIDModel
	if pinnedHash == "" || !strings.EqualFold(strings.TrimSpace(lidRec.Attachment.Hash), pinnedHash) {
		return RuntimeFiles{}, fmt.Errorf("remote settings hash mismatch for %s %s: got %q, want pinned %q",
			lidRec.Name, lidRec.Version, lidRec.Attachment.Hash, pinnedHash)
	}

	totalBytes := lidRec.Attachment.Size
	if verifyFileSHA256(lidPath, pinnedHash) {
		if onProgress != nil && totalBytes > 0 {
			onProgress(float64(totalBytes), float64(totalBytes))
		}
		return files, nil
	}

	attURL := s.attachmentsBaseURL + strings.TrimLeft(lidRec.Attachment.Location, "/")
	if err := s.downloadRawVerified(ctx, attURL, lidPath, pinnedHash, func(n int64) {
		if totalBytes > 0 {
			updateBG(float64(n), float64(totalBytes))
			if onProgress != nil {
				onProgress(float64(n), float64(totalBytes))
			}
		}
	}); err != nil {
		return RuntimeFiles{}, err
	}
	return files, nil
}

func (s *Store) fetchRemoteSettingsRecords(ctx context.Context, collection string) ([]rsRecord, error) {
	u := fmt.Sprintf("%s/buckets/main/collections/%s/records", s.remoteSettingsURL, collection)
	log.Printf("bergamot: GET %s", u)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("remote settings %s: HTTP %d", collection, resp.StatusCode)
	}
	var out rsRecordsResp
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return out.Data, nil
}

func findRSRecord(records []rsRecord, name, version string) (rsRecord, bool) {
	for _, r := range records {
		if r.Name == name && r.Version == version && r.Attachment.Location != "" {
			return r, true
		}
	}
	return rsRecord{}, false
}
