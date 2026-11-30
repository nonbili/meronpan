package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const updateManifestURL = "https://github.com/nonbili/meronpan/releases/latest/download/latest.json"
const releasesPageURL = "https://github.com/nonbili/meronpan/releases/latest"
const releaseTagURLPrefix = "https://github.com/nonbili/meronpan/releases/tag/v"

func releasesURLFor(version string) string {
	if version == "" {
		return releasesPageURL
	}
	return releaseTagURLPrefix + strings.TrimPrefix(version, "v")
}

const (
	updateStateIdle        = "idle"
	updateStateChecking    = "checking"
	updateStateAvailable   = "available"
	updateStateDownloading = "downloading"
	updateStateReady       = "ready"
	updateStateInstalling  = "installing"
	updateStateError       = "error"
)

// maxUpdatePayloadBytes caps a download so a bad manifest can't fill the disk.
const maxUpdatePayloadBytes = 512 << 20

// updateManifest is the shape of latest.json (see scripts/gen-latest-json.sh).
type updateManifest struct {
	Version string `json:"version"`
	PubDate string `json:"pubDate"`
	// Platforms is keyed "<goos>-<goarch>", then by channel kind.
	Platforms map[string]map[string]updateAsset `json:"platforms"`
}

type updateAsset struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// updater owns the check/download/install state machine.
type updater struct {
	app *App

	mu           sync.Mutex
	state        string
	latest       string
	pubDate      string
	errMessage   string
	installError string // Restored helper failure; checks must not erase it.
	downloaded   int64
	total        int64
	asset        updateAsset
	stagedPath   string
	busy         bool
	lastEmit     time.Time
}

func newUpdater(app *App) *updater {
	u := &updater{app: app, state: updateStateIdle}
	if message := pendingUpdateError(app.stateDir); message != "" {
		u.state = updateStateError
		u.errMessage = message
		u.installError = message
		log.Printf("update: %s", message)
	}
	return u
}

