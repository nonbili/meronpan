package argos

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

func TestWorkerProtocolTranslateCancelAndIdle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sh fake worker")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available for fake worker test")
	}

	// Pre-populate fake installed runtime + en-sw model on disk.
	stateDir := t.TempDir()
	mgr := NewRuntimeManager(RuntimeOptions{StateDir: stateDir})
	pyPath := mgr.VenvPythonPath()
	_ = os.MkdirAll(filepath.Dir(pyPath), 0o700)
	_ = os.WriteFile(pyPath, []byte("#!/bin/sh\n"), 0o700)
	_ = os.MkdirAll(mgr.RootDir(), 0o700)
	metaBytes, _ := json.Marshal(runtimeMeta{
		PythonTag:        PinnedPythonReleaseTag,
		PythonVersion:    PinnedPythonVersion,
		RequirementsHash: sha256Hex(pinnedRequirementsTXT),
		InstalledAt:      time.Now().UTC().Format(time.RFC3339),
	})
	_ = os.WriteFile(filepath.Join(mgr.RootDir(), "runtime-meta.json"), metaBytes, 0o600)

	store := NewModelStore(ModelStoreOptions{StateDir: stateDir})
	indexJSON := `[{"code":"translate-en_sw","package_version":"1.11","argos_version":"1.11","from_code":"en","to_code":"sw","links":["https://example.invalid/en_sw.argosmodel"]}]`
	_ = os.WriteFile(filepath.Join(mgr.RootDir(), "index.json"), []byte(indexJSON), 0o600)
	verDir := filepath.Join(mgr.RootDir(), "models", "en-sw", "1.11")
	_ = os.MkdirAll(filepath.Join(verDir, "model"), 0o700)
	_ = os.WriteFile(filepath.Join(verDir, "model", "model.bin"), []byte("m"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "sentencepiece.model"), []byte("s"), 0o600)
	instMeta, _ := json.Marshal(InstalledModel{
		PairKey:        "en-sw",
		PackageVersion: "1.11",
		SourceLanguage: "en",
		TargetLanguage: "sw",
		ModelDir:       filepath.Join(verDir, "model"),
		SPMPath:        filepath.Join(verDir, "sentencepiece.model"),
		SHA256:         "abc",
		SizeBytes:      2,
	})
	_ = os.WriteFile(filepath.Join(verDir, "meta.json"), instMeta, 0o600)

	// Fake JSONL worker script in python3 (no third-party packages needed).
	workerScript := filepath.Join(t.TempDir(), "fake_worker.py")
	scriptBody := `import json, sys, time
for line in sys.stdin:
    req = json.loads(line)
    if req.get("type") == "ping":
        print(json.dumps({"id": req["id"], "ok": True}), flush=True)
    elif req.get("type") == "translate":
        segs = req.get("segments", [])
        if any("SLOW" in s for s in segs):
            time.sleep(10)
        out = [("" if s == "" else "SW:" + s) for s in segs]
        print(json.dumps({"id": req["id"], "ok": True, "segments": out}), flush=True)
`
	if err := os.WriteFile(workerScript, []byte(scriptBody), 0o600); err != nil {
		t.Fatalf("write fake worker: %v", err)
	}

	eng := NewEngine(EngineOptions{
		Runtime: mgr,
		Models:  store,
		DetectLanguage: func(_ context.Context, text string) (string, error) {
			if strings.Contains(text, "???") {
				return "", &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
			}
			return "en", nil
		},
		IdleTimeout: 120 * time.Millisecond,
		WorkerCommand: func() (string, []string) {
			return "python3", []string{"-u", workerScript}
		},
	})
	defer func() { _ = eng.Close() }()

	if !eng.Available() {
		t.Fatalf("expected eng.Available() == true")
	}

	// 1. Happy path preserves paragraph breaks.
	res, err := eng.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           "Hello world\n\nSecond paragraph.",
		TargetLanguage: "sw",
	}, nil)
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if res.Backend != BackendID || res.SourceLanguage != "en" || res.Text != "SW:Hello world\n\nSW:Second paragraph." {
		t.Fatalf("unexpected translate result: %+v", res)
	}

	// 2. Idle timeout shuts down worker automatically.
	time.Sleep(250 * time.Millisecond)
	eng.procMu.Lock()
	runningAfterIdle := eng.cmd != nil
	eng.procMu.Unlock()
	if runningAfterIdle {
		t.Fatalf("expected worker to be shut down after IdleTimeout")
	}

	// 3. Cancellation kills the in-flight worker promptly and returns context.Canceled.
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err = eng.Translate(ctx, meronpan.TranslateRequest{
		Text:           "SLOW request",
		TargetLanguage: "sw",
	}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("cancellation took too long: %v", elapsed)
	}

	// 4. Subsequent request restarts worker cleanly.
	res2, err := eng.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           "Recovered",
		TargetLanguage: "sw",
	}, nil)
	if err != nil || res2.Text != "SW:Recovered" {
		t.Fatalf("expected clean worker restart after cancel, got %+v err=%v", res2, err)
	}
}

