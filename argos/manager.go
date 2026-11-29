package argos

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nonbili/meronpan/bergamot"
)

// EstimatedModelBytes is a typical per-pair Argos model size (~75 MB) used
// before a pair is downloaded (argospm-index does not publish archive sizes).
const EstimatedModelBytes int64 = 75 * 1024 * 1024

// PairStatus describes one Argos language pair for the Settings UI.
type PairStatus struct {
	PairKey        string `json:"pairKey"`
	SourceLanguage string `json:"sourceLanguage"`
	TargetLanguage string `json:"targetLanguage"`
	PackageVersion string `json:"packageVersion"`
	Downloaded     bool   `json:"downloaded"`
	SizeBytes      int64  `json:"sizeBytes"`
	DiskBytes      int64  `json:"diskBytes,omitempty"`
	License        string `json:"license,omitempty"`
	SHA256         string `json:"sha256,omitempty"`
}

// Overview summarizes Argos runtime status, disk usage, and available pairs.
type Overview struct {
	Runtime         RuntimeStatus `json:"runtime"`
	ModelsDiskBytes int64         `json:"modelsDiskBytes"`
	TotalDiskBytes  int64         `json:"totalDiskBytes"`
	LoadError       string        `json:"loadError,omitempty"`
	Pairs           []PairStatus  `json:"pairs"`
}

// CheckResult reports whether Argos supports a translation pair and what would
// need to be downloaded (runtime and/or models) before translating.
type CheckResult struct {
	Supported            bool         `json:"supported"`
	Installed            bool         `json:"installed"`
	Ready                bool         `json:"ready"`
	SourceLanguage       string       `json:"sourceLanguage,omitempty"`
	TargetLanguage       string       `json:"targetLanguage,omitempty"`
	RuntimeDownloadBytes int64        `json:"runtimeDownloadBytes,omitempty"`
	RuntimeDiskBytes     int64        `json:"runtimeDiskBytes,omitempty"`
	MissingPairs         []PairStatus `json:"missingPairs,omitempty"`
	TotalDownloadBytes   int64        `json:"totalDownloadBytes,omitempty"`
}

// Overview returns the current Argos runtime status and language pairs list.
func (e *Engine) Overview(ctx context.Context) (Overview, error) {
	var rt RuntimeStatus
	if e.runtime != nil {
		rt = e.runtime.Status()
	}
	out := Overview{
		Runtime:        rt,
		TotalDiskBytes: rt.DiskBytes,
		Pairs:          []PairStatus{},
	}
	if e.models == nil {
		return out, nil
	}

	downloaded := e.models.ListDownloadedPairs()
	dlByKey := make(map[string]InstalledModel, len(downloaded))
	var modelsDisk int64
	for _, d := range downloaded {
		actualSize := dirSizeBytes(filepath.Dir(d.ModelDir))
		if actualSize > 0 {
			d.SizeBytes = actualSize
		}
		dlByKey[d.PairKey] = d
		modelsDisk += d.SizeBytes
	}
	out.ModelsDiskBytes = modelsDisk
	out.TotalDiskBytes = rt.DiskBytes + modelsDisk

	idx, err := e.models.Index(ctx)
	if err != nil {
		// Offline with no cached index.json yet: report the load error while
		// still surfacing already-downloaded pairs so they remain usable offline.
		out.LoadError = err.Error()
		for _, d := range downloaded {
			out.Pairs = append(out.Pairs, PairStatus{
				PairKey:        d.PairKey,
				SourceLanguage: d.SourceLanguage,
				TargetLanguage: d.TargetLanguage,
				PackageVersion: d.PackageVersion,
				Downloaded:     true,
				SizeBytes:      d.SizeBytes,
				DiskBytes:      d.SizeBytes,
				License:        d.License,
				SHA256:         d.SHA256,
			})
		}
		return out, nil
	}

	for _, spec := range idx.AllPairs() {
		ps := PairStatus{
			PairKey:        spec.PairKey,
			SourceLanguage: spec.SourceLanguage,
			TargetLanguage: spec.TargetLanguage,
			PackageVersion: spec.PackageVersion,
			SizeBytes:      EstimatedModelBytes,
		}
		if d, ok := dlByKey[spec.PairKey]; ok {
			ps.Downloaded = true
			ps.DiskBytes = d.SizeBytes
			ps.SizeBytes = d.SizeBytes
			ps.License = d.License
			ps.SHA256 = d.SHA256
		}
		out.Pairs = append(out.Pairs, ps)
	}
	return out, nil
}

