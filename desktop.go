//go:build !android && !ios

package main

import (
	"crypto/sha256"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// desktopProgramName is the name the windows announce themselves under (the
// Wayland app_id and the X11 WM_CLASS), and so what StartupWMClass has to say
// for the shell to tie a window to the launcher.
const desktopProgramName = "meronpan"

func isWailsDevLaunchEnv(getenv func(string) string) bool {
	return getenv("FRONTEND_DEVSERVER_URL") != "" ||
		getenv("devserver") != "" ||
		getenv("frontenddevserverurl") != ""
}

func isWailsDevLaunch() bool {
	return isWailsDevLaunchEnv(os.Getenv)
}

// linuxProgramName is desktopProgramName for release builds. Dev launches keep
// the name GTK derives, so they stay apart from an installed copy in the dock.
func linuxProgramName() string {
	if isWailsDevLaunch() {
		return ""
	}
	return desktopProgramName
}

// shouldInstallDesktopEntry reports whether Meronpan should write its own XDG
// desktop entry and icon. Non-Linux hosts, dev launches, and Flatpak/Snap
// sandboxes (which install their own entries outside the sandbox) are skipped.
func shouldInstallDesktopEntry(goos string, getenv func(string) string) bool {
	if goos != "linux" {
		return false
	}
	if isWailsDevLaunchEnv(getenv) {
		return false
	}
	return getenv("FLATPAK_ID") == "" && getenv("SNAP_NAME") == ""
}

// installDesktopEntry writes a .desktop file and icon into the user's XDG data
// dir so GNOME/KDE/etc. show Meronpan's icon in the dock and switcher. Safe to
// call on every startup: it only rewrites files when their content has changed.
func installDesktopEntry() {
	if !shouldInstallDesktopEntry(runtime.GOOS, os.Getenv) {
		return
	}

	exe, err := os.Executable()
	if err != nil {
		return
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return
	}

	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		dataHome = filepath.Join(home, ".local", "share")
	}

	iconPath := filepath.Join(dataHome, "icons", "meronpan.png")
	desktopPath := filepath.Join(dataHome, "applications", "meronpan.desktop")

	writeIfChanged(iconPath, appIconPNG)
	desktop := desktopEntry(desktopLaunchTarget(exe, os.Getenv))
	writeIfChanged(desktopPath, []byte(desktop))

	if bin, err := exec.LookPath("update-desktop-database"); err == nil {
		appsDir := filepath.Join(dataHome, "applications")
		go func() { _ = exec.Command(bin, appsDir).Run() }()
	}
}

// desktopEntry renders the .desktop file launching target.
func desktopEntry(target string) string {
	return fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Meronpan
Comment=Local translator and MCP server
Exec=%s
Icon=meronpan
Terminal=false
Categories=Utility;
StartupWMClass=%s
`, desktopExecArg(target), desktopProgramName)
}

// writeIfChanged makes path hold data, leaving a file that already does alone.
// The file is atomically replaced via rename so read-only integrator entries
// can still be updated. Write failures are logged.
func writeIfChanged(path string, data []byte) {
	if existing, err := os.ReadFile(path); err == nil {
		if sha256.Sum256(existing) == sha256.Sum256(data) {
			return
		}
	}
	if err := writeFileAtomic(path, data, 0o644, 0o755); err != nil {
		log.Printf("desktop entry: cannot write %s: %v", path, err)
	}
}

func writeFileAtomic(path string, data []byte, filePerm, dirPerm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".meronpan-tmp-*")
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
	if err := tmp.Chmod(filePerm); err != nil {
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

// desktopLaunchTarget returns the path the launcher should execute. That is
// the executable, except inside an AppImage: there exe sits in the image's
// temporary mount, which is gone once the app quits, and the image itself is
// what has to be started.
func desktopLaunchTarget(exe string, getenv func(string) string) string {
	if image := appImagePath(exe, getenv); image != "" {
		return image
	}
	return exe
}

// appImagePath returns the path of the AppImage exe runs from, or "" when it
// is not running from one. The runtime exports the image's path as APPIMAGE
// and its mount as APPDIR.
//
// Both are inherited by child processes, so a copy merely started from
// another AppImage sees them too; they only count when exe is inside APPDIR.
func appImagePath(exe string, getenv func(string) string) string {
	image, appDir := getenv("APPIMAGE"), getenv("APPDIR")
	if image == "" || appDir == "" || !filepath.IsAbs(image) {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(appDir); err == nil {
		appDir = resolved
	}
	rel, err := filepath.Rel(appDir, exe)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return image
}

func desktopExecArg(path string) string {
	if strings.ContainsAny(path, " \t\n\"'\\") {
		return strconv.Quote(path)
	}
	return path
}
