// Package argos manages the optional on-device Argos Translate engine:
// a relocatable Python 3.12 runtime (python-build-standalone), hash-pinned
// CTranslate2 + SentencePiece wheels, Argos model registry/downloader, and a
// long-lived JSON-lines Python worker process.
package argos

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed requirements.txt
var pinnedRequirementsTXT []byte

const (
	// BackendID is the stable backend identifier for Argos Translate.
	BackendID = "argos"
	// BackendName is the user-facing display name for Argos Translate.
	BackendName = "Argos Translate (on-device)"

	// PinnedPythonReleaseTag is the astral-sh/python-build-standalone release tag.
	PinnedPythonReleaseTag = "20261124"
	// PinnedPythonVersion is the CPython version installed for Argos.
	PinnedPythonVersion = "3.12.16"
)

// PythonRelease describes a pinned python-build-standalone archive for one OS/arch.
type PythonRelease struct {
	URL                  string
	SHA256               string
	ArchiveBytes         int64
	EstimatedWheelsBytes int64
	EstimatedDiskBytes   int64
}

// PinnedPythonReleases maps "<GOOS>/<GOARCH>" to the pinned python-build-standalone
// install_only_stripped release archive and its verified SHA-256 digest.
var PinnedPythonReleases = map[string]PythonRelease{
	"linux/amd64": {
		URL:                  "https://github.com/astral-sh/python-build-standalone/releases/download/20261124/cpython-3.12.16%2B20261124-x86_64-unknown-linux-gnu-install_only_stripped.tar.gz",
		SHA256:               "7e1adaea26c959d13aa1120be1ae62a1ea1bb52adcb382679fffe9217e22adff",
		ArchiveBytes:         34_754_163,
		EstimatedWheelsBytes: 46_500_000,
		EstimatedDiskBytes:   265 * 1024 * 1024,
	},
	"linux/arm64": {
		URL:                  "https://github.com/astral-sh/python-build-standalone/releases/download/20261124/cpython-3.12.16%2B20261124-aarch64-unknown-linux-gnu-install_only_stripped.tar.gz",
		SHA256:               "518e24b37e356775d82d5609cd9d48e27e211381a39ae416381ba696bf76c25c",
		ArchiveBytes:         29_463_499,
		EstimatedWheelsBytes: 19_800_000,
		EstimatedDiskBytes:   185 * 1024 * 1024,
	},
	"darwin/arm64": {
		URL:                  "https://github.com/astral-sh/python-build-standalone/releases/download/20261124/cpython-3.12.16%2B20261124-aarch64-apple-darwin-install_only_stripped.tar.gz",
		SHA256:               "9d6d9d0d85feda3f9cb4eb3e048f0fed21ed280feda087927eaa4fbc7124826f",
		ArchiveBytes:         25_270_084,
		EstimatedWheelsBytes: 8_800_000,
		EstimatedDiskBytes:   145 * 1024 * 1024,
	},
	"darwin/amd64": {
		URL:                  "https://github.com/astral-sh/python-build-standalone/releases/download/20261124/cpython-3.12.16%2B20261124-x86_64-apple-darwin-install_only_stripped.tar.gz",
		SHA256:               "6d7ef4efa1adf65f312e6e865040ce03ef8a4bd7e1b45415193295c9ffc0dbdd",
		ArchiveBytes:         25_002_314,
		EstimatedWheelsBytes: 20_600_000,
		EstimatedDiskBytes:   185 * 1024 * 1024,
	},
	"windows/amd64": {
		URL:                  "https://github.com/astral-sh/python-build-standalone/releases/download/20261124/cpython-3.12.16%2B20261124-x86_64-pc-windows-msvc-install_only_stripped.tar.gz",
		SHA256:               "96694b50dcfde13d56e40346ddaa552a9cd650290e9b933cecf83c1d82226960",
		ArchiveBytes:         22_388_338,
		EstimatedWheelsBytes: 37_600_000,
		EstimatedDiskBytes:   220 * 1024 * 1024,
	},
}

