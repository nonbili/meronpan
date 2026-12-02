//go:build !android && !ios

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDesktopEntry(t *testing.T) {
	entry := desktopEntry("/home/u/My Apps/meronpan.appimage")
	for _, line := range []string{
		"Type=Application",
		"Name=Meronpan",
		`Exec="/home/u/My Apps/meronpan.appimage"`,
		"Icon=meronpan",
		"Terminal=false",
		"Categories=Utility;",
		"StartupWMClass=" + desktopProgramName,
	} {
		if !strings.Contains(entry, "\n"+line+"\n") {
			t.Errorf("desktop entry lacks %q:\n%s", line, entry)
		}
	}
	if strings.Contains(entry, "%U") {
		t.Errorf("desktop entry must not contain %%U:\n%s", entry)
	}
	if strings.Contains(entry, "MimeType=") {
		t.Errorf("desktop entry must not contain MimeType:\n%s", entry)
	}
}

func TestDesktopExecArg(t *testing.T) {
	if got := desktopExecArg("/usr/bin/meronpan"); got != "/usr/bin/meronpan" {
		t.Errorf("plain path = %q, want unquoted", got)
	}
	if got := desktopExecArg("/home/u/My Apps/meronpan"); got != `"/home/u/My Apps/meronpan"` {
		t.Errorf("spaced path = %q, want quoted", got)
	}
}

func TestWriteIfChangedReplacesAReadOnlyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "applications", "meronpan.desktop")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("Icon=/somewhere/else\n"), 0o444); err != nil {
		t.Fatal(err)
	}

	writeIfChanged(path, []byte("Icon=meronpan\n"))

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "Icon=meronpan\n" {
		t.Fatalf("the read-only entry was left as it was: %q", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %v, want 0644", info.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestWriteIfChangedLeavesAnUpToDateFileAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meronpan.desktop")
	if err := os.WriteFile(path, []byte("same"), 0o444); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(path)
	writeIfChanged(path, []byte("same"))
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || after.Mode().Perm() != 0o444 {
		t.Fatal("an unchanged file must not be replaced")
	}
}

func TestDesktopLaunchTarget(t *testing.T) {
	mount := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(mount); err == nil {
		mount = resolved
	}
	inside := filepath.Join(mount, "usr", "bin", "meronpan")
	if err := os.MkdirAll(filepath.Dir(inside), 0o755); err != nil {
		t.Fatal(err)
	}
	const image = "/home/u/AppImages/meronpan.appimage"

	tests := []struct {
		name string
		exe  string
		env  map[string]string
		want string
	}{
		{name: "plain install", exe: "/opt/meronpan/meronpan", want: "/opt/meronpan/meronpan"},
		{
			name: "appimage launches the image, not the mount",
			exe:  inside,
			env:  map[string]string{"APPIMAGE": image, "APPDIR": mount},
			want: image,
		},
		{
			name: "inherited from an unrelated appimage",
			exe:  "/opt/meronpan/meronpan",
			env:  map[string]string{"APPIMAGE": "/home/u/Other.AppImage", "APPDIR": mount},
			want: "/opt/meronpan/meronpan",
		},
		{
			name: "sibling directory sharing the mount prefix",
			exe:  mount + "-other/meronpan",
			env:  map[string]string{"APPIMAGE": image, "APPDIR": mount},
			want: mount + "-other/meronpan",
		},
		{
			name: "no APPDIR",
			exe:  inside,
			env:  map[string]string{"APPIMAGE": image},
			want: inside,
		},
		{
			name: "relative APPIMAGE",
			exe:  inside,
			env:  map[string]string{"APPIMAGE": "meronpan.appimage", "APPDIR": mount},
			want: inside,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := desktopLaunchTarget(tt.exe, func(key string) string { return tt.env[key] })
			if got != tt.want {
				t.Errorf("desktopLaunchTarget = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestShouldInstallDesktopEntry(t *testing.T) {
	tests := []struct {
		name string
		goos string
		env  map[string]string
		want bool
	}{
		{name: "linux release", goos: "linux", want: true},
		{name: "darwin skipped", goos: "darwin", want: false},
		{name: "windows skipped", goos: "windows", want: false},
		{name: "wails dev FRONTEND_DEVSERVER_URL", goos: "linux", env: map[string]string{"FRONTEND_DEVSERVER_URL": "http://localhost:9246"}, want: false},
		{name: "wails dev devserver", goos: "linux", env: map[string]string{"devserver": "1"}, want: false},
		{name: "wails dev frontenddevserverurl", goos: "linux", env: map[string]string{"frontenddevserverurl": "http://localhost:9246"}, want: false},
		{name: "flatpak skipped", goos: "linux", env: map[string]string{"FLATPAK_ID": "jp.nonbili.meronpan"}, want: false},
		{name: "snap skipped", goos: "linux", env: map[string]string{"SNAP_NAME": "meronpan"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shouldInstallDesktopEntry(tt.goos, func(key string) string { return tt.env[key] })
			if got != tt.want {
				t.Errorf("shouldInstallDesktopEntry = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLinuxProgramName(t *testing.T) {
	t.Setenv("FRONTEND_DEVSERVER_URL", "")
	t.Setenv("devserver", "")
	t.Setenv("frontenddevserverurl", "")
	if got := linuxProgramName(); got != desktopProgramName {
		t.Fatalf("release linuxProgramName() = %q, want %q", got, desktopProgramName)
	}

	t.Setenv("FRONTEND_DEVSERVER_URL", "http://localhost:9246")
	if got := linuxProgramName(); got != "" {
		t.Fatalf("dev linuxProgramName() = %q, want empty", got)
	}
}

func TestInstallDesktopEntryWritesToTempXDG(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux-only integration check")
	}
	dataHome := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("FRONTEND_DEVSERVER_URL", "")
	t.Setenv("devserver", "")
	t.Setenv("frontenddevserverurl", "")
	t.Setenv("FLATPAK_ID", "")
	t.Setenv("SNAP_NAME", "")

	installDesktopEntry()

	iconBytes, err := os.ReadFile(filepath.Join(dataHome, "icons", "meronpan.png"))
	if err != nil {
		t.Fatalf("read installed icon: %v", err)
	}
	if !bytes.Equal(iconBytes, appIconPNG) {
		t.Fatalf("installed icon bytes do not match embedded appIconPNG")
	}
	desktopBytes, err := os.ReadFile(filepath.Join(dataHome, "applications", "meronpan.desktop"))
	if err != nil {
		t.Fatalf("read installed desktop entry: %v", err)
	}
	if !strings.Contains(string(desktopBytes), "StartupWMClass=meronpan\n") {
		t.Fatalf("unexpected desktop entry:\n%s", string(desktopBytes))
	}
}
