package bergamot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type ProgressFunc func(progress, total float64)

// DownloadLifecycle keeps mobile OSes from suspending or killing the app
// while runtime or model artifacts are downloading.
type DownloadLifecycle interface {
	Begin(label string) (update func(progress, total float64), end func())
}

// RuntimeFiles holds relative asset paths (served via /bergamot-assets/<rel>)
// for the verified Bergamot WASM + fastText WASM + LID model on disk.
type RuntimeFiles struct {
	BergamotWasm string `json:"bergamotWasm"`
	FastTextWasm string `json:"fasttextWasm"`
	LIDModel     string `json:"lidModel"`
}

// PairFiles holds relative asset paths for a downloaded, verified model pair.
type PairFiles struct {
	PairKey          string `json:"pairKey"`
	SourceLanguage   string `json:"sourceLanguage"`
	TargetLanguage   string `json:"targetLanguage"`
	Architecture     string `json:"architecture"`
	VersionKey       string `json:"versionKey"`
	UncompressedHash string `json:"uncompressedHash"`
	SizeBytes        int64  `json:"sizeBytes"`
	Model            string `json:"model"`
	LexicalShortlist string `json:"lexicalShortlist"`
	Vocab            string `json:"vocab,omitempty"`
	SrcVocab         string `json:"srcVocab,omitempty"`
	TrgVocab         string `json:"trgVocab,omitempty"`
}

type pairMeta struct {
	PairKey          string `json:"pairKey"`
	SourceLanguage   string `json:"sourceLanguage"`
	TargetLanguage   string `json:"targetLanguage"`
	Architecture     string `json:"architecture"`
	UncompressedHash string `json:"uncompressedHash"`
	SizeBytes        int64  `json:"sizeBytes"`
	HasSplitVocab    bool   `json:"hasSplitVocab"`
}

type StoreOptions struct {
	StateDir            string
	ModelsBaseURL       string
	RemoteSettingsURL   string
	AttachmentsBaseURL  string
	HTTPClient          *http.Client
	RegistryCacheMaxAge time.Duration
	// PinnedRuntimeHashes overrides the default pinned SHA-256 digests (for tests).
	PinnedRuntimeHashes *RuntimeHashes
	// DownloadLifecycle optionally wraps network downloads (e.g. Android foreground
	// service or iOS UIApplication background task).
	DownloadLifecycle DownloadLifecycle
	// BundledRuntime indicates the WASM/LID runtime is shipped inside the app
	// bundle (mobile builds) so EnsureRuntime never downloads executable code.
	BundledRuntime bool
	// BundledRuntimeDir optionally points to the on-disk directory containing
	// the bundled runtime files (e.g. iOS .app/bergamot-runtime) so AssetHandler
	// serves /bergamot-assets/runtime/* directly from the app bundle.
	BundledRuntimeDir string
}

// Store manages downloading, verifying, caching, and serving Bergamot models
// and WASM runtime artifacts under <StateDir>/bergamot/.
type Store struct {
	rootDir            string
	modelsBaseURL      string
	remoteSettingsURL  string
	attachmentsBaseURL string
	httpClient         *http.Client
	cacheMaxAge        time.Duration
	pinnedHashes       RuntimeHashes
	downloadLifecycle  DownloadLifecycle
	bundledRuntime     bool
	bundledRuntimeDir  string

	mu       sync.Mutex
	registry *Registry
	pairLock map[string]*sync.Mutex
	rtLock   sync.Mutex
}

// NewStore creates a Store rooted at <opts.StateDir>/bergamot.
func NewStore(opts StoreOptions) *Store {
	modelsBase := strings.TrimRight(strings.TrimSpace(opts.ModelsBaseURL), "/")
	if modelsBase == "" {
		modelsBase = DefaultModelsBaseURL
	}
	rsBase := strings.TrimRight(strings.TrimSpace(opts.RemoteSettingsURL), "/")
	if rsBase == "" {
		rsBase = DefaultRemoteSettingsBaseURL
	}
	attBase := strings.TrimRight(strings.TrimSpace(opts.AttachmentsBaseURL), "/") + "/"
	if strings.TrimSpace(opts.AttachmentsBaseURL) == "" {
		attBase = DefaultAttachmentsBaseURL
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Minute}
	}
	maxAge := opts.RegistryCacheMaxAge
	if maxAge <= 0 {
		maxAge = RegistryCacheTTL
	}
	pinned := RuntimeHashes{
		BergamotWasm: DefaultBergamotWasmSHA256,
		FastTextWasm: DefaultFastTextWasmSHA256,
		LIDModel:     DefaultLIDModelSHA256,
	}
	if opts.PinnedRuntimeHashes != nil {
		pinned = *opts.PinnedRuntimeHashes
	}
	return &Store{
		rootDir:            filepath.Join(opts.StateDir, "bergamot"),
		modelsBaseURL:      modelsBase,
		remoteSettingsURL:  rsBase,
		attachmentsBaseURL: attBase,
		httpClient:         httpClient,
		cacheMaxAge:        maxAge,
		pinnedHashes:       pinned,
		downloadLifecycle:  opts.DownloadLifecycle,
		bundledRuntime:     opts.BundledRuntime || strings.TrimSpace(opts.BundledRuntimeDir) != "",
		bundledRuntimeDir:  strings.TrimSpace(opts.BundledRuntimeDir),
		pairLock:           make(map[string]*sync.Mutex),
	}
}