// ProgressFunc reports progress (completed, total).
type ProgressFunc func(progress, total float64)

// RuntimeStatus summarizes the Argos Python/venv runtime installation state.
type RuntimeStatus struct {
	Supported              bool   `json:"supported"`
	Platform               string `json:"platform"`
	Installed              bool   `json:"installed"`
	Installing             bool   `json:"installing"`
	EstimatedDownloadBytes int64  `json:"estimatedDownloadBytes"`
	EstimatedDiskBytes     int64  `json:"estimatedDiskBytes"`
	DiskBytes              int64  `json:"diskBytes"`
	Error                  string `json:"error,omitempty"`
}

type runtimeMeta struct {
	PythonTag        string `json:"pythonTag"`
	PythonVersion    string `json:"pythonVersion"`
	RequirementsHash string `json:"requirementsHash"`
	InstalledAt      string `json:"installedAt"`
}

// RuntimeOptions configures a RuntimeManager.
type RuntimeOptions struct {
	StateDir        string
	Platform        string // defaults to runtime.GOOS + "/" + runtime.GOARCH
	PythonRelease   *PythonRelease
	RequirementsTXT []byte
	HTTPClient      *http.Client
	PipExtraArgs    []string
	// RunCommand overrides command execution in tests.
	RunCommand func(ctx context.Context, name string, args ...string) error
}

// RuntimeManager installs, verifies, repairs, and uninstalls the isolated
// Python + CTranslate2 + SentencePiece venv under <StateDir>/argos/.
type RuntimeManager struct {
	rootDir         string
	platform        string
	pythonRelease   *PythonRelease
	requirementsTXT []byte
	httpClient      *http.Client
	pipExtraArgs    []string
	runCommand      func(ctx context.Context, name string, args ...string) error

	mu         sync.Mutex
	installing bool
	lastErr    string
}

// NewRuntimeManager creates a RuntimeManager rooted at <opts.StateDir>/argos.
func NewRuntimeManager(opts RuntimeOptions) *RuntimeManager {
	plat := strings.TrimSpace(opts.Platform)
	if plat == "" {
		plat = runtime.GOOS + "/" + runtime.GOARCH
	}
	rel := opts.PythonRelease
	if rel == nil {
		if r, ok := PinnedPythonReleases[plat]; ok {
			cp := r
			rel = &cp
		}
	}
	reqs := opts.RequirementsTXT
	if len(reqs) == 0 {
		reqs = pinnedRequirementsTXT
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	return &RuntimeManager{
		rootDir:         filepath.Join(opts.StateDir, "argos"),
		platform:        plat,
		pythonRelease:   rel,
		requirementsTXT: reqs,
		httpClient:      client,
		pipExtraArgs:    opts.PipExtraArgs,
		runCommand:      opts.RunCommand,
	}
}

// RootDir returns <StateDir>/argos.
func (m *RuntimeManager) RootDir() string {
	return m.rootDir
}

func (m *RuntimeManager) requirementsHash() string {
	sum := sha256.Sum256(m.requirementsTXT)
	return hex.EncodeToString(sum[:])
}

func (m *RuntimeManager) basePythonPath() string {
	if strings.HasPrefix(m.platform, "windows/") {
		return filepath.Join(m.rootDir, "python", "python.exe")
	}
	return filepath.Join(m.rootDir, "python", "bin", "python3")
}

// VenvPythonPath returns the path to the venv's Python interpreter.
func (m *RuntimeManager) VenvPythonPath() string {
	if strings.HasPrefix(m.platform, "windows/") {
		return filepath.Join(m.rootDir, "venv", "Scripts", "python.exe")
	}
	return filepath.Join(m.rootDir, "venv", "bin", "python")
}

// Installed reports whether the pinned Python + venv runtime is installed and valid.
func (m *RuntimeManager) Installed() bool {
	metaPath := filepath.Join(m.rootDir, "runtime-meta.json")
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return false
	}
	var meta runtimeMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return false
	}
	if meta.RequirementsHash != m.requirementsHash() {
		return false
	}
	info, err := os.Stat(m.VenvPythonPath())
	return err == nil && !info.IsDir()
}

