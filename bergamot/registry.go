// Package bergamot manages Mozilla Firefox Translations (Bergamot) model
// discovery, downloading, verification, language-pair planning, and the
// Go <-> WebView Web Worker translation bridge.
package bergamot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultModelsBaseURL is the single base URL constant for Mozilla's
	// published translation models and models.json registry.
	DefaultModelsBaseURL = "https://storage.googleapis.com/moz-fx-translations-data--303e-prod-translations-data"

	// DefaultRemoteSettingsBaseURL is Firefox Remote Settings v1 API base URL
	// used to discover the bergamot-translator and fastText WASM/LID artifacts.
	DefaultRemoteSettingsBaseURL = "https://firefox.settings.services.mozilla.com/v1"

	// DefaultAttachmentsBaseURL is the Firefox Remote Settings CDN base URL.
	DefaultAttachmentsBaseURL = "https://firefox-settings-attachments.cdn.mozilla.net/"

	// RegistryCacheTTL controls how long a cached models.json is reused before
	// checking for upstream updates.
	RegistryCacheTTL = 24 * time.Hour
)

// ErrUnsupportedLanguage is returned when no direct or English-pivot model pair
// exists for the requested source/target language combination.
var ErrUnsupportedLanguage = errors.New("language pair not supported by bergamot")

// FileRef references a gzipped model artifact in Mozilla's bucket.
type FileRef struct {
	Path             string `json:"path"`
	UncompressedSize int64  `json:"uncompressedSize,omitempty"`
	UncompressedHash string `json:"uncompressedHash,omitempty"`
}

// ModelFiles holds the artifacts needed to run a single Bergamot language pair.
// Pairs either ship a shared Vocab or separate SrcVocab + TrgVocab.
type ModelFiles struct {
	Model            FileRef  `json:"model"`
	LexicalShortlist FileRef  `json:"lexicalShortlist"`
	Vocab            *FileRef `json:"vocab,omitempty"`
	SrcVocab         *FileRef `json:"srcVocab,omitempty"`
	TrgVocab         *FileRef `json:"trgVocab,omitempty"`
}

// ModelSpec is a single release-quality directional translation model (e.g. en->de).
type ModelSpec struct {
	PairKey        string     `json:"pairKey"`        // canonical "src-tgt" (e.g. "en-de", "en-zh-Hant")
	SourceLanguage string     `json:"sourceLanguage"` // canonical BCP-47 tag
	TargetLanguage string     `json:"targetLanguage"` // canonical BCP-47 tag
	Architecture   string     `json:"architecture"`
	ReleaseStatus  string     `json:"releaseStatus"`
	BaseURL        string     `json:"baseUrl"`
	Files          ModelFiles `json:"files"`
}

// VersionKey returns a short stable identifier derived from the model's sha256 hash.
func (m ModelSpec) VersionKey() string {
	h := strings.ToLower(strings.TrimSpace(m.Files.Model.UncompressedHash))
	if len(h) >= 16 {
		return h[:16]
	}
	if h != "" {
		return h
	}
	return "default"
}

type rawModelsDocument struct {
	Generated string                     `json:"generated"`
	BaseURL   string                     `json:"baseUrl"`
	Models    map[string][]rawModelEntry `json:"models"`
}

type rawModelEntry struct {
	Architecture   string     `json:"architecture"`
	ReleaseStatus  string     `json:"releaseStatus"`
	SourceLanguage string     `json:"sourceLanguage"`
	TargetLanguage string     `json:"targetLanguage"`
	Files          ModelFiles `json:"files"`
}

// Registry holds the parsed release models keyed by canonical "src-tgt".
type Registry struct {
	Generated string
	BaseURL   string
	Pairs     map[string]ModelSpec
}

// CanonicalLang maps Mozilla registry language codes (e.g. "zh_hant", "zh", "en-US")
// to canonical BCP-47 tags used by Meronpan ("zh-Hant", "zh-Hans", "en").
func CanonicalLang(tag string) string {
	t := strings.TrimSpace(strings.ReplaceAll(tag, "_", "-"))
	if t == "" {
		return ""
	}
	lower := strings.ToLower(t)
	switch lower {
	case "zh-hant", "zh-tw", "zh-hk", "zh-mo":
		return "zh-Hant"
	case "zh", "zh-hans", "zh-cn", "zh-sg":
		return "zh-Hans"
	case "nb", "no":
		return "nb"
	case "pt-br", "pt-pt":
		return "pt"
	}
	// Strip region subtags for standard 2/3-letter base languages (e.g. en-US -> en).
	if base, _, ok := strings.Cut(lower, "-"); ok && base != "" {
		return base
	}
	return lower
}

