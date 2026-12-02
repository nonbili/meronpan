package bergamot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

// Approximate total size of bergamot-translator.wasm + fasttext_wasm.wasm + lid.176.ftz.
const approxRuntimeBytes int64 = 4_960_506 + 875_075 + 938_013

// PairStatus summarizes one downloadable on-device language pair for the GUI.
type PairStatus struct {
	PairKey        string `json:"pairKey"`
	SourceLanguage string `json:"sourceLanguage"`
	TargetLanguage string `json:"targetLanguage"`
	SizeBytes      int64  `json:"sizeBytes"`
	Downloaded     bool   `json:"downloaded"`
	DiskBytes      int64  `json:"diskBytes,omitempty"`
}

// PairsOverview is returned by bergamot.pairs for the Settings manager.
type PairsOverview struct {
	Available         bool         `json:"available"`
	UnavailableReason string       `json:"unavailableReason,omitempty"`
	RuntimeDownloaded bool         `json:"runtimeDownloaded"`
	RuntimeDiskBytes  int64        `json:"runtimeDiskBytes"`
	ModelsDiskBytes   int64        `json:"modelsDiskBytes"`
	TotalDiskBytes    int64        `json:"totalDiskBytes"`
	LoadError         string       `json:"loadError,omitempty"`
	Pairs             []PairStatus `json:"pairs"`
}

// CheckResult reports whether a GUI translation can run immediately or needs
// user-confirmed model download first.
type CheckResult struct {
	Ready            bool         `json:"ready"`
	SourceLanguage   string       `json:"sourceLanguage,omitempty"`
	RuntimeMissing   bool         `json:"runtimeMissing,omitempty"`
	RuntimeSizeBytes int64        `json:"runtimeSizeBytes,omitempty"`
	MissingPairs     []PairStatus `json:"missingPairs,omitempty"`
	TotalBytes       int64        `json:"totalBytes,omitempty"`
	Problem          string       `json:"problem,omitempty"`
}

// RuntimeStatus reports whether all three runtime files exist on disk and their
// combined size in bytes.
func (s *Store) RuntimeStatus() (bool, int64) {
	if s == nil {
		return false, 0
	}
	if s.bundledRuntime {
		return true, 0
	}
	rtDir := filepath.Join(s.rootDir, "runtime")
	names := []string{"bergamot-translator.wasm", "fasttext_wasm.wasm", "lid.176.ftz", "runtime-meta.json"}
	var total int64
	for _, n := range names {
		info, err := os.Stat(filepath.Join(rtDir, n))
		if err != nil || info.IsDir() || info.Size() == 0 {
			return false, 0
		}
		total += info.Size()
	}
	return true, total
}

// IsPairDownloaded reports whether the exact registry version of spec is on disk.
func (s *Store) IsPairDownloaded(spec ModelSpec) (PairFiles, bool) {
	if s == nil {
		return PairFiles{}, false
	}
	return s.loadVerifiedPair(spec.PairKey, spec.VersionKey(), spec.Files.Model.UncompressedHash)
}

// PairsOverview returns all known release pairs and current disk usage.
func (e *Engine) PairsOverview(ctx context.Context) (PairsOverview, error) {
	out := PairsOverview{
		Available:         e.Available(),
		UnavailableReason: e.UnavailableReason(),
		Pairs:             []PairStatus{},
	}
	if e.store == nil {
		return out, nil
	}

	rtOK, rtBytes := e.store.RuntimeStatus()
	out.RuntimeDownloaded = rtOK
	out.RuntimeDiskBytes = rtBytes

	downloaded := make(map[string]PairFiles)
	var modelsDisk int64
	for _, pf := range e.store.ListDownloadedPairs() {
		downloaded[pf.PairKey] = pf
		modelsDisk += pf.SizeBytes
	}
	out.ModelsDiskBytes = modelsDisk
	out.TotalDiskBytes = rtBytes + modelsDisk

	reg, err := e.store.Registry(ctx)
	if err != nil {
		// Offline with no cached models.json yet: report the load error while
		// still surfacing already-downloaded pairs so they remain usable offline.
		out.LoadError = err.Error()
		for _, pf := range downloaded {
			out.Pairs = append(out.Pairs, PairStatus{
				PairKey:        pf.PairKey,
				SourceLanguage: pf.SourceLanguage,
				TargetLanguage: pf.TargetLanguage,
				SizeBytes:      pf.SizeBytes,
				Downloaded:     true,
				DiskBytes:      pf.SizeBytes,
			})
		}
		return out, nil
	}

	for _, spec := range reg.AllPairs() {
		ps := PairStatus{
			PairKey:        spec.PairKey,
			SourceLanguage: spec.SourceLanguage,
			TargetLanguage: spec.TargetLanguage,
			SizeBytes:      spec.Files.Model.UncompressedSize,
		}
		if pf, ok := downloaded[spec.PairKey]; ok &&
			(spec.Files.Model.UncompressedHash == "" || strings.EqualFold(pf.UncompressedHash, spec.Files.Model.UncompressedHash)) {
			ps.Downloaded = true
			ps.DiskBytes = pf.SizeBytes
			if ps.SizeBytes == 0 {
				ps.SizeBytes = pf.SizeBytes
			}
		}
		out.Pairs = append(out.Pairs, ps)
	}
	return out, nil
}

