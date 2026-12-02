package bergamot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strings"
)

const (
	// Pinned compatible Remote Settings record versions and expected SHA-256
	// hashes matching our vendored JS glue. A republished Remote Settings record
	// with a different hash is refused so the runtime binaries cannot be swapped.
	bergamotWasmRecordName    = "bergamot-translator"
	bergamotWasmRecordVersion = "3.0"
	DefaultBergamotWasmSHA256 = "a3a89d9ad0a4ed8f27bf3e403701b23f5709816f6376438503f2fa5b0182c2dc"

	fasttextWasmRecordName    = "fasttext-wasm"
	fasttextWasmRecordVersion = "0.1"
	DefaultFastTextWasmSHA256 = "fa3146187eb393d2e3a2d00ac004133e6701136d132ea5124449d54a60358959"

	lidModelRecordName    = "lid.176.ftz"
	lidModelRecordVersion = "1.0"
	DefaultLIDModelSHA256 = "8f3472cfe8738a7b6099e8e999c3cbfae0dcd15696aac7d7738a8039db603e83"
)

// RuntimeHashes pins the expected SHA-256 digests for the downloaded WASM/LID
// runtime artifacts.
type RuntimeHashes struct {
	BergamotWasm string
	FastTextWasm string
	LIDModel     string
}

// DefaultRuntimeHashes returns the pinned SHA-256 digests for the compatible
// Bergamot WASM, fastText WASM, and fastText LID runtime artifacts.
func DefaultRuntimeHashes() RuntimeHashes {
	return RuntimeHashes{
		BergamotWasm: DefaultBergamotWasmSHA256,
		FastTextWasm: DefaultFastTextWasmSHA256,
		LIDModel:     DefaultLIDModelSHA256,
	}
}

// VerifyRuntimeDir verifies that rtDir contains all required Bergamot runtime
// artifacts and that their SHA-256 digests match hashes.
func VerifyRuntimeDir(rtDir string, hashes RuntimeHashes) error {
	checks := []struct {
		name string
		hash string
	}{
		{name: "bergamot-translator.wasm", hash: hashes.BergamotWasm},
		{name: "fasttext_wasm.wasm", hash: hashes.FastTextWasm},
		{name: "lid.176.ftz", hash: hashes.LIDModel},
	}
	for _, c := range checks {
		p := filepath.Join(rtDir, c.name)
		got, err := fileSHA256(p)
		if err != nil {
			return fmt.Errorf("verify %s: %w", c.name, err)
		}
		if c.hash == "" || !strings.EqualFold(got, c.hash) {
			return fmt.Errorf("verify %s: sha256 mismatch: got %s, want %s", c.name, got, c.hash)
		}
	}
	if !fileNonEmpty(filepath.Join(rtDir, "runtime-meta.json")) {
		return fmt.Errorf("verify runtime-meta.json: missing or empty")
	}
	return nil
}

// VerifyLIDOnlyDir verifies that rtDir contains lid.176.ftz matching the
// expected SHA-256 digest (used by mobile native builds that do not bundle WASM).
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

// ProgressFunc reports download or translation progress (completed, total).
type runtimeMeta struct {
	BergamotHash string `json:"bergamotHash"`
	FastTextHash string `json:"fasttextHash"`
	LIDModelHash string `json:"lidModelHash"`
}

// StoreOptions configures a Bergamot model & runtime asset Store.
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