// DownloadPair downloads one Argos language pair by canonical pairKey (e.g. "en-sw").
func (e *Engine) DownloadPair(ctx context.Context, pairKey string, onProgress ProgressFunc) error {
	if e.models == nil {
		return errors.New("argos model store not configured")
	}
	idx, err := e.models.Index(ctx)
	if err != nil {
		return err
	}
	spec, ok := idx.Pairs[strings.TrimSpace(pairKey)]
	if !ok {
		return fmt.Errorf("unknown argos pair %q", pairKey)
	}
	_, err = e.models.EnsurePair(ctx, spec, onProgress)
	return err
}

// DeletePair removes a downloaded Argos language pair from disk.
func (e *Engine) DeletePair(pairKey string) error {
	if e.models == nil {
		return errors.New("argos model store not configured")
	}
	return e.models.DeletePair(pairKey)
}

// CheckTranslation checks whether Argos supports translating text (or knownSourceLang)
// to targetLang and reports whether runtime or model downloads are needed.
func (e *Engine) CheckTranslation(ctx context.Context, text, targetLang, knownSourceLang string) CheckResult {
	var rt RuntimeStatus
	if e.runtime != nil {
		rt = e.runtime.Status()
	}
	res := CheckResult{
		Installed:            rt.Installed,
		TargetLanguage:       CanonicalLang(targetLang),
		RuntimeDownloadBytes: rt.EstimatedDownloadBytes,
		RuntimeDiskBytes:     rt.EstimatedDiskBytes,
	}
	if !rt.Supported || e.models == nil {
		return res
	}

	srcLang := CanonicalLang(knownSourceLang)
	if srcLang == "" && e.detectLang != nil && strings.TrimSpace(text) != "" {
		if detected, err := e.detectLang(ctx, text); err == nil {
			srcLang = CanonicalLang(detected)
		}
	}
	res.SourceLanguage = srcLang
	if srcLang == "" || res.TargetLanguage == "" {
		return res
	}
	if bergamot.SameLanguage(srcLang, res.TargetLanguage) {
		res.Supported = true
		res.Ready = rt.Installed
		return res
	}

	idx, err := e.models.Index(ctx)
	if err != nil {
		return res
	}
	plan, err := idx.PlanPair(srcLang, res.TargetLanguage)
	if err != nil {
		return res
	}
	res.Supported = true

	dlByKey := make(map[string]InstalledModel)
	for _, d := range e.models.ListDownloadedPairs() {
		dlByKey[d.PairKey] = d
	}
	var totalBytes int64
	if !rt.Installed {
		totalBytes += rt.EstimatedDownloadBytes
	}
	for _, spec := range plan {
		if _, ok := dlByKey[spec.PairKey]; ok {
			continue
		}
		res.MissingPairs = append(res.MissingPairs, PairStatus{
			PairKey:        spec.PairKey,
			SourceLanguage: spec.SourceLanguage,
			TargetLanguage: spec.TargetLanguage,
			PackageVersion: spec.PackageVersion,
			SizeBytes:      EstimatedModelBytes,
		})
		totalBytes += EstimatedModelBytes
	}
	res.TotalDownloadBytes = totalBytes
	res.Ready = rt.Installed && len(res.MissingPairs) == 0
	return res
}