// BundledRuntimeDir returns the optional on-disk directory containing bundled
// runtime assets (non-empty on iOS where the runtime lives in the .app bundle).
func (s *Store) BundledRuntimeDir() string {
	return s.bundledRuntimeDir
}

func (s *Store) beginDownload(label string) (update func(progress, total float64), end func()) {
	if s.downloadLifecycle == nil {
		return func(float64, float64) {}, func() {}
	}
	update, end = s.downloadLifecycle.Begin(label)
	if update == nil {
		update = func(float64, float64) {}
	}
	if end == nil {
		end = func() {}
	}
	return update, end
}

// RootDir returns the directory containing all Bergamot artifacts.
func (s *Store) RootDir() string {
	return s.rootDir
}

func (s *Store) lockForPair(pairKey string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.pairLock[pairKey]
	if !ok {
		m = &sync.Mutex{}
		s.pairLock[pairKey] = m
	}
	return m
}

// Registry returns the cached or freshly fetched Mozilla model registry.
func (s *Store) Registry(ctx context.Context) (*Registry, error) {
	s.mu.Lock()
	cached := s.registry
	s.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	reg, err := FetchAndCacheRegistry(ctx, s.httpClient, s.modelsBaseURL, filepath.Join(s.rootDir, "models.json"), s.cacheMaxAge)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.registry = reg
	s.mu.Unlock()
	return reg, nil
}

// RefreshRegistry forces a re-fetch of models.json (falling back to cache if offline).
func (s *Store) RefreshRegistry(ctx context.Context) (*Registry, error) {
	reg, err := FetchAndCacheRegistry(ctx, s.httpClient, s.modelsBaseURL, filepath.Join(s.rootDir, "models.json"), 0)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.registry = reg
	s.mu.Unlock()
	return reg, nil
}

// immediately (works offline). Superseded versions of the same pair are cleaned up.
func (s *Store) EnsurePair(ctx context.Context, spec ModelSpec, onProgress ProgressFunc) (PairFiles, error) {
	pairMu := s.lockForPair(spec.PairKey)
	pairMu.Lock()
	defer pairMu.Unlock()

	verKey := spec.VersionKey()
	pairParent := filepath.Join(s.rootDir, "pairs", spec.PairKey)
	verDir := filepath.Join(pairParent, verKey)

	if pf, ok := s.loadVerifiedPair(spec.PairKey, verKey, spec.Files.Model.UncompressedHash); ok {
		return pf, nil
	}

	if err := os.MkdirAll(verDir, 0o700); err != nil {
		return PairFiles{}, err
	}

	updateBG, endBG := s.beginDownload(spec.PairKey)
	defer endBG()

	baseURL := strings.TrimRight(spec.BaseURL, "/")
	if baseURL == "" {
		baseURL = s.modelsBaseURL
	}

	type artifact struct {
		ref      FileRef
		filename string
		hash     string
	}
	artifacts := []artifact{
		{ref: spec.Files.Model, filename: "model.bin", hash: spec.Files.Model.UncompressedHash},
		{ref: spec.Files.LexicalShortlist, filename: "lex.bin"},
	}
	splitVocab := false
	if spec.Files.Vocab != nil && spec.Files.Vocab.Path != "" {
		artifacts = append(artifacts, artifact{ref: *spec.Files.Vocab, filename: "vocab.spm"})
	} else {
		splitVocab = true
		artifacts = append(artifacts,
			artifact{ref: *spec.Files.SrcVocab, filename: "srcvocab.spm"},
			artifact{ref: *spec.Files.TrgVocab, filename: "trgvocab.spm"},
		)
	}

	expectedTotal := spec.Files.Model.UncompressedSize
	if expectedTotal <= 0 {
		expectedTotal = 1
	}

	var totalDiskBytes int64
	for i, art := range artifacts {
		dest := filepath.Join(verDir, art.filename)
		if info, statErr := os.Stat(dest); statErr == nil && !info.IsDir() && info.Size() > 0 {
			if art.hash == "" || verifyFileSHA256(dest, art.hash) {
				totalDiskBytes += info.Size()
				if i == 0 {
					updateBG(float64(expectedTotal), float64(expectedTotal))
					if onProgress != nil {
						onProgress(float64(expectedTotal), float64(expectedTotal))
					}
				}
				continue
			}
		}
		artURL := baseURL + "/" + strings.TrimLeft(art.ref.Path, "/")
		var written int64
		var err error
		if i == 0 {
			written, err = s.downloadGunzipVerified(ctx, artURL, dest, art.hash, func(done, total int64) {
				denom := total
				if denom <= 0 {
					denom = expectedTotal
				}
				cur := done
				if cur > denom {
					cur = denom
				}
				updateBG(float64(cur), float64(denom))
				if onProgress != nil {
					onProgress(float64(cur), float64(denom))
				}
			})
		} else {
			written, err = s.downloadGunzipVerified(ctx, artURL, dest, art.hash, nil)
		}
		if err != nil {
			return PairFiles{}, fmt.Errorf("download %s (%s): %w", spec.PairKey, art.filename, err)
		}
		totalDiskBytes += written
	}

	meta := pairMeta{
		PairKey:          spec.PairKey,
		SourceLanguage:   spec.SourceLanguage,
		TargetLanguage:   spec.TargetLanguage,
		Architecture:     spec.Architecture,
		UncompressedHash: spec.Files.Model.UncompressedHash,
		SizeBytes:        totalDiskBytes,
		HasSplitVocab:    splitVocab,
	}
	metaBytes, _ := json.MarshalIndent(meta, "", "  ")
	if err := writeFileAtomic(filepath.Join(verDir, "meta.json"), metaBytes, 0o600); err != nil {
		return PairFiles{}, err
	}

	// Clean up superseded versions of this pair.
	if entries, err := os.ReadDir(pairParent); err == nil {
		for _, e := range entries {
			if e.IsDir() && e.Name() != verKey {
				_ = os.RemoveAll(filepath.Join(pairParent, e.Name()))
			}
		}
	}

	if onProgress != nil {
		onProgress(float64(expectedTotal), float64(expectedTotal))
	}

	return buildPairFiles(meta, verKey), nil
}

