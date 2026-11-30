package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWindowsUpdateScriptIncludesRelaunchArgs(t *testing.T) {
	script := windowsUpdateScript(
		`C:\Temp\installer.exe`,
		`C:\Program Files\Meronpan\meronpan.exe`,
		`C:\Users\u\AppData\Roaming\meronpan\update-error.txt`,
		1234,
		2*time.Minute,
		[]string{"--background"},
	)
	if !strings.Contains(script, `/S /D=C:\Program Files\Meronpan`) {
		t.Fatalf("missing NSIS silent args in script:\n%s", script)
	}
	if !strings.Contains(script, `$startInfo.Arguments = '--background'`) {
		t.Fatalf("missing --background relaunch arg in script:\n%s", script)
	}
}

func TestWindowsUpdateFailureReportedAfterRestart(t *testing.T) {
	dir := t.TempDir()
	message := "Windows update failed: elevation cancelled"
	if err := os.WriteFile(windowsUpdateErrorPath(dir), []byte("\ufeff"+message+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	u := newUpdater(&App{stateDir: dir})
	if u.state != updateStateError || u.errMessage != message || u.installError != message {
		t.Fatalf("failure was not restored: state=%q error=%q", u.state, u.errMessage)
	}
	if newUpdater(&App{stateDir: dir}).state != updateStateIdle {
		t.Fatal("failure was reported more than once")
	}
}

func TestExtractExeFromZip(t *testing.T) {
	for _, name := range []string{"release/MERONPAN.EXE", "README.txt"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "update.zip")
			file, err := os.Create(archive)
			if err != nil {
				t.Fatal(err)
			}
			writer := zip.NewWriter(file)
			entry, err := writer.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write([]byte("new executable")); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(dir, "staged.exe")
			err = extractExeFromZip(archive, "meronpan.exe", dest)
			if name == "README.txt" {
				if err == nil {
					t.Fatal("archive without an executable was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(dest)
			if err != nil || string(data) != "new executable" {
				t.Fatalf("extracted payload = %q, error = %v", data, err)
			}
		})
	}
}
