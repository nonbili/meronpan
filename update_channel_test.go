//go:build !android && !ios

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func envMap(pairs map[string]string) func(string) string {
	return func(key string) string { return pairs[key] }
}

func TestDetectChannelFrom(t *testing.T) {
	cases := []struct {
		name        string
		goos        string
		exe         string
		env         map[string]string
		wantKind    string
		wantManaged bool
		wantTarget  string
	}{
		{
			name:        "snap wins over linux path heuristics",
			goos:        "linux",
			exe:         "/snap/meronpan/12/bin/meronpan",
			env:         map[string]string{"SNAP": "/snap/meronpan/12"},
			wantKind:    channelSnap,
			wantManaged: true,
		},
		{
			name:        "flatpak",
			goos:        "linux",
			exe:         "/app/bin/meronpan",
			env:         map[string]string{"FLATPAK_ID": "jp.nonbili.meronpan"},
			wantKind:    channelFlatpak,
			wantManaged: true,
		},
		{
			name:       "appimage targets the image, not the mount",
			goos:       "linux",
			exe:        "/tmp/.mount_meronpanXY/usr/bin/meronpan",
			env:        map[string]string{"APPIMAGE": "/home/u/Apps/Meronpan.AppImage", "APPDIR": "/tmp/.mount_meronpanXY"},
			wantKind:   channelAppImage,
			wantTarget: "/home/u/Apps/Meronpan.AppImage",
		},
		{
			name:       "appimage env inherited from another image",
			goos:       "linux",
			exe:        "/opt/meronpan/meronpan",
			env:        map[string]string{"APPIMAGE": "/home/u/Apps/Other.AppImage", "APPDIR": "/tmp/.mount_otherXY"},
			wantKind:   channelTarball,
			wantTarget: "/opt/meronpan/meronpan",
		},
		{
			name:       "plain linux binary",
			goos:       "linux",
			exe:        "/opt/meronpan/meronpan",
			wantKind:   channelTarball,
			wantTarget: "/opt/meronpan/meronpan",
		},
		{
			name:        "package-maintainer opt-out",
			goos:        "linux",
			exe:         "/usr/bin/meronpan",
			env:         map[string]string{"MERONPAN_DISABLE_SELF_UPDATE": "1"},
			wantKind:    channelTarball,
			wantManaged: true,
			wantTarget:  "/usr/bin/meronpan",
		},
		{
			name:        "appx runs from store directory",
			goos:        "windows",
			exe:         `C:\Program Files\WindowsApps\Meronpan_0.1.0_x64__abc\meronpan.exe`,
			wantKind:    channelAppx,
			wantManaged: true,
		},
		{
			name:       "portable zip has no uninstaller beside it",
			goos:       "windows",
			exe:        `C:\Users\u\Downloads\meronpan\meronpan.exe`,
			wantKind:   channelPortable,
			wantTarget: `C:\Users\u\Downloads\meronpan\meronpan.exe`,
		},
		{
			name:       "macOS app bundle",
			goos:       "darwin",
			exe:        "/Applications/Meronpan.app/Contents/MacOS/meronpan",
			wantKind:   channelDMG,
			wantTarget: "/Applications/Meronpan.app",
		},
		{
			name:     "macOS binary outside a bundle",
			goos:     "darwin",
			exe:      "/Users/u/go/bin/meronpan",
			wantKind: channelUnknown,
		},
		{
			name:     "unsupported OS",
			goos:     "freebsd",
			exe:      "/usr/local/bin/meronpan",
			wantKind: channelUnknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := detectChannelFrom(tc.goos, tc.exe, envMap(tc.env))
			if got.Kind != tc.wantKind {
				t.Errorf("Kind = %q, want %q", got.Kind, tc.wantKind)
			}
			if got.Managed != tc.wantManaged {
				t.Errorf("Managed = %v, want %v", got.Managed, tc.wantManaged)
			}
			if got.Target != tc.wantTarget {
				t.Errorf("Target = %q, want %q", got.Target, tc.wantTarget)
			}
		})
	}
}

func TestSelfUpdateOptOutValues(t *testing.T) {
	for _, value := range []string{"1", "true", "TRUE", " yes ", "on"} {
		channel := detectChannelFrom("linux", "/usr/bin/meronpan", envMap(map[string]string{
			"MERONPAN_DISABLE_SELF_UPDATE": value,
		}))
		if !channel.Managed || channel.SelfUpdatable() {
			t.Errorf("value %q did not disable self-update: %+v", value, channel)
		}
	}
	for _, value := range []string{"", "0", "false", "no", "off", "garbage"} {
		channel := detectChannelFrom("linux", "/usr/bin/meronpan", envMap(map[string]string{
			"MERONPAN_DISABLE_SELF_UPDATE": value,
		}))
		if channel.Managed || !channel.SelfUpdatable() {
			t.Errorf("value %q unexpectedly disabled self-update: %+v", value, channel)
		}
	}
}

func TestDetectChannelFromNSIS(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "meronpan.exe")
	if err := os.WriteFile(exe, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "uninstall.exe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got := detectChannelFrom("windows", exe, envMap(nil))
	if got.Kind != channelNSIS {
		t.Fatalf("Kind = %q, want %q", got.Kind, channelNSIS)
	}
	if got.Target != exe {
		t.Fatalf("Target = %q, want %q", got.Target, exe)
	}
}

func TestDetectChannelFromMAS(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "Meronpan.app")
	exe := filepath.Join(bundle, "Contents", "MacOS", "meronpan")
	receipt := filepath.Join(bundle, "Contents", "_MASReceipt", "receipt")
	for _, p := range []string{exe, receipt} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	channel := detectChannelFrom("darwin", exe, envMap(nil))
	if channel.Kind != channelMAS || !channel.Managed || channel.SelfUpdatable() {
		t.Fatalf("unexpected MAS channel: %+v", channel)
	}

	if err := os.Remove(receipt); err != nil {
		t.Fatal(err)
	}
	if channel := detectChannelFrom("darwin", exe, envMap(nil)); channel.Kind != channelDMG {
		t.Errorf("Kind = %q, want %q", channel.Kind, channelDMG)
	}
}

func TestSelfUpdatable(t *testing.T) {
	cases := []struct {
		channel updateChannel
		want    bool
	}{
		{updateChannel{Kind: channelAppImage, Target: "/x.AppImage"}, true},
		{updateChannel{Kind: channelSnap, Managed: true}, false},
		{updateChannel{Kind: channelUnknown}, false},
		{updateChannel{Kind: channelTarball}, false},
	}
	for _, tc := range cases {
		if got := tc.channel.SelfUpdatable(); got != tc.want {
			t.Errorf("%+v.SelfUpdatable() = %v, want %v", tc.channel, got, tc.want)
		}
	}
}