// SameLanguage reports whether two language tags resolve to the same canonical language.
func SameLanguage(a, b string) bool {
	ca, cb := CanonicalLang(a), CanonicalLang(b)
	return ca != "" && ca == cb
}

// ParseRegistry parses Mozilla's models.json document using the current
// platform's selection policy (desktop vs mobile).
func ParseRegistry(data []byte, fallbackBaseURL string) (*Registry, error) {
	return parseRegistryWithPolicy(data, fallbackBaseURL, preferMobileModels)
}

// ParseRegistryForPlatform parses Mozilla's models.json document with explicit
// desktop (preferMobile=false) or mobile (preferMobile=true) selection rules.
//
// Desktop accepts "Release" and "Release Desktop" (preferring "Release Desktop").
// Mobile also accepts "Release Android" and prefers base-memory over base when
// both exist (e.g. zh-en 44 MB mobile vs 60 MB desktop).
func ParseRegistryForPlatform(data []byte, fallbackBaseURL string, preferMobile bool) (*Registry, error) {
	return parseRegistryWithPolicy(data, fallbackBaseURL, preferMobile)
}

func parseRegistryWithPolicy(data []byte, fallbackBaseURL string, preferMobile bool) (*Registry, error) {
	var raw rawModelsDocument
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse models.json: %w", err)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(raw.BaseURL), "/")
	if baseURL == "" {
		baseURL = strings.TrimRight(strings.TrimSpace(fallbackBaseURL), "/")
	}
	if baseURL == "" {
		baseURL = DefaultModelsBaseURL
	}

	pairs := make(map[string]ModelSpec, len(raw.Models))
	for _, entries := range raw.Models {
		var best *rawModelEntry
		for i := range entries {
			e := &entries[i]
			if !isAcceptedReleaseStatus(e.ReleaseStatus, preferMobile) {
				continue
			}
			if !hasRequiredModelFiles(e.Files) {
				continue
			}
			if best == nil || isBetterModelEntry(e.ReleaseStatus, e.Architecture, best.ReleaseStatus, best.Architecture, preferMobile) {
				best = e
			}
		}
		if best == nil {
			continue
		}
		src := CanonicalLang(best.SourceLanguage)
		tgt := CanonicalLang(best.TargetLanguage)
		if src == "" || tgt == "" || src == tgt {
			continue
		}
		key := src + "-" + tgt
		if existing, exists := pairs[key]; exists && !isBetterModelEntry(best.ReleaseStatus, best.Architecture, existing.ReleaseStatus, existing.Architecture, preferMobile) {
			continue
		}
		pairs[key] = ModelSpec{
			PairKey:        key,
			SourceLanguage: src,
			TargetLanguage: tgt,
			Architecture:   best.Architecture,
			ReleaseStatus:  best.ReleaseStatus,
			BaseURL:        baseURL,
			Files:          best.Files,
		}
	}

	return &Registry{
		Generated: raw.Generated,
		BaseURL:   baseURL,
		Pairs:     pairs,
	}, nil
}

func isAcceptedReleaseStatus(status string, preferMobile bool) bool {
	if status == "Release" || status == "Release Desktop" {
		return true
	}
	return preferMobile && status == "Release Android"
}

func mobileModelRank(status, arch string) (int, int) {
	archRank := 0
	switch arch {
	case "base-memory":
		archRank = 3
	case "tiny":
		archRank = 2
	case "base":
		archRank = 1
	}
	statusRank := 0
	switch status {
	case "Release Android":
		statusRank = 3
	case "Release":
		statusRank = 2
	case "Release Desktop":
		statusRank = 1
	}
	return archRank, statusRank
}

func isBetterModelEntry(candStatus, candArch, curStatus, curArch string, preferMobile bool) bool {
	if !preferMobile {
		return candStatus == "Release Desktop" && curStatus != "Release Desktop"
	}
	ca, cs := mobileModelRank(candStatus, candArch)
	ba, bs := mobileModelRank(curStatus, curArch)
	if ca != ba {
		return ca > ba
	}
	return cs > bs
}