// Status returns the current runtime installation state and disk usage.
func (m *RuntimeManager) Status() RuntimeStatus {
	m.mu.Lock()
	installing := m.installing
	lastErr := m.lastErr
	m.mu.Unlock()

	var est int64
	var estDisk int64
	if m.pythonRelease != nil {
		est = m.pythonRelease.ArchiveBytes + m.pythonRelease.EstimatedWheelsBytes
		estDisk = m.pythonRelease.EstimatedDiskBytes
		if estDisk <= 0 {
			estDisk = 265 * 1024 * 1024
		}
	}
	installed := m.Installed()
	var disk int64
	if installed {
		disk = dirSizeBytes(filepath.Join(m.rootDir, "python")) + dirSizeBytes(filepath.Join(m.rootDir, "venv"))
	}
	return RuntimeStatus{
		Supported:              m.pythonRelease != nil,
		Platform:               m.platform,
		Installed:              installed,
		Installing:             installing,
		EstimatedDownloadBytes: est,
		EstimatedDiskBytes:     estDisk,
		DiskBytes:              disk,
		Error:                  lastErr,
	}
}

// Install downloads the pinned python-build-standalone archive, verifies its
// SHA-256 digest, extracts it, creates a venv, and installs the hash-pinned
// binary wheels with --require-hashes --only-binary=:all:.
func (m *RuntimeManager) Install(ctx context.Context, onProgress ProgressFunc) error {
	if m.pythonRelease == nil {
		return fmt.Errorf("argos runtime unsupported on platform %s", m.platform)
	}

	m.mu.Lock()
	if m.installing {
		m.mu.Unlock()
		return errors.New("argos runtime install already in progress")
	}
	m.installing = true
	m.lastErr = ""
	m.mu.Unlock()

	err := m.installLocked(ctx, onProgress)

	m.mu.Lock()
	m.installing = false
	if err != nil {
		m.lastErr = err.Error()
	}
	m.mu.Unlock()
	return err
}