func TestOverviewCheckTranslationAndStopWorker(t *testing.T) {
	stateDir := t.TempDir()
	mgr := NewRuntimeManager(RuntimeOptions{StateDir: stateDir, Platform: "linux/amd64"})
	store := NewModelStore(ModelStoreOptions{StateDir: stateDir})

	indexJSON := `[
		{"code":"translate-en_sw","package_version":"1.11","argos_version":"1.11","from_code":"en","to_code":"sw","links":["https://example.invalid/en_sw.argosmodel"]},
		{"code":"translate-sw_en","package_version":"1.11","argos_version":"1.11","from_code":"sw","to_code":"en","links":["https://example.invalid/sw_en.argosmodel"]}
	]`
	_ = os.MkdirAll(mgr.RootDir(), 0o700)
	_ = os.WriteFile(filepath.Join(mgr.RootDir(), "index.json"), []byte(indexJSON), 0o600)

	eng := NewEngine(EngineOptions{
		Runtime: mgr,
		Models:  store,
		DetectLanguage: func(_ context.Context, _ string) (string, error) {
			return "en", nil
		},
	})
	defer func() { _ = eng.Close() }()

	// 1. Overview before install reports platform sizes and pairs.
	ov, err := eng.Overview(t.Context())
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	if ov.Runtime.Installed || !ov.Runtime.Supported || ov.Runtime.EstimatedDownloadBytes <= 0 || ov.Runtime.EstimatedDiskBytes <= 0 {
		t.Fatalf("unexpected pre-install runtime status: %+v", ov.Runtime)
	}
	if len(ov.Pairs) != 2 {
		t.Fatalf("expected 2 pairs in overview, got %d", len(ov.Pairs))
	}

	// 2. CheckTranslation for en->sw when not installed reports supported=true, installed=false, missing en-sw.
	chk := eng.CheckTranslation(t.Context(), "Hello", "sw", "en")
	if !chk.Supported || chk.Installed || chk.Ready || len(chk.MissingPairs) != 1 || chk.MissingPairs[0].PairKey != "en-sw" {
		t.Fatalf("unexpected CheckTranslation(en->sw): %+v", chk)
	}
	if chk.RuntimeDownloadBytes != ov.Runtime.EstimatedDownloadBytes || chk.RuntimeDiskBytes != ov.Runtime.EstimatedDiskBytes {
		t.Fatalf("expected CheckTranslation sizes to match runtime status, got %+v", chk)
	}

	// 3. Unsupported pair reports supported=false.
	chkUnsup := eng.CheckTranslation(t.Context(), "Bonjour", "ja", "fr")
	if chkUnsup.Supported {
		t.Fatalf("expected fr->ja unsupported, got %+v", chkUnsup)
	}

	// 4. StopWorker does not permanently close the engine.
	eng.StopWorker()
	eng.procMu.Lock()
	closed := eng.closed
	eng.procMu.Unlock()
	if closed {
		t.Fatalf("StopWorker must not set closed=true")
	}

	// 5. Disk usage measured from disk includes python/ + venv/ + models/.
	_ = os.MkdirAll(filepath.Join(mgr.RootDir(), "python", "bin"), 0o700)
	_ = os.WriteFile(filepath.Join(mgr.RootDir(), "python", "bin", "python3"), make([]byte, 4096), 0o700)
	pyPath := mgr.VenvPythonPath()
	_ = os.MkdirAll(filepath.Dir(pyPath), 0o700)
	_ = os.WriteFile(pyPath, make([]byte, 8192), 0o700)
	metaBytes, _ := json.Marshal(runtimeMeta{
		PythonTag:        PinnedPythonReleaseTag,
		PythonVersion:    PinnedPythonVersion,
		RequirementsHash: sha256Hex(pinnedRequirementsTXT),
		InstalledAt:      time.Now().UTC().Format(time.RFC3339),
	})
	_ = os.WriteFile(filepath.Join(mgr.RootDir(), "runtime-meta.json"), metaBytes, 0o600)

	modelVerDir := filepath.Join(mgr.RootDir(), "models", "en-sw", "1.11")
	_ = os.MkdirAll(filepath.Join(modelVerDir, "model"), 0o700)
	_ = os.WriteFile(filepath.Join(modelVerDir, "model", "model.bin"), make([]byte, 16384), 0o600)
	_ = os.WriteFile(filepath.Join(modelVerDir, "sentencepiece.model"), make([]byte, 2048), 0o600)
	instMeta, _ := json.Marshal(InstalledModel{
		PairKey:        "en-sw",
		PackageVersion: "1.11",
		SourceLanguage: "en",
		TargetLanguage: "sw",
		ModelDir:       filepath.Join(modelVerDir, "model"),
		SPMPath:        filepath.Join(modelVerDir, "sentencepiece.model"),
		SHA256:         "abc",
		SizeBytes:      1, // stale value should be superseded by measured disk size
	})
	_ = os.WriteFile(filepath.Join(modelVerDir, "meta.json"), instMeta, 0o600)

	ovInstalled, err := eng.Overview(t.Context())
	if err != nil {
		t.Fatalf("Overview (installed): %v", err)
	}
	if ovInstalled.Runtime.DiskBytes != 4096+8192 {
		t.Fatalf("Runtime.DiskBytes = %d, want %d", ovInstalled.Runtime.DiskBytes, 4096+8192)
	}
	wantModels := dirSizeBytes(modelVerDir)
	if ovInstalled.ModelsDiskBytes != wantModels {
		t.Fatalf("ModelsDiskBytes = %d, want %d", ovInstalled.ModelsDiskBytes, wantModels)
	}
	if ovInstalled.TotalDiskBytes != ovInstalled.Runtime.DiskBytes+ovInstalled.ModelsDiskBytes {
		t.Fatalf("TotalDiskBytes = %d, want runtime(%d)+models(%d)=%d",
			ovInstalled.TotalDiskBytes, ovInstalled.Runtime.DiskBytes, ovInstalled.ModelsDiskBytes,
			ovInstalled.Runtime.DiskBytes+ovInstalled.ModelsDiskBytes)
	}
}