// DownloadPair downloads the runtime (if needed) and the named pair from the registry.
func (e *Engine) DownloadPair(ctx context.Context, pairKey string, onProgress ProgressFunc) error {
	if e.store == nil {
		return errors.New("bergamot store not configured")
	}
	reg, err := e.store.Registry(ctx)
	if err != nil {
		return mapDownloadError(ctx, err)
	}
	spec, ok := reg.Pairs[strings.TrimSpace(pairKey)]
	if !ok {
		return fmt.Errorf("unknown pair %q", pairKey)
	}
	if _, err := e.store.EnsureRuntime(ctx, func(done, total float64) {
		if onProgress != nil && total > 0 {
			onProgress(done*0.2, total)
		}
	}); err != nil {
		return mapDownloadError(ctx, err)
	}
	if _, err := e.store.EnsurePair(ctx, spec, func(done, total float64) {
		if onProgress != nil && total > 0 {
			onProgress(0.2+0.8*(done/total), 1.0)
		}
	}); err != nil {
		return mapDownloadError(ctx, err)
	}
	if onProgress != nil {
		onProgress(1.0, 1.0)
	}
	return nil
}

// DeletePair removes a downloaded pair from disk.
func (e *Engine) DeletePair(pairKey string) error {
	if e.store == nil {
		return errors.New("bergamot store not configured")
	}
	return e.store.DeletePair(pairKey)
}

// CheckTranslation inspects whether translating text -> targetLang on Bergamot
// requires downloading runtime or model files first (used by the GUI to prompt
// with sizes before starting a download).
func (e *Engine) CheckTranslation(ctx context.Context, text, targetLang, knownSourceLang string) CheckResult {
	if !e.Available() {
		return CheckResult{Problem: string(protocol.ProblemAgentNotFound)}
	}
	if e.store == nil {
		return CheckResult{Problem: string(protocol.ProblemFailed)}
	}

	rtOK, _ := e.store.RuntimeStatus()
	if !rtOK {
		// Runtime (WASM + fastText LID) isn't downloaded yet; prompt the user
		// before fetching anything from the network.
		return CheckResult{
			Ready:            false,
			RuntimeMissing:   true,
			RuntimeSizeBytes: approxRuntimeBytes,
			TotalBytes:       approxRuntimeBytes,
		}
	}

	srcLang := CanonicalLang(knownSourceLang)
	if srcLang == "" {
		rtFiles := RuntimeFiles{
			BergamotWasm: "runtime/bergamot-translator.wasm",
			FastTextWasm: "runtime/fasttext_wasm.wasm",
			LIDModel:     "runtime/lid.176.ftz",
		}
		var detected string
		var err error
		if e.native != nil {
			detected, err = e.detectNative(ctx, text, rtFiles)
		} else {
			detected, err = e.detectWithRuntime(ctx, text, RuntimeURLs{
				BergamotWasm: AssetPrefix + rtFiles.BergamotWasm,
				FastTextWasm: AssetPrefix + rtFiles.FastTextWasm,
				LIDModel:     AssetPrefix + rtFiles.LIDModel,
			})
		}
		if err != nil {
			if problem, ok := meronpan.ProblemOf(err); ok {
				return CheckResult{Problem: string(problem)}
			}
			return CheckResult{Problem: string(protocol.ProblemFailed)}
		}
		srcLang = detected
	}
	if SameLanguage(srcLang, targetLang) {
		return CheckResult{Ready: true, SourceLanguage: srcLang}
	}

	reg, err := e.store.Registry(ctx)
	if err != nil {
		if IsOfflineError(err) {
			return CheckResult{SourceLanguage: srcLang, Problem: string(protocol.ProblemOffline)}
		}
		return CheckResult{SourceLanguage: srcLang, Problem: string(protocol.ProblemDownloadFailed)}
	}
	plan, err := reg.PlanPair(srcLang, targetLang)
	if err != nil {
		return CheckResult{SourceLanguage: srcLang, Problem: string(protocol.ProblemUnsupportedLanguage)}
	}

	var missing []PairStatus
	var totalBytes int64
	for _, spec := range plan {
		if _, ok := e.store.IsPairDownloaded(spec); ok {
			continue
		}
		sz := spec.Files.Model.UncompressedSize
		missing = append(missing, PairStatus{
			PairKey:        spec.PairKey,
			SourceLanguage: spec.SourceLanguage,
			TargetLanguage: spec.TargetLanguage,
			SizeBytes:      sz,
			Downloaded:     false,
		})
		totalBytes += sz
	}
	if len(missing) == 0 {
		return CheckResult{Ready: true, SourceLanguage: srcLang}
	}
	return CheckResult{
		Ready:          false,
		SourceLanguage: srcLang,
		MissingPairs:   missing,
		TotalBytes:     totalBytes,
	}
}
