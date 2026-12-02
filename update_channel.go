//go:build !android && !ios

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Install channels the desktop app can be running from. The kind decides both
// which asset the updater downloads and how it is applied.
const (
	channelDMG      = "dmg"      // macOS .app inside /Applications, shipped as a .dmg
	channelMAS      = "mas"      // macOS .app installed from the Mac App Store
	channelAppImage = "appimage" // single-file Linux AppImage
	channelTarball  = "tarball"  // raw Linux binary from the .tar.gz
	channelNSIS     = "nsis"     // Windows install from the NSIS installer
	channelPortable = "portable" // Windows loose meronpan.exe from the portable zip
	channelSnap     = "snap"
	channelFlatpak  = "flatpak"
	channelAppx     = "appx"
	channelUnknown  = "unknown"
)

// updateChannel describes how this copy of Meronpan was installed.
type updateChannel struct {
	// Kind is one of the channel* constants above.
	Kind string
	// Managed is true when a package manager owns updates, either because a
	// store was detected or MERONPAN_DISABLE_SELF_UPDATE opted out explicitly.
	Managed bool
	// Target is what an update replaces: the .app bundle root on macOS, the
	// AppImage file on Linux, the executable elsewhere. Empty when Managed.
	Target string
}

// SelfUpdatable reports whether this channel supports in-app updates.
func (c updateChannel) SelfUpdatable() bool {
	return !c.Managed && c.Target != "" && c.Kind != channelUnknown
}

// detectChannel inspects the environment and the running executable's path to
// work out which packaging this build came from.
func detectChannel() updateChannel {
	exe, err := os.Executable()
	if err != nil {
		return updateChannel{Kind: channelUnknown}
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return detectChannelFrom(runtime.GOOS, exe, os.Getenv)
}

// detectChannelFrom is the testable core of detectChannel.
func detectChannelFrom(goos, exe string, getenv func(string) string) (channel updateChannel) {
	defer func() {
		if envFlagEnabled(getenv("MERONPAN_DISABLE_SELF_UPDATE")) {
			channel.Managed = true
		}
	}()

	if getenv("SNAP") != "" || getenv("SNAP_NAME") != "" {
		return updateChannel{Kind: channelSnap, Managed: true}
	}
	if getenv("FLATPAK_ID") != "" {
		return updateChannel{Kind: channelFlatpak, Managed: true}
	}

	switch goos {
	case "windows":
		if strings.Contains(strings.ToLower(exe), `\windowsapps\`) {
			return updateChannel{Kind: channelAppx, Managed: true}
		}
		if fileExists(filepath.Join(filepath.Dir(exe), "uninstall.exe")) {
			return updateChannel{Kind: channelNSIS, Target: exe}
		}
		return updateChannel{Kind: channelPortable, Target: exe}

	case "darwin":
		bundle := appBundleRoot(exe)
		if bundle == "" {
			return updateChannel{Kind: channelUnknown}
		}
		if fileExists(filepath.Join(bundle, "Contents", "_MASReceipt", "receipt")) {
			return updateChannel{Kind: channelMAS, Managed: true}
		}
		return updateChannel{Kind: channelDMG, Target: bundle}

	case "linux":
		if image := appImagePath(exe, getenv); image != "" {
			return updateChannel{Kind: channelAppImage, Target: image}
		}
		return updateChannel{Kind: channelTarball, Target: exe}
	}

	return updateChannel{Kind: channelUnknown}
}

func envFlagEnabled(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// appBundleRoot walks up from a macOS executable at
// <root>/Meronpan.app/Contents/MacOS/meronpan and returns <root>/Meronpan.app.
func appBundleRoot(exe string) string {
	dir := filepath.Dir(exe)
	for i := 0; i < 3 && dir != "" && dir != "/" && dir != "."; i++ {
		if strings.HasSuffix(dir, ".app") {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	return ""
}
