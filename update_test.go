//go:build !android && !ios

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testManifest = `{
  "version": "0.1.1",
  "pubDate": "2026-11-30T00:00:00Z",
  "platforms": {
    "linux-amd64": {
      "appimage": {"url": "https://example.test/meronpan.AppImage", "sha256": "0000000000000000000000000000000000000000000000000000000000000000", "size": 42},
      "tarball": {"url": "https://example.test/meronpan.tar.gz", "sha256": "1111111111111111111111111111111111111111111111111111111111111111", "size": 43}
    },
    "darwin-arm64": {
      "dmg": {"url": "https://example.test/meronpan.dmg", "sha256": "2222222222222222222222222222222222222222222222222222222222222222", "size": 44}
    }
  }
}`

func TestFetchUpdateManifest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "Meronpan/") {
			t.Errorf("missing User-Agent, got %q", r.Header.Get("User-Agent"))
		}
		_, _ = w.Write([]byte(testManifest))
	}))
	defer server.Close()

	manifest, err := fetchUpdateManifest(server.URL)
	if err != nil {
		t.Fatalf("fetchUpdateManifest: %v", err)
	}
	if manifest.Version != "0.1.1" {
		t.Fatalf("Version = %q, want 0.1.1", manifest.Version)
	}

	asset, ok := manifest.assetFor("linux", "amd64", channelAppImage)
	if !ok {
		t.Fatal("no linux-amd64 appimage asset")
	}
	if asset.URL != "https://example.test/meronpan.AppImage" || asset.Size != 42 {
		t.Fatalf("unexpected asset: %+v", asset)
	}

	if _, ok := manifest.assetFor("linux", "amd64", channelSnap); ok {
		t.Error("snap resolved to an asset; store builds must not self-update")
	}
	if _, ok := manifest.assetFor("linux", "arm64", channelAppImage); ok {
		t.Error("linux-arm64 resolved to an asset")
	}
}

