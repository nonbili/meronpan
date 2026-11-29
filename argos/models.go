package argos

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nonbili/meronpan/bergamot"
)

const (
	// DefaultIndexURL is the official Argos Translate package index URL.
	// Note: argospm-index does not publish package checksums; downloads use
	// HTTPS and record the verified SHA-256 digest on first download (TOFU).
	DefaultIndexURL = "https://raw.githubusercontent.com/argosopentech/argospm-index/main/index.json"

	indexCacheTTL = 24 * time.Hour
)

// ErrUnsupportedLanguage is returned when Argos has no direct or English-pivot
// model pair for the requested source/target language combination.
var ErrUnsupportedLanguage = errors.New("language pair not supported by argos")

type rawIndexEntry struct {
	Code           string   `json:"code"`
	PackageVersion string   `json:"package_version"`
	ArgosVersion   string   `json:"argos_version"`
	FromCode       string   `json:"from_code"`
	FromName       string   `json:"from_name"`
	ToCode         string   `json:"to_code"`
	ToName         string   `json:"to_name"`
	Links          []string `json:"links"`
}

// PackageSpec describes one directional Argos model package from index.json.
type PackageSpec struct {
	PairKey        string   `json:"pairKey"`
	Code           string   `json:"code"`
	PackageVersion string   `json:"packageVersion"`
	SourceLanguage string   `json:"sourceLanguage"`
	TargetLanguage string   `json:"targetLanguage"`
	Links          []string `json:"links"`
}

// InstalledModel describes a downloaded, extracted Argos model on disk.
type InstalledModel struct {
	PairKey        string `json:"pairKey"`
	PackageVersion string `json:"packageVersion"`
	SourceLanguage string `json:"sourceLanguage"`
	TargetLanguage string `json:"targetLanguage"`
	ModelDir       string `json:"modelDir"`
	SPMPath        string `json:"spmPath"`
	SHA256         string `json:"sha256"` // TOFU digest recorded on first download
	License        string `json:"license"`
	SizeBytes      int64  `json:"sizeBytes"`
}

// Index holds parsed Argos package specs keyed by canonical "src-tgt".
type Index struct {
	Pairs map[string]PackageSpec
}

// CanonicalLang normalizes Argos package codes (including "zt" -> "zh-Hant",
// "pb" -> "pt") to the same canonical BCP-47 tags used across Meronpan.
func CanonicalLang(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "zt", "zh-hant", "zh_hant":
		return "zh-Hant"
	case "pb":
		return "pt"
	default:
		return bergamot.CanonicalLang(code)
	}
}

// ParseIndex parses argospm-index/main/index.json, keeping the latest version
// per canonical directional pair.
func ParseIndex(data []byte) (*Index, error) {
	var raw []rawIndexEntry
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse argos index.json: %w", err)
	}
	pairs := make(map[string]PackageSpec, len(raw))
	for _, e := range raw {
		if len(e.Links) == 0 {
			continue
		}
		src := CanonicalLang(e.FromCode)
		tgt := CanonicalLang(e.ToCode)
		if src == "" || tgt == "" || src == tgt {
			continue
		}
		key := src + "-" + tgt
		existing, ok := pairs[key]
		if ok && compareVersions(existing.PackageVersion, e.PackageVersion) >= 0 {
			continue
		}
		pairs[key] = PackageSpec{
			PairKey:        key,
			Code:           e.Code,
			PackageVersion: strings.TrimSpace(e.PackageVersion),
			SourceLanguage: src,
			TargetLanguage: tgt,
			Links:          slices.Clone(e.Links),
		}
	}
	return &Index{Pairs: pairs}, nil
}

func compareVersions(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			_, _ = fmt.Sscanf(pa[i], "%d", &va)
		}
		if i < len(pb) {
			_, _ = fmt.Sscanf(pb[i], "%d", &vb)
		}
		if va != vb {
			if va < vb {
				return -1
			}
			return 1
		}
	}
	return 0
}