type updateStatusPayload struct {
	State          string `json:"state"`
	Channel        string `json:"channel"`
	Managed        bool   `json:"managed"`
	Supported      bool   `json:"supported"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	PubDate        string `json:"pubDate"`
	Downloaded     int64  `json:"downloaded"`
	Total          int64  `json:"total"`
	Error          string `json:"error"`
	InstallError   string `json:"installError,omitempty"`
	ReleasesURL    string `json:"releasesUrl"`
}

func (u *updater) statusLocked() updateStatusPayload {
	channel := u.app.updateChannel()
	return updateStatusPayload{
		State:          u.state,
		Channel:        channel.Kind,
		Managed:        channel.Managed,
		Supported:      channel.SelfUpdatable() && !u.app.updatesDisabled(),
		CurrentVersion: appVersion(),
		LatestVersion:  u.latest,
		PubDate:        u.pubDate,
		Downloaded:     u.downloaded,
		Total:          u.total,
		Error:          u.errMessage,
		InstallError:   u.installError,
		ReleasesURL:    releasesURLFor(u.latest),
	}
}

func (u *updater) emitLocked(force bool) {
	if !force && time.Since(u.lastEmit) < 100*time.Millisecond {
		return
	}
	u.lastEmit = time.Now()
	u.app.emit("update.status", u.statusLocked())
}

func (u *updater) setErrorLocked(err error) {
	u.state = updateStateError
	u.errMessage = err.Error()
	u.busy = false
	u.emitLocked(true)
}

// ---------------------------------------------------------------- App wiring

func (a *App) updateChannel() updateChannel {
	a.updateChannelOnce.Do(func() { a.updateChannelValue = detectChannel() })
	return a.updateChannelValue
}

// updatesDisabled turns the updater off for `wails3 dev`, where the running
// binary lives in a build dir and replacing it would be meaningless.
func (a *App) updatesDisabled() bool {
	return isWailsDevLaunch()
}

func (a *App) ensureUpdater() *updater {
	a.updaterOnce.Do(func() { a.updater = newUpdater(a) })
	return a.updater
}

func (a *App) handleUpdateCommand(command string) (any, error) {
	switch command {
	case "update.status":
		u := a.ensureUpdater()
		u.mu.Lock()
		defer u.mu.Unlock()
		return u.statusLocked(), nil
	case "update.check":
		return a.ensureUpdater().check()
	case "update.download":
		return a.ensureUpdater().startDownload()
	case "update.install":
		return a.ensureUpdater().install()
	}
	return nil, fmt.Errorf("unknown command %q", command)
}

func (a *App) relaunchArgs() []string {
	if a.windowHidden.Load() {
		return []string{"--background"}
	}
	return nil
}

func (a *App) hasInFlightTranslations() bool {
	a.inFlightMu.Lock()
	defer a.inFlightMu.Unlock()
	return len(a.inFlight) > 0
}

// --------------------------------------------------------------------- Check

func (u *updater) check() (any, error) {
	channel := u.app.updateChannel()
	u.mu.Lock()
	if u.app.updatesDisabled() || !channel.SelfUpdatable() {
		status := u.statusLocked()
		u.mu.Unlock()
		return status, nil
	}
	if u.busy || u.state == updateStateDownloading || u.state == updateStateInstalling {
		status := u.statusLocked()
		u.mu.Unlock()
		return status, nil
	}
	if u.state != updateStateReady {
		u.state = updateStateChecking
		u.errMessage = ""
	}
	u.busy = true
	u.emitLocked(true)
	u.mu.Unlock()

	manifest, err := fetchUpdateManifest(updateManifestSource())

	u.mu.Lock()
	defer u.mu.Unlock()
	u.busy = false
	if err != nil {
		log.Printf("update: check failed: %v", err)
		if u.state == updateStateReady {
			u.emitLocked(true)
			return u.statusLocked(), nil
		}
		u.setErrorLocked(err)
		return u.statusLocked(), nil
	}

	asset, ok := manifest.assetFor(runtime.GOOS, runtime.GOARCH, channel.Kind)
	if !ok {
		u.state = updateStateIdle
		u.latest = manifest.Version
		u.pubDate = manifest.PubDate
		u.errMessage = ""
		log.Printf("update: manifest %s has no %s asset for %s-%s", manifest.Version, channel.Kind, runtime.GOOS, runtime.GOARCH)
		u.emitLocked(true)
		return u.statusLocked(), nil
	}

	u.latest = manifest.Version
	u.pubDate = manifest.PubDate
	u.errMessage = ""
	if compareVersions(manifest.Version, appVersion()) <= 0 {
		u.state = updateStateIdle
		u.installError = ""
		u.asset = updateAsset{}
		u.discardStagedLocked()
	} else if u.state != updateStateReady || u.asset.SHA256 != asset.SHA256 {
		u.discardStagedLocked()
		u.asset = asset
		u.total = asset.Size
		u.downloaded = 0
		u.state = updateStateAvailable
	}
	log.Printf("update: current=%s latest=%s state=%s channel=%s", appVersion(), u.latest, u.state, channel.Kind)
	u.emitLocked(true)
	return u.statusLocked(), nil
}

func updateManifestSource() string {
	if override := strings.TrimSpace(os.Getenv("MERONPAN_UPDATE_MANIFEST_URL")); override != "" {
		return override
	}
	return updateManifestURL
}

func fetchUpdateManifest(rawURL string) (*updateManifest, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", updateUserAgent())
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 20 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update manifest: unexpected status %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var manifest updateManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return nil, fmt.Errorf("update manifest: %w", err)
	}
	if strings.TrimSpace(manifest.Version) == "" {
		return nil, errors.New("update manifest: missing version")
	}
	return &manifest, nil
}

func (m *updateManifest) assetFor(goos, goarch, kind string) (updateAsset, bool) {
	assets, ok := m.Platforms[goos+"-"+goarch]
	if !ok {
		return updateAsset{}, false
	}
	asset, ok := assets[kind]
	if !ok || asset.URL == "" || asset.Size <= 0 || len(asset.SHA256) != 64 {
		return updateAsset{}, false
	}
	return asset, true
}

func updateUserAgent() string {
	return "Meronpan/" + appVersion() + " (" + runtime.GOOS + "; " + runtime.GOARCH + ")"
}

// ------------------------------------------------------------------ Download

func (u *updater) startDownload() (any, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.state == updateStateReady || u.state == updateStateDownloading {
		return u.statusLocked(), nil
	}
	if u.state != updateStateAvailable || u.asset.URL == "" {
		return u.statusLocked(), errors.New("no update available to download")
	}
	asset := u.asset
	u.installError = ""
	u.state = updateStateDownloading
	u.errMessage = ""
	u.downloaded = 0
	u.total = asset.Size
	u.busy = true
	u.emitLocked(true)
	go u.download(asset)
	return u.statusLocked(), nil
}

func (u *updater) download(asset updateAsset) {
	staged, err := u.downloadTo(asset)

	u.mu.Lock()
	defer u.mu.Unlock()
	u.busy = false
	if err != nil {
		log.Printf("update: download failed: %v", err)
		u.setErrorLocked(err)
		return
	}
	u.stagedPath = staged
	u.state = updateStateReady
	u.downloaded = asset.Size
	log.Printf("update: staged %s", staged)
	u.emitLocked(true)
}

func (u *updater) downloadTo(asset updateAsset) (string, error) {
	dir := updateCacheDir()
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if asset.Size > maxUpdatePayloadBytes {
		return "", fmt.Errorf("update payload too large: %d bytes", asset.Size)
	}

	req, err := http.NewRequest(http.MethodGet, asset.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", updateUserAgent())
	client := &http.Client{
		Transport: &http.Transport{
			TLSHandshakeTimeout:   30 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
		},
	}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("update download: unexpected status %d", res.StatusCode)
	}

	dest := filepath.Join(dir, updateFileName(asset.URL))
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hasher), &progressReader{
		reader:  io.LimitReader(res.Body, asset.Size+1),
		updater: u,
	})
	closeErr := file.Close()
	if copyErr != nil {
		_ = os.RemoveAll(dir)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.RemoveAll(dir)
		return "", closeErr
	}
	if written != asset.Size {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("update download: expected %d bytes, got %d", asset.Size, written)
	}
	if digest := hex.EncodeToString(hasher.Sum(nil)); !strings.EqualFold(digest, asset.SHA256) {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("update download: checksum mismatch (expected %s, got %s)", asset.SHA256, digest)
	}
	return dest, nil
}

type progressReader struct {
	reader  io.Reader
	updater *updater
}

func (p *progressReader) Read(buf []byte) (int, error) {
	n, err := p.reader.Read(buf)
	if n > 0 {
		p.updater.mu.Lock()
		p.updater.downloaded += int64(n)
		p.updater.emitLocked(false)
		p.updater.mu.Unlock()
	}
	return n, err
}

func appCacheDir() string {
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return filepath.Join(dir, "meronpan")
	}
	return filepath.Join(os.TempDir(), "meronpan-cache")
}

func updateCacheDir() string {
	return filepath.Join(appCacheDir(), "updates")
}

func updateFileName(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "meronpan-update"
	}
	name := path.Base(strings.ReplaceAll(parsed.Path, "\\", "/"))
	if name == "" || name == "." || name == "/" || name == ".." {
		return "meronpan-update"
	}
	return name
}

func (u *updater) discardStagedLocked() {
	if u.stagedPath == "" {
		return
	}
	u.stagedPath = ""
	_ = os.RemoveAll(updateCacheDir())
}

func cleanupUpdateCache() {
	_ = os.RemoveAll(updateCacheDir())
}

// ------------------------------------------------------------- Install shared

func ensureWritableDir(dir string) error {
	probe, err := os.CreateTemp(dir, ".meronpan-write-probe-")
	if err != nil {
		return err
	}
	name := probe.Name()
	_ = probe.Close()
	return os.Remove(name)
}

func copyFile(source, dest string, mode os.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// ------------------------------------------------------------------- Install

func (u *updater) install() (any, error) {
	u.mu.Lock()
	if u.state != updateStateReady || u.stagedPath == "" {
		status := u.statusLocked()
		u.mu.Unlock()
		return status, errors.New("no downloaded update to install")
	}
	if u.app.hasInFlightTranslations() {
		status := u.statusLocked()
		u.mu.Unlock()
		return status, errors.New("a translation is currently in progress; wait for it to finish before installing")
	}
	channel := u.app.updateChannel()
	staged := u.stagedPath
	relaunchArgs := u.app.relaunchArgs()
	stateDir := u.app.stateDir
	u.installError = ""
	u.state = updateStateInstalling
	u.errMessage = ""
	u.emitLocked(true)
	u.mu.Unlock()

	log.Printf("update: installing %s via %s", staged, channel.Kind)
	if err := applyUpdate(channel, staged, stateDir, relaunchArgs); err != nil {
		log.Printf("update: install failed: %v", err)
		u.mu.Lock()
		defer u.mu.Unlock()
		u.state = updateStateReady
		u.errMessage = err.Error()
		u.emitLocked(true)
		return u.statusLocked(), nil
	}

	u.mu.Lock()
	status := u.statusLocked()
	u.mu.Unlock()
	u.app.Quit()
	return status, nil
}