func TestOverviewOfflineSurfacesDownloadedAndLoadError(t *testing.T) {
	stateDir := t.TempDir()
	mgr := NewRuntimeManager(RuntimeOptions{StateDir: stateDir, Platform: "linux/amd64"})
	// Unreachable index URL and no cached index.json.
	store := NewModelStore(ModelStoreOptions{
		StateDir:        stateDir,
		IndexURL:        "http://127.0.0.1:1/index.json",
		AllowHTTPInTest: true,
	})

	modelVerDir := filepath.Join(mgr.RootDir(), "models", "en-sw", "1.11")
	_ = os.MkdirAll(filepath.Join(modelVerDir, "model"), 0o700)
	_ = os.WriteFile(filepath.Join(modelVerDir, "model", "model.bin"), make([]byte, 2048), 0o600)
	_ = os.WriteFile(filepath.Join(modelVerDir, "sentencepiece.model"), make([]byte, 512), 0o600)
	instMeta, _ := json.Marshal(InstalledModel{
		PairKey:        "en-sw",
		PackageVersion: "1.11",
		SourceLanguage: "en",
		TargetLanguage: "sw",
		ModelDir:       filepath.Join(modelVerDir, "model"),
		SPMPath:        filepath.Join(modelVerDir, "sentencepiece.model"),
		SHA256:         "abc",
		SizeBytes:      2560,
	})
	_ = os.WriteFile(filepath.Join(modelVerDir, "meta.json"), instMeta, 0o600)

	eng := NewEngine(EngineOptions{Runtime: mgr, Models: store})
	defer func() { _ = eng.Close() }()

	ov, err := eng.Overview(t.Context())
	if err != nil {
		t.Fatalf("Overview offline returned error: %v", err)
	}
	if ov.LoadError == "" {
		t.Fatalf("expected non-empty LoadError when index.json fetch fails offline")
	}
	if len(ov.Pairs) != 1 || ov.Pairs[0].PairKey != "en-sw" || !ov.Pairs[0].Downloaded {
		t.Fatalf("expected already-downloaded en-sw pair surfaced offline, got %+v", ov.Pairs)
	}
}