// PlanPair returns 1 PackageSpec for a direct pair, or 2 [src->en, en->tgt] for
// an English pivot.
func (idx *Index) PlanPair(src, tgt string) ([]PackageSpec, error) {
	if idx == nil {
		return nil, ErrUnsupportedLanguage
	}
	cSrc := CanonicalLang(src)
	cTgt := CanonicalLang(tgt)
	if cSrc == "" || cTgt == "" {
		return nil, ErrUnsupportedLanguage
	}
	if direct, ok := idx.Pairs[cSrc+"-"+cTgt]; ok {
		return []PackageSpec{direct}, nil
	}
	if cSrc != "en" && cTgt != "en" {
		leg1, ok1 := idx.Pairs[cSrc+"-en"]
		leg2, ok2 := idx.Pairs["en-"+cTgt]
		if ok1 && ok2 {
			return []PackageSpec{leg1, leg2}, nil
		}
	}
	return nil, ErrUnsupportedLanguage
}

// AllPairs returns all available packages sorted by PairKey.
func (idx *Index) AllPairs() []PackageSpec {
	if idx == nil {
		return nil
	}
	out := make([]PackageSpec, 0, len(idx.Pairs))
	for _, p := range idx.Pairs {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b PackageSpec) int {
		return strings.Compare(a.PairKey, b.PairKey)
	})
	return out
}

// ModelStore manages Argos index caching and .argosmodel downloads under
// <StateDir>/argos/models/.
type ModelStore struct {
	rootDir         string
	indexURL        string
	httpClient      *http.Client
	allowHTTPInTest bool

	mu       sync.Mutex
	index    *Index
	pairLock map[string]*sync.Mutex
}

// ModelStoreOptions configures a ModelStore.
type ModelStoreOptions struct {
	StateDir        string
	IndexURL        string
	HTTPClient      *http.Client
	AllowHTTPInTest bool
}