func (m *RuntimeManager) installLocked(ctx context.Context, onProgress ProgressFunc) error {
	if err := os.MkdirAll(m.rootDir, 0o700); err != nil {
		return err
	}

	// Step 1: Download & verify pinned Python archive (0.0 -> 0.45).
	pyDir := filepath.Join(m.rootDir, "python")
	if _, err := os.Stat(m.basePythonPath()); err != nil {
		archivePath := filepath.Join(m.rootDir, ".python-download.tar.gz")
		defer func() { _ = os.Remove(archivePath) }()

		if err := m.downloadVerified(ctx, m.pythonRelease.URL, archivePath, m.pythonRelease.SHA256, func(done, total int64) {
			if onProgress != nil {
				if total <= 0 {
					total = m.pythonRelease.ArchiveBytes
				}
				if total > 0 {
					frac := float64(done) / float64(total)
					if frac > 1 {
						frac = 1
					}
					onProgress(0.40*frac, 1.0)
				}
			}
		}); err != nil {
			return fmt.Errorf("download python runtime: %w", err)
		}

		tmpExtract := filepath.Join(m.rootDir, ".python-extract")
		_ = os.RemoveAll(tmpExtract)
		if err := extractTarGz(archivePath, tmpExtract); err != nil {
			_ = os.RemoveAll(tmpExtract)
			return fmt.Errorf("extract python runtime: %w", err)
		}

		// python-build-standalone extracts a top-level "python/" directory.
		extractedRoot := filepath.Join(tmpExtract, "python")
		if info, err := os.Stat(extractedRoot); err != nil || !info.IsDir() {
			extractedRoot = tmpExtract
		}
		_ = os.RemoveAll(pyDir)
		if err := os.Rename(extractedRoot, pyDir); err != nil {
			_ = os.RemoveAll(tmpExtract)
			return fmt.Errorf("move python runtime: %w", err)
		}
		_ = os.RemoveAll(tmpExtract)
	}
	if onProgress != nil {
		onProgress(0.45, 1.0)
	}

	// Step 2: Create fresh venv (0.45 -> 0.55).
	venvDir := filepath.Join(m.rootDir, "venv")
	_ = os.RemoveAll(venvDir)
	if err := m.execCmd(ctx, m.basePythonPath(), "-I", "-m", "venv", venvDir); err != nil {
		_ = os.RemoveAll(venvDir)
		return fmt.Errorf("create venv: %w", err)
	}
	if onProgress != nil {
		onProgress(0.55, 1.0)
	}

	// Step 3: Install hash-pinned binary wheels only (0.55 -> 0.95).
	reqFile := filepath.Join(m.rootDir, ".requirements-lock.txt")
	if err := os.WriteFile(reqFile, m.requirementsTXT, 0o600); err != nil {
		return err
	}
	defer func() { _ = os.Remove(reqFile) }()

	pipArgs := []string{
		"-I", "-m", "pip", "install",
		"--isolated",
		"--no-input",
		"--no-cache-dir",
		"--disable-pip-version-check",
		"--require-hashes",
		"--only-binary=:all:",
		"-r", reqFile,
	}
	pipArgs = append(pipArgs, m.pipExtraArgs...)
	if err := m.execCmd(ctx, m.VenvPythonPath(), pipArgs...); err != nil {
		_ = os.RemoveAll(venvDir)
		return fmt.Errorf("pip install pinned wheels: %w", err)
	}
	if onProgress != nil {
		onProgress(0.95, 1.0)
	}

	// Step 4: Write runtime-meta.json atomically.
	metaBytes, _ := json.MarshalIndent(runtimeMeta{
		PythonTag:        PinnedPythonReleaseTag,
		PythonVersion:    PinnedPythonVersion,
		RequirementsHash: m.requirementsHash(),
		InstalledAt:      time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err := writeFileAtomic(filepath.Join(m.rootDir, "runtime-meta.json"), metaBytes, 0o600); err != nil {
		return err
	}
	if onProgress != nil {
		onProgress(1.0, 1.0)
	}
	return nil
}

// Repair removes the Python runtime and venv (preserving downloaded models) and reinstalls.
func (m *RuntimeManager) Repair(ctx context.Context, onProgress ProgressFunc) error {
	_ = os.Remove(filepath.Join(m.rootDir, "runtime-meta.json"))
	_ = os.RemoveAll(filepath.Join(m.rootDir, "venv"))
	_ = os.RemoveAll(filepath.Join(m.rootDir, "python"))
	return m.Install(ctx, onProgress)
}

// Uninstall removes the entire Argos runtime, venv, and downloaded models.
func (m *RuntimeManager) Uninstall() error {
	m.mu.Lock()
	if m.installing {
		m.mu.Unlock()
		return errors.New("cannot uninstall while install is in progress")
	}
	m.lastErr = ""
	m.mu.Unlock()
	return os.RemoveAll(m.rootDir)
}

func (m *RuntimeManager) execCmd(ctx context.Context, name string, args ...string) error {
	if m.runCommand != nil {
		return m.runCommand(ctx, name, args...)
	}
	cmd := exec.Command(name, args...)
	cmd.Env = isolatedPythonEnv(os.Environ())
	configureProcessGroup(cmd)
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			msg := strings.TrimSpace(out.String())
			if len(msg) > 600 {
				msg = msg[len(msg)-600:]
			}
			return fmt.Errorf("%w: %s", err, msg)
		}
		return nil
	case <-ctx.Done():
		killProcessTree(cmd)
		<-done
		return ctx.Err()
	}
}