// EnsureRuntime ensures bergamot-translator.wasm, fasttext_wasm.wasm, and
// lid.176.ftz are downloaded and SHA-256 verified under <rootDir>/runtime/.
// If all three files are already present on disk, it works completely offline.
func (s *Store) EnsureRuntime(ctx context.Context, onProgress ProgressFunc) (RuntimeFiles, error) {
	s.rtLock.Lock()
	defer s.rtLock.Unlock()

	rtDir := filepath.Join(s.rootDir, "runtime")
	bgPath := filepath.Join(rtDir, "bergamot-translator.wasm")
	ftPath := filepath.Join(rtDir, "fasttext_wasm.wasm")
	lidPath := filepath.Join(rtDir, "lid.176.ftz")
	metaPath := filepath.Join(rtDir, "runtime-meta.json")

	files := RuntimeFiles{
		BergamotWasm: "runtime/bergamot-translator.wasm",
		FastTextWasm: "runtime/fasttext_wasm.wasm",
		LIDModel:     "runtime/lid.176.ftz",
	}

	if s.bundledRuntime {
		return files, nil
	}

	if fileNonEmpty(bgPath) && fileNonEmpty(ftPath) && fileNonEmpty(lidPath) && fileNonEmpty(metaPath) {
		return files, nil
	}

	updateBG, endBG := s.beginDownload("runtime")
	defer endBG()

	wasmRecs, err := s.fetchRemoteSettingsRecords(ctx, "translations-wasm")
	if err != nil {
		return RuntimeFiles{}, err
	}
	lidRecs, err := s.fetchRemoteSettingsRecords(ctx, "translations-identification-models")
	if err != nil {
		return RuntimeFiles{}, err
	}

	bgRec, ok := findRSRecord(wasmRecs, bergamotWasmRecordName, bergamotWasmRecordVersion)
	if !ok {
		return RuntimeFiles{}, fmt.Errorf("remote settings missing %s %s", bergamotWasmRecordName, bergamotWasmRecordVersion)
	}
	ftRec, ok := findRSRecord(wasmRecs, fasttextWasmRecordName, fasttextWasmRecordVersion)
	if !ok {
		return RuntimeFiles{}, fmt.Errorf("remote settings missing %s %s", fasttextWasmRecordName, fasttextWasmRecordVersion)
	}
	lidRec, ok := findRSRecord(lidRecs, lidModelRecordName, lidModelRecordVersion)
	if !ok {
		return RuntimeFiles{}, fmt.Errorf("remote settings missing %s %s", lidModelRecordName, lidModelRecordVersion)
	}

	type dlItem struct {
		rec        rsRecord
		dest       string
		pinnedHash string
	}
	items := []dlItem{
		{rec: bgRec, dest: bgPath, pinnedHash: s.pinnedHashes.BergamotWasm},
		{rec: ftRec, dest: ftPath, pinnedHash: s.pinnedHashes.FastTextWasm},
		{rec: lidRec, dest: lidPath, pinnedHash: s.pinnedHashes.LIDModel},
	}

	// Refuse any Remote Settings record whose advertised hash does not match our
	// pinned SHA-256 digest before downloading anything.
	for _, it := range items {
		if it.pinnedHash == "" || !strings.EqualFold(strings.TrimSpace(it.rec.Attachment.Hash), it.pinnedHash) {
			return RuntimeFiles{}, fmt.Errorf("remote settings hash mismatch for %s %s: got %q, want pinned %q",
				it.rec.Name, it.rec.Version, it.rec.Attachment.Hash, it.pinnedHash)
		}
	}

	var totalBytes int64
	for _, it := range items {
		totalBytes += it.rec.Attachment.Size
	}
	var doneBytes int64
	for _, it := range items {
		if verifyFileSHA256(it.dest, it.pinnedHash) {
			doneBytes += it.rec.Attachment.Size
			if onProgress != nil && totalBytes > 0 {
				onProgress(float64(doneBytes), float64(totalBytes))
			}
			continue
		}
		attURL := s.attachmentsBaseURL + strings.TrimLeft(it.rec.Attachment.Location, "/")
		baseDone := doneBytes
		if err := s.downloadRawVerified(ctx, attURL, it.dest, it.pinnedHash, func(n int64) {
			if totalBytes > 0 {
				updateBG(float64(baseDone+n), float64(totalBytes))
				if onProgress != nil {
					onProgress(float64(baseDone+n), float64(totalBytes))
				}
			}
		}); err != nil {
			return RuntimeFiles{}, err
		}
		doneBytes += it.rec.Attachment.Size
	}

	metaBytes, _ := json.MarshalIndent(runtimeMeta{
		BergamotHash: bgRec.Attachment.Hash,
		FastTextHash: ftRec.Attachment.Hash,
		LIDModelHash: lidRec.Attachment.Hash,
	}, "", "  ")
	if err := writeFileAtomic(metaPath, metaBytes, 0o600); err != nil {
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

// EnsurePair ensures the translation model, lexical shortlist, and vocab files
// for spec are downloaded, gunzipped, and SHA-256 verified on disk.
// If the exact version (matching uncompressedHash) is already on disk, returns