// NewModelStore creates a ModelStore rooted at <opts.StateDir>/argos.
func NewModelStore(opts ModelStoreOptions) *ModelStore {
	idxURL := strings.TrimSpace(opts.IndexURL)
	if idxURL == "" {
		idxURL = DefaultIndexURL
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	return &ModelStore{
		rootDir:         filepath.Join(opts.StateDir, "argos"),
		indexURL:        idxURL,
		httpClient:      client,
		allowHTTPInTest: opts.AllowHTTPInTest,
		pairLock:        make(map[string]*sync.Mutex),
	}
}

func (s *ModelStore) lockForPair(pairKey string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.pairLock[pairKey]
	if !ok {
		m = &sync.Mutex{}
		s.pairLock[pairKey] = m
	}
	return m
}

// Index loads index.json from cache or upstream, falling back to stale cache if offline.
func (s *ModelStore) Index(ctx context.Context) (*Index, error) {
	s.mu.Lock()
	cached := s.index
	s.mu.Unlock()
	if cached != nil {
		return cached, nil
	}

	cachePath := filepath.Join(s.rootDir, "index.json")
	var diskBytes []byte
	if info, err := os.Stat(cachePath); err == nil {
		if b, err := os.ReadFile(cachePath); err == nil && len(b) > 0 {
			diskBytes = b
			if time.Since(info.ModTime()) < indexCacheTTL {
				if idx, err := ParseIndex(b); err == nil {
					s.mu.Lock()
					s.index = idx
					s.mu.Unlock()
					return idx, nil
				}
			}
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.indexURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		if len(diskBytes) > 0 {
			return ParseIndex(diskBytes)
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		if len(diskBytes) > 0 {
			return ParseIndex(diskBytes)
		}
		return nil, fmt.Errorf("fetch argos index: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		if len(diskBytes) > 0 {
			return ParseIndex(diskBytes)
		}
		return nil, err
	}
	idx, err := ParseIndex(body)
	if err != nil {
		if len(diskBytes) > 0 {
			return ParseIndex(diskBytes)
		}
		return nil, err
	}
	_ = writeFileAtomic(cachePath, body, 0o600)
	s.mu.Lock()
	s.index = idx
	s.mu.Unlock()
	return idx, nil
}

// EnsurePair downloads and extracts an .argosmodel package if not already on disk.
// Records the archive's SHA-256 on first download (TOFU) and extracts its license/credits.
func (s *ModelStore) EnsurePair(ctx context.Context, spec PackageSpec, onProgress ProgressFunc) (InstalledModel, error) {
	mu := s.lockForPair(spec.PairKey)
	mu.Lock()
	defer mu.Unlock()

	ver := spec.PackageVersion
	if ver == "" {
		ver = "default"
	}
	pairParent := filepath.Join(s.rootDir, "models", spec.PairKey)
	verDir := filepath.Join(pairParent, ver)

	if installed, ok := s.loadInstalled(verDir); ok {
		return installed, nil
	}

	if err := os.MkdirAll(pairParent, 0o700); err != nil {
		return InstalledModel{}, err
	}

	link, err := s.selectLink(spec.Links)
	if err != nil {
		return InstalledModel{}, err
	}

	tmpZip := filepath.Join(pairParent, ".dl-"+spec.PairKey+".argosmodel")
	defer func() { _ = os.Remove(tmpZip) }()

	archiveSHA, err := s.downloadArchive(ctx, link, tmpZip, onProgress)
	if err != nil {
		return InstalledModel{}, fmt.Errorf("download argos %s: %w", spec.PairKey, err)
	}

	tmpExtract := filepath.Join(pairParent, ".extract-"+ver)
	_ = os.RemoveAll(tmpExtract)
	modelDir, spmPath, license, err := extractArgosModel(tmpZip, tmpExtract)
	if err != nil {
		_ = os.RemoveAll(tmpExtract)
		return InstalledModel{}, fmt.Errorf("extract argos %s: %w", spec.PairKey, err)
	}

	_ = os.RemoveAll(verDir)
	if err := os.Rename(tmpExtract, verDir); err != nil {
		_ = os.RemoveAll(tmpExtract)
		return InstalledModel{}, err
	}

	// Rebase paths after rename into verDir.
	relModel, _ := filepath.Rel(tmpExtract, modelDir)
	relSPM, _ := filepath.Rel(tmpExtract, spmPath)
	installed := InstalledModel{
		PairKey:        spec.PairKey,
		PackageVersion: ver,
		SourceLanguage: spec.SourceLanguage,
		TargetLanguage: spec.TargetLanguage,
		ModelDir:       filepath.Join(verDir, relModel),
		SPMPath:        filepath.Join(verDir, relSPM),
		SHA256:         archiveSHA,
		License:        license,
		SizeBytes:      dirSizeBytes(verDir),
	}
	metaBytes, _ := json.MarshalIndent(installed, "", "  ")
	if err := writeFileAtomic(filepath.Join(verDir, "meta.json"), metaBytes, 0o600); err != nil {
		return InstalledModel{}, err
	}

	// Clean up superseded versions of this pair.
	if entries, err := os.ReadDir(pairParent); err == nil {
		for _, e := range entries {
			if e.IsDir() && e.Name() != ver && !strings.HasPrefix(e.Name(), ".") {
				_ = os.RemoveAll(filepath.Join(pairParent, e.Name()))
			}
		}
	}
	return installed, nil
}

func (s *ModelStore) selectLink(links []string) (string, error) {
	for _, l := range links {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "https://") {
			return l, nil
		}
		if s.allowHTTPInTest && strings.HasPrefix(l, "http://127.0.0.1") {
			return l, nil
		}
	}
	return "", errors.New("no valid HTTPS download link for argos model")
}

func (s *ModelStore) downloadArchive(ctx context.Context, rawURL, destPath string, onProgress ProgressFunc) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	var written int64
	buf := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				return "", werr
			}
			_, _ = hasher.Write(buf[:n])
			written += int64(n)
			if onProgress != nil && resp.ContentLength > 0 {
				onProgress(float64(written), float64(resp.ContentLength))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			return "", rerr
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// extractArgosModel unpacks only the CTranslate2 model/, sentencepiece.model,
// metadata.json, and README.md (skipping stanza/) with zip-slip validation.
func extractArgosModel(zipPath, destDir string) (modelDir, spmPath, license string, err error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", "", "", err
	}
	defer func() { _ = zr.Close() }()

	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", "", "", err
	}
	destAbs, err := filepath.Abs(destDir)
	if err != nil {
		return "", "", "", err
	}

	var readmeText string
	var metaLicense string

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		parts := strings.Split(filepath.ToSlash(f.Name), "/")
		// Strip top-level package dir (e.g. "translate-en_sw-1_11/").
		relParts := parts
		if len(parts) > 1 {
			relParts = parts[1:]
		}
		rel := strings.Join(relParts, "/")
		if rel == "" || strings.HasPrefix(rel, "stanza/") {
			continue
		}

		target := filepath.Join(destAbs, filepath.FromSlash(rel))
		targetAbs, err := filepath.Abs(target)
		if err != nil || !strings.HasPrefix(targetAbs, destAbs+string(os.PathSeparator)) {
			return "", "", "", fmt.Errorf("illegal zip path: %q", f.Name)
		}
		if err := os.MkdirAll(filepath.Dir(targetAbs), 0o700); err != nil {
			return "", "", "", err
		}
		rc, err := f.Open()
		if err != nil {
			return "", "", "", err
		}
		data, rerr := io.ReadAll(rc)
		_ = rc.Close()
		if rerr != nil {
			return "", "", "", rerr
		}
		if err := os.WriteFile(targetAbs, data, 0o600); err != nil {
			return "", "", "", err
		}

		switch rel {
		case "sentencepiece.model", "bpe.model":
			spmPath = targetAbs
		case "README.md":
			readmeText = string(data)
		case "metadata.json":
			var meta struct {
				License string `json:"license"`
			}
			if json.Unmarshal(data, &meta) == nil {
				metaLicense = strings.TrimSpace(meta.License)
			}
		default:
			if strings.HasPrefix(rel, "model/") && modelDir == "" {
				modelDir = filepath.Join(destAbs, "model")
			}
		}
	}

	if modelDir == "" || spmPath == "" {
		return "", "", "", errors.New("argosmodel missing model/ or sentencepiece.model")
	}

	license = extractArgosLicense(metaLicense, readmeText)
	return modelDir, spmPath, license, nil
}