func TestFetchUpdateManifestRejectsBadResponses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"not found", http.StatusNotFound, "nope"},
		{"not json", http.StatusOK, "<html>"},
		{"no version", http.StatusOK, `{"platforms":{}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			if _, err := fetchUpdateManifest(server.URL); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestAssetForRejectsIncompleteEntries(t *testing.T) {
	manifest := &updateManifest{
		Version: "0.1.1",
		Platforms: map[string]map[string]updateAsset{
			"linux-amd64": {
				"noURL":    {SHA256: strings.Repeat("a", 64), Size: 10},
				"noSize":   {URL: "https://example.test/x", SHA256: strings.Repeat("a", 64)},
				"shortSum": {URL: "https://example.test/x", SHA256: "abc", Size: 10},
			},
		},
	}
	for _, kind := range []string{"noURL", "noSize", "shortSum"} {
		if _, ok := manifest.assetFor("linux", "amd64", kind); ok {
			t.Errorf("%s resolved to a usable asset", kind)
		}
	}
}

func TestDownloadToVerifiesPayload(t *testing.T) {
	payload := []byte("meronpan update payload")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	u := newUpdater(&App{})

	t.Run("good payload lands in cache dir", func(t *testing.T) {
		p, err := u.downloadTo(updateAsset{URL: server.URL + "/meronpan.AppImage", SHA256: digest, Size: int64(len(payload))})
		if err != nil {
			t.Fatalf("downloadTo: %v", err)
		}
		if filepath.Base(p) != "meronpan.AppImage" {
			t.Errorf("file name = %q, want meronpan.AppImage", filepath.Base(p))
		}
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(payload) {
			t.Error("downloaded bytes differ from served payload")
		}
	})

	t.Run("checksum mismatch is rejected and cleaned up", func(t *testing.T) {
		_, err := u.downloadTo(updateAsset{
			URL:    server.URL + "/meronpan.AppImage",
			SHA256: strings.Repeat("f", 64),
			Size:   int64(len(payload)),
		})
		if err == nil || !strings.Contains(err.Error(), "checksum") {
			t.Fatalf("error = %v, want checksum mismatch", err)
		}
		assertUpdateCacheEmpty(t)
	})

	t.Run("size mismatch is rejected and cleaned up", func(t *testing.T) {
		_, err := u.downloadTo(updateAsset{
			URL:    server.URL + "/meronpan.AppImage",
			SHA256: digest,
			Size:   int64(len(payload)) + 5,
		})
		if err == nil {
			t.Fatal("expected size error")
		}
		assertUpdateCacheEmpty(t)
	})

	t.Run("payload exceeding cap is rejected", func(t *testing.T) {
		_, err := u.downloadTo(updateAsset{
			URL:    server.URL + "/meronpan.AppImage",
			SHA256: digest,
			Size:   maxUpdatePayloadBytes + 1,
		})
		if err == nil || !strings.Contains(err.Error(), "too large") {
			t.Fatalf("error = %v, want too large", err)
		}
	})
}

func assertUpdateCacheEmpty(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(updateCacheDir())
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatal(err)
	}
	if len(entries) > 0 {
		t.Fatalf("rejected payload left %d file(s) behind", len(entries))
	}
}

func TestUpdateFileName(t *testing.T) {
	cases := map[string]string{
		"https://example.test/v0.1.1/meronpan-linux-amd64.AppImage": "meronpan-linux-amd64.AppImage",
		"https://example.test/meronpan.dmg?token=abc":               "meronpan.dmg",
		"https://example.test/":                                     "meronpan-update",
		"https://example.test/../../etc/passwd":                     "passwd",
	}
	for rawURL, want := range cases {
		if got := updateFileName(rawURL); got != want {
			t.Errorf("updateFileName(%q) = %q, want %q", rawURL, got, want)
		}
	}
}

func TestUpdaterCheckThenDownload(t *testing.T) {
	payload := []byte("pretend this is an AppImage")
	sum := sha256.Sum256(payload)

	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	defer server.Close()
	mux.HandleFunc("/meronpan.AppImage", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	})
	mux.HandleFunc("/latest.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
		  "version": "99.0.0",
		  "platforms": {"` + runtime.GOOS + `-` + runtime.GOARCH + `": {"appimage": {
		    "url": "` + server.URL + `/meronpan.AppImage",
		    "sha256": "` + hex.EncodeToString(sum[:]) + `",
		    "size": ` + strconv.Itoa(len(payload)) + `}}}
		}`))
	})

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("MERONPAN_UPDATE_MANIFEST_URL", server.URL+"/latest.json")

	app := &App{inFlight: make(map[string]context.CancelFunc)}
	app.updateChannelOnce.Do(func() {
		app.updateChannelValue = updateChannel{Kind: channelAppImage, Target: filepath.Join(t.TempDir(), "Meronpan.AppImage")}
	})
	u := app.ensureUpdater()
	failure := "Windows update failed: elevation cancelled"
	u.state = updateStateError
	u.errMessage = failure
	u.installError = failure

	got, err := u.check()
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	after := got.(updateStatusPayload)
	if after.State != updateStateAvailable || after.LatestVersion != "99.0.0" || !after.Supported {
		t.Fatalf("unexpected status: %+v", after)
	}
	if after.InstallError != failure {
		t.Fatalf("check erased installError: %+v", after)
	}

	got, err = u.startDownload()
	if err != nil {
		t.Fatalf("startDownload: %v", err)
	}
	if got.(updateStatusPayload).InstallError != "" {
		t.Fatal("retry did not clear previous installError")
	}
	waitForUpdateState(t, u, updateStateReady)

	u.mu.Lock()
	staged := u.stagedPath
	u.mu.Unlock()
	content, err := os.ReadFile(staged)
	if err != nil || string(content) != string(payload) {
		t.Fatalf("staged payload mismatch: %q, %v", content, err)
	}

	// Re-checking with the same version staged must not throw the download away.
	if _, err := u.check(); err != nil {
		t.Fatalf("re-check: %v", err)
	}
	u.mu.Lock()
	state, restaged := u.state, u.stagedPath
	u.mu.Unlock()
	if state != updateStateReady || restaged != staged {
		t.Fatalf("re-check discarded staged update: state=%q path=%q", state, restaged)
	}

	// Neither must an offline re-check.
	t.Setenv("MERONPAN_UPDATE_MANIFEST_URL", "http://127.0.0.1:1/latest.json")
	if _, err := u.check(); err != nil {
		t.Fatalf("offline re-check: %v", err)
	}
	u.mu.Lock()
	state, restaged = u.state, u.stagedPath
	u.mu.Unlock()
	if state != updateStateReady || restaged != staged {
		t.Fatalf("offline re-check discarded staged update: state=%q path=%q", state, restaged)
	}

	// Installing must refuse while a translation is in flight.
	app.inFlightMu.Lock()
	app.inFlight["req-1"] = func() {}
	app.inFlightMu.Unlock()
	if _, err := u.install(); err == nil || !strings.Contains(err.Error(), "translation") {
		t.Fatalf("install during active translation = %v, want error", err)
	}
	app.inFlightMu.Lock()
	delete(app.inFlight, "req-1")
	app.inFlightMu.Unlock()
}

