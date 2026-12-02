//go:build linux && !android

package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"fyne.io/systray"
)

// A named symbolic icon follows the panel's text colour. A pixmap is published
// with it for hosts that can't resolve the name or ignore IconThemePath.

//go:embed build/tray-mono.svg
var traySymbolicSVG []byte

// Mid grey stays visible on light and dark panels whose host can't recolour.
//
//go:embed build/tray-fallback-mono.png
var trayFallbackMonoPNG []byte

const (
	trayIconName       = "jp.nonbili.meronpan-tray-symbolic"
	trayColourIconName = "jp.nonbili.meronpan-tray"
)

type trayIconAsset struct {
	name string
	data []byte
}

var trayIconAssets = []trayIconAsset{
	{trayIconName + ".svg", traySymbolicSVG},
	{trayColourIconName + ".png", trayIconPNG},
}

var (
	traySetIconWithName = systray.SetIconWithName
	trayIconDir         = func() string { return filepath.Join(appCacheDir(), "tray-icons") }
	trayIconFiles       struct {
		sync.Mutex
		dir string
	}
)

func applyPlatformTrayIcon(monochrome bool) error {
	icon, name := trayIconPNG, trayColourIconName
	if monochrome {
		icon, name = trayFallbackMonoPNG, trayIconName
	}
	dir, err := writeTrayIcons()
	if err != nil {
		// Replace all three properties so no stale name outlives the pixmap.
		traySetIconWithName(icon, "", "")
		return err
	}
	traySetIconWithName(icon, name, dir)
	return nil
}

// A content-versioned directory stops hosts serving an older icon cached under
// the same path after an upgrade. Success is cached; a failure is retried on
// the next change rather than remembered.
func writeTrayIcons() (string, error) {
	trayIconFiles.Lock()
	defer trayIconFiles.Unlock()
	root := trayIconDir()
	dir := filepath.Join(root, trayIconFilesVersion)
	if trayIconFiles.dir == dir && trayIconFilesExist(dir) {
		return dir, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for _, file := range trayIconAssets {
		path := filepath.Join(dir, file.name)
		if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, file.data) {
			continue
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, file.data, 0o644); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(tmp)
			return "", err
		}
	}
	trayIconFiles.dir = dir
	pruneTrayIconDirectories(root, dir)
	return dir, nil
}

func trayIconFilesExist(dir string) bool {
	for _, file := range trayIconAssets {
		if info, err := os.Stat(filepath.Join(dir, file.name)); err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// Keep this version and the newest older one, for an older instance still
// running. Only our 24-hex-digit directories are touched.
func pruneTrayIconDirectories(root, current string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	var older []os.FileInfo
	for _, entry := range entries {
		if !entry.IsDir() || filepath.Join(root, entry.Name()) == current || len(entry.Name()) != 24 {
			continue
		}
		if _, err := hex.DecodeString(entry.Name()); err != nil {
			continue
		}
		if info, err := entry.Info(); err == nil {
			older = append(older, info)
		}
	}
	sort.Slice(older, func(i, j int) bool { return older[i].ModTime().After(older[j].ModTime()) })
	if len(older) > 1 {
		for _, info := range older[1:] {
			_ = os.RemoveAll(filepath.Join(root, info.Name()))
		}
	}
}

var trayIconFilesVersion = func() string {
	hash := sha256.New()
	for _, file := range trayIconAssets {
		hash.Write(file.data)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)[:12])
}()