func hasRequiredModelFiles(f ModelFiles) bool {
	if strings.TrimSpace(f.Model.Path) == "" || strings.TrimSpace(f.LexicalShortlist.Path) == "" {
		return false
	}
	hasShared := f.Vocab != nil && strings.TrimSpace(f.Vocab.Path) != ""
	hasSplit := f.SrcVocab != nil && strings.TrimSpace(f.SrcVocab.Path) != "" &&
		f.TrgVocab != nil && strings.TrimSpace(f.TrgVocab.Path) != ""
	return hasShared || hasSplit
}

// PlanPair returns 1 model spec for a direct pair, or 2 model specs
// [src->en, en->tgt] for a pivot through English.
func (r *Registry) PlanPair(src, tgt string) ([]ModelSpec, error) {
	if r == nil {
		return nil, ErrUnsupportedLanguage
	}
	cSrc := CanonicalLang(src)
	cTgt := CanonicalLang(tgt)
	if cSrc == "" || cTgt == "" {
		return nil, ErrUnsupportedLanguage
	}
	if direct, ok := r.Pairs[cSrc+"-"+cTgt]; ok {
		return []ModelSpec{direct}, nil
	}
	if cSrc != "en" && cTgt != "en" {
		leg1, ok1 := r.Pairs[cSrc+"-en"]
		leg2, ok2 := r.Pairs["en-"+cTgt]
		if ok1 && ok2 {
			return []ModelSpec{leg1, leg2}, nil
		}
	}
	return nil, ErrUnsupportedLanguage
}

// SupportsTarget reports whether any model can translate into tgt (direct or via English).
func (r *Registry) SupportsTarget(tgt string) bool {
	if r == nil {
		return false
	}
	cTgt := CanonicalLang(tgt)
	if cTgt == "" {
		return false
	}
	for _, spec := range r.Pairs {
		if spec.TargetLanguage == cTgt {
			return true
		}
	}
	return false
}

// SupportedTargetLanguages returns the sorted list of canonical BCP-47 target
// language tags supported by the registry.
func (r *Registry) SupportedTargetLanguages() []string {
	if r == nil {
		return nil
	}
	seen := make(map[string]struct{})
	for _, spec := range r.Pairs {
		seen[spec.TargetLanguage] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for tag := range seen {
		out = append(out, tag)
	}
	sort.Strings(out)
	return out
}

// AllPairs returns all release pairs sorted by PairKey.
func (r *Registry) AllPairs() []ModelSpec {
	if r == nil {
		return nil
	}
	out := make([]ModelSpec, 0, len(r.Pairs))
	for _, spec := range r.Pairs {
		out = append(out, spec)
	}
	slices.SortFunc(out, func(a, b ModelSpec) int {
		return strings.Compare(a.PairKey, b.PairKey)
	})
	return out
}

// FetchAndCacheRegistry loads models.json from disk cache if fresh, or fetches
// it from modelsBaseURL/db/models.json and atomically caches it. If offline
// and a stale cache exists on disk, the cached registry is returned cleanly.
func FetchAndCacheRegistry(ctx context.Context, client *http.Client, baseURL, cachePath string, maxAge time.Duration) (*Registry, error) {
	if baseURL == "" {
		baseURL = DefaultModelsBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")

	var cachedBytes []byte
	var cacheFresh bool
	if cachePath != "" {
		if info, err := os.Stat(cachePath); err == nil {
			if data, err := os.ReadFile(cachePath); err == nil && len(data) > 0 {
				cachedBytes = data
				if maxAge > 0 && time.Since(info.ModTime()) < maxAge {
					cacheFresh = true
				}
			}
		}
	}
	if cacheFresh {
		if reg, err := ParseRegistry(cachedBytes, baseURL); err == nil {
			return reg, nil
		}
	}

	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	modelsURL := baseURL + "/db/models.json"
	log.Printf("bergamot: GET %s", modelsURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		if len(cachedBytes) > 0 {
			return ParseRegistry(cachedBytes, baseURL)
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		if len(cachedBytes) > 0 {
			return ParseRegistry(cachedBytes, baseURL)
		}
		return nil, fmt.Errorf("fetch models.json: HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		if len(cachedBytes) > 0 {
			return ParseRegistry(cachedBytes, baseURL)
		}
		return nil, err
	}
	reg, err := ParseRegistry(body, baseURL)
	if err != nil {
		if len(cachedBytes) > 0 {
			return ParseRegistry(cachedBytes, baseURL)
		}
		return nil, err
	}
	if cachePath != "" {
		_ = writeFileAtomic(cachePath, body, 0o600)
	}
	return reg, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	return nil
}