func TestUpdaterCheckWhenCurrent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"version": "0.0.1", "platforms": {"` + runtime.GOOS + `-` + runtime.GOARCH +
			`": {"appimage": {"url": "https://example.test/x", "sha256": "` + strings.Repeat("a", 64) + `", "size": 1}}}}`))
	}))
	defer server.Close()

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("MERONPAN_UPDATE_MANIFEST_URL", server.URL)

	app := &App{}
	app.updateChannelOnce.Do(func() {
		app.updateChannelValue = updateChannel{Kind: channelAppImage, Target: "/tmp/Meronpan.AppImage"}
	})
	u := app.ensureUpdater()
	u.state = updateStateError
	u.errMessage = "Windows update failed: elevation cancelled"
	u.installError = u.errMessage

	got, _ := u.check()
	after := got.(updateStatusPayload)
	if after.State != updateStateIdle || after.InstallError != "" || after.Error != "" {
		t.Fatalf("unexpected status: %+v", after)
	}
	if _, err := u.startDownload(); err == nil {
		t.Fatal("startDownload succeeded with nothing to download")
	}
	if _, err := u.install(); err == nil {
		t.Fatal("install succeeded with nothing staged")
	}
}

func TestUpdaterCheckSkipsManagedAndDev(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("disabled/managed build fetched update manifest")
	}))
	defer server.Close()
	t.Setenv("MERONPAN_UPDATE_MANIFEST_URL", server.URL)

	t.Run("managed snap", func(t *testing.T) {
		app := &App{}
		app.updateChannelOnce.Do(func() {
			app.updateChannelValue = updateChannel{Kind: channelSnap, Managed: true}
		})
		got, err := app.ensureUpdater().check()
		if err != nil {
			t.Fatalf("check: %v", err)
		}
		after := got.(updateStatusPayload)
		if after.Supported || !after.Managed || after.State != updateStateIdle {
			t.Fatalf("unexpected status: %+v", after)
		}
	})

	t.Run("env disabled", func(t *testing.T) {
		t.Setenv("MERONPAN_DISABLE_SELF_UPDATE", "1")
		got, err := (&App{}).ensureUpdater().check()
		if err != nil {
			t.Fatalf("check: %v", err)
		}
		after := got.(updateStatusPayload)
		if after.Supported || !after.Managed || after.State != updateStateIdle {
			t.Fatalf("unexpected status: %+v", after)
		}
	})

	t.Run("wails dev launch", func(t *testing.T) {
		t.Setenv("FRONTEND_DEVSERVER_URL", "http://127.0.0.1:9246")
		app := &App{}
		app.updateChannelOnce.Do(func() {
			app.updateChannelValue = updateChannel{Kind: channelTarball, Target: "/tmp/meronpan"}
		})
		got, err := app.ensureUpdater().check()
		if err != nil {
			t.Fatalf("check: %v", err)
		}
		after := got.(updateStatusPayload)
		if after.Supported || after.Managed || after.State != updateStateIdle {
			t.Fatalf("unexpected status: %+v", after)
		}
	})
}

func TestRelaunchArgsPreservesBackground(t *testing.T) {
	app := &App{}
	if got := app.relaunchArgs(); len(got) != 0 {
		t.Fatalf("visible app relaunchArgs = %v, want empty", got)
	}
	app.windowHidden.Store(true)
	got := app.relaunchArgs()
	if len(got) != 1 || got[0] != "--background" {
		t.Fatalf("hidden app relaunchArgs = %v, want [--background]", got)
	}
}

func TestUpdateManifestSourceOverride(t *testing.T) {
	if got := updateManifestSource(); got != updateManifestURL {
		t.Fatalf("default source = %q, want %q", got, updateManifestURL)
	}
	t.Setenv("MERONPAN_UPDATE_MANIFEST_URL", "http://127.0.0.1:8099/latest.json")
	if got := updateManifestSource(); got != "http://127.0.0.1:8099/latest.json" {
		t.Fatalf("override ignored, got %q", got)
	}
}

func waitForUpdateState(t *testing.T, u *updater, want string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		u.mu.Lock()
		state, message := u.state, u.errMessage
		u.mu.Unlock()
		if state == want {
			return
		}
		if state == updateStateError {
			t.Fatalf("updater errored while waiting for %q: %s", want, message)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for state %q", want)
}