func (s *Store) loadVerifiedPair(pairKey, verKey, expectedHash string) (PairFiles, bool) {
	verDir := filepath.Join(s.rootDir, "pairs", pairKey, verKey)
	raw, err := os.ReadFile(filepath.Join(verDir, "meta.json"))
	if err != nil {
		return PairFiles{}, false
	}
	var meta pairMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return PairFiles{}, false
	}
	if expectedHash != "" && !strings.EqualFold(meta.UncompressedHash, expectedHash) {
		return PairFiles{}, false
	}
	if !fileNonEmpty(filepath.Join(verDir, "model.bin")) || !fileNonEmpty(filepath.Join(verDir, "lex.bin")) {
		return PairFiles{}, false
	}
	if meta.HasSplitVocab {
		if !fileNonEmpty(filepath.Join(verDir, "srcvocab.spm")) || !fileNonEmpty(filepath.Join(verDir, "trgvocab.spm")) {
			return PairFiles{}, false
		}
	} else if !fileNonEmpty(filepath.Join(verDir, "vocab.spm")) {
		return PairFiles{}, false
	}
	return buildPairFiles(meta, verKey), true
}

func buildPairFiles(meta pairMeta, verKey string) PairFiles {
	prefix := fmt.Sprintf("pairs/%s/%s/", meta.PairKey, verKey)
	pf := PairFiles{
		PairKey:          meta.PairKey,
		SourceLanguage:   meta.SourceLanguage,
		TargetLanguage:   meta.TargetLanguage,
		Architecture:     meta.Architecture,
		VersionKey:       verKey,
		UncompressedHash: meta.UncompressedHash,
		SizeBytes:        meta.SizeBytes,
		Model:            prefix + "model.bin",
		LexicalShortlist: prefix + "lex.bin",
	}
	if meta.HasSplitVocab {
		pf.SrcVocab = prefix + "srcvocab.spm"
		pf.TrgVocab = prefix + "trgvocab.spm"
	} else {
		pf.Vocab = prefix + "vocab.spm"
	}
	return pf
}

// ListDownloadedPairs returns all complete downloaded pairs currently on disk.
func (s *Store) ListDownloadedPairs() []PairFiles {
	pairsDir := filepath.Join(s.rootDir, "pairs")
	pairEntries, err := os.ReadDir(pairsDir)
	if err != nil {
		return nil
	}
	var out []PairFiles
	for _, pe := range pairEntries {
		if !pe.IsDir() {
			continue
		}
		verEntries, err := os.ReadDir(filepath.Join(pairsDir, pe.Name()))
		if err != nil {
			continue
		}
		for _, ve := range verEntries {
			if !ve.IsDir() {
				continue
			}
			if pf, ok := s.loadVerifiedPair(pe.Name(), ve.Name(), ""); ok {
				out = append(out, pf)
				break
			}
		}
	}
	return out
}

// DeletePair removes all downloaded versions of pairKey from disk.
func (s *Store) DeletePair(pairKey string) error {
	if pairKey == "" || strings.Contains(pairKey, "..") || strings.ContainsAny(pairKey, `/\`) {
		return errors.New("invalid pair key")
	}
	pairMu := s.lockForPair(pairKey)
	pairMu.Lock()
	defer pairMu.Unlock()
	return os.RemoveAll(filepath.Join(s.rootDir, "pairs", pairKey))
}