func extractArgosLicense(metaLicense, readme string) string {
	if metaLicense != "" {
		return metaLicense
	}
	lower := strings.ToLower(readme)
	switch {
	case strings.Contains(lower, "cc-by-sa"):
		return "CC-BY-SA (see model README)"
	case strings.Contains(lower, "cc-by"):
		return "CC-BY (see model README)"
	case strings.Contains(lower, "cc0"):
		return "CC0 (see model README)"
	case strings.Contains(lower, "opus"):
		return "Opus / Wiktionary (CC-BY / CC-BY-SA; see model README)"
	default:
		return "Open data (see Argos package README)"
	}
}

func (s *ModelStore) loadInstalled(verDir string) (InstalledModel, bool) {
	raw, err := os.ReadFile(filepath.Join(verDir, "meta.json"))
	if err != nil {
		return InstalledModel{}, false
	}
	var m InstalledModel
	if err := json.Unmarshal(raw, &m); err != nil {
		return InstalledModel{}, false
	}
	if _, err := os.Stat(filepath.Join(m.ModelDir, "model.bin")); err != nil {
		return InstalledModel{}, false
	}
	if _, err := os.Stat(m.SPMPath); err != nil {
		return InstalledModel{}, false
	}
	return m, true
}

// ListDownloadedPairs returns all complete installed Argos pairs on disk.
func (s *ModelStore) ListDownloadedPairs() []InstalledModel {
	modelsDir := filepath.Join(s.rootDir, "models")
	pairEntries, err := os.ReadDir(modelsDir)
	if err != nil {
		return nil
	}
	var out []InstalledModel
	for _, pe := range pairEntries {
		if !pe.IsDir() {
			continue
		}
		verEntries, err := os.ReadDir(filepath.Join(modelsDir, pe.Name()))
		if err != nil {
			continue
		}
		for _, ve := range verEntries {
			if !ve.IsDir() {
				continue
			}
			if m, ok := s.loadInstalled(filepath.Join(modelsDir, pe.Name(), ve.Name())); ok {
				out = append(out, m)
				break
			}
		}
	}
	return out
}

// DeletePair removes all versions of pairKey from disk.
func (s *ModelStore) DeletePair(pairKey string) error {
	if pairKey == "" || strings.Contains(pairKey, "..") || strings.ContainsAny(pairKey, `/\`) {
		return errors.New("invalid pair key")
	}
	mu := s.lockForPair(pairKey)
	mu.Lock()
	defer mu.Unlock()
	return os.RemoveAll(filepath.Join(s.rootDir, "models", pairKey))
}
