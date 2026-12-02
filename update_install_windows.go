package main

import (
	"archive/zip"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

const (
	oldExeSuffix   = ".old"
	createNoWindow = 0x08000000
	// bergamotHelperExe is the native translation helper shipped next to
	// meronpan.exe in the portable zip.
	bergamotHelperExe = "meronpan-bergamot.exe"
)

var errNotInArchive = errors.New("not found in the downloaded archive")

func applyUpdate(channel updateChannel, payload, stateDir string, relaunchArgs []string) error {
	switch channel.Kind {
	case channelNSIS:
		return runSilentInstaller(payload, channel.Target, stateDir, relaunchArgs)
	case channelPortable:
		return replacePortableExe(payload, channel.Target, stateDir, relaunchArgs)
	default:
		return fmt.Errorf("update: unsupported channel %q", channel.Kind)
	}
}

func runSilentInstaller(installer, exe, stateDir string, relaunchArgs []string) error {
	if _, err := os.Stat(installer); err != nil {
		return fmt.Errorf("update: installer unavailable: %w", err)
	}
	return startWindowsUpdateHelper(installer, exe, stateDir, relaunchArgs)
}

func startWindowsUpdateHelper(installer, exe, stateDir string, relaunchArgs []string) error {
	script := windowsUpdateScript(installer, exe, windowsUpdateErrorPath(stateDir), os.Getpid(), 2*time.Minute, relaunchArgs)
	cmd := exec.Command("powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-EncodedCommand", encodePowerShellCommand(script))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow | 0x00000200 /* CREATE_NEW_PROCESS_GROUP */}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("update: could not start update helper: %w", err)
	}
	return cmd.Process.Release()
}

func windowsUpdateErrorPath(stateDir string) string {
	if stateDir == "" {
		stateDir = appStateDir()
	}
	return filepath.Join(stateDir, "update-error.txt")
}

func pendingUpdateError(stateDir string) string {
	path := windowsUpdateErrorPath(stateDir)
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	_ = os.Remove(path)
	return strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
}

func powerShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func encodePowerShellCommand(script string) string {
	units := utf16.Encode([]rune(script))
	data := make([]byte, 2*len(units))
	for i, unit := range units {
		binary.LittleEndian.PutUint16(data[2*i:], unit)
	}
	return base64.StdEncoding.EncodeToString(data)
}

func windowsUpdateScript(installer, exe, errorPath string, pid int, wait time.Duration, relaunchArgs []string) string {
	install := ""
	if installer != "" {
		install = fmt.Sprintf(`
    $installer = Start-Process -FilePath %s -ArgumentList %s -Verb RunAs -Wait -PassThru
    if ($installer.ExitCode -ne 0) { throw "Installer exited with code $($installer.ExitCode)" }
`, powerShellQuote(installer), powerShellQuote("/S /D="+filepath.Dir(exe)))
	}
	argLine := ""
	fallbackArgs := ""
	if len(relaunchArgs) > 0 {
		joined := strings.Join(relaunchArgs, " ")
		argLine = fmt.Sprintf("\n    $startInfo.Arguments = %s", powerShellQuote(joined))
		fallbackArgs = fmt.Sprintf(" -ArgumentList %s", powerShellQuote(joined))
	}
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$exe = %s
$errorPath = %s
function Write-UpdateError([string]$message) {
    try {
        Set-Content -LiteralPath $errorPath -Value ("Windows update failed: " + $message) -Encoding UTF8
    } catch { }
}
$deadline = [DateTime]::UtcNow.AddMilliseconds(%d)
while (Get-Process -Id %d -ErrorAction SilentlyContinue) {
    if ([DateTime]::UtcNow -ge $deadline) {
        Write-UpdateError 'Timed out waiting for Meronpan to exit. Please restart Meronpan and try the update again.'
        exit 1
    }
    Start-Sleep -Milliseconds 200
}
try {
%s
} catch {
    Write-UpdateError $_.Exception.Message
}
try {
    $startInfo = New-Object System.Diagnostics.ProcessStartInfo
    $startInfo.FileName = $exe
    $startInfo.WorkingDirectory = [System.IO.Path]::GetDirectoryName($exe)%s
    $startInfo.UseShellExecute = $true
    [void][System.Diagnostics.Process]::Start($startInfo)
} catch {
    try {
        Start-Process -FilePath $exe%s
    } catch {
        Write-UpdateError $_.Exception.Message
    }
}
`, powerShellQuote(exe), powerShellQuote(errorPath), wait.Milliseconds(), pid, install, argLine, fallbackArgs)
}

func replacePortableExe(archive, exe, stateDir string, relaunchArgs []string) error {
	parent := filepath.Dir(exe)
	if err := ensureWritableDir(parent); err != nil {
		return fmt.Errorf("update: %s is not writable — install the update manually: %w", parent, err)
	}

	staging := filepath.Join(parent, fmt.Sprintf(".meronpan-update-%d.exe", os.Getpid()))
	_ = os.Remove(staging)
	if err := extractExeFromZip(archive, filepath.Base(exe), staging); err != nil {
		_ = os.Remove(staging)
		return err
	}

	// Install the translation helper first, so the relaunched app finds a
	// matching one. Older archives without it leave the installed one alone.
	helper := filepath.Join(parent, bergamotHelperExe)
	helperStaging := filepath.Join(parent, fmt.Sprintf(".meronpan-bergamot-update-%d.exe", os.Getpid()))
	_ = os.Remove(helperStaging)
	restoreHelper := func() {}
	switch err := extractExeFromZip(archive, bergamotHelperExe, helperStaging); {
	case err == nil:
		previousHelper := helper + oldExeSuffix
		_ = os.Remove(previousHelper)
		hadHelper := os.Rename(helper, previousHelper) == nil
		if err := os.Rename(helperStaging, helper); err != nil {
			if hadHelper {
				_ = os.Rename(previousHelper, helper)
			}
			_ = os.Remove(helperStaging)
			_ = os.Remove(staging)
			return fmt.Errorf("update: could not install %s: %w", bergamotHelperExe, err)
		}
		restoreHelper = func() {
			_ = os.Remove(helper)
			if hadHelper {
				_ = os.Rename(previousHelper, helper)
			}
		}
	case errors.Is(err, errNotInArchive):
		_ = os.Remove(helperStaging)
	default:
		_ = os.Remove(helperStaging)
		_ = os.Remove(staging)
		return err
	}

	previous := exe + oldExeSuffix
	_ = os.Remove(previous)
	if err := os.Rename(exe, previous); err != nil {
		restoreHelper()
		_ = os.Remove(staging)
		return fmt.Errorf("update: could not move the old executable aside: %w", err)
	}
	if err := os.Rename(staging, exe); err != nil {
		_ = os.Rename(previous, exe)
		restoreHelper()
		_ = os.Remove(staging)
		return fmt.Errorf("update: could not move the new executable into place: %w", err)
	}

	return startWindowsUpdateHelper("", exe, stateDir, relaunchArgs)
}

func extractExeFromZip(archive, name, dest string) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, entry := range reader.File {
		if entry.FileInfo().IsDir() || !strings.EqualFold(filepath.Base(entry.Name), name) {
			continue
		}
		source, err := entry.Open()
		if err != nil {
			return err
		}
		defer source.Close()
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, source); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	}
	return fmt.Errorf("update: %s %w", name, errNotInArchive)
}

func sweepReplacedExecutable() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	_ = os.Remove(exe + oldExeSuffix)
	_ = os.Remove(filepath.Join(filepath.Dir(exe), bergamotHelperExe+oldExeSuffix))
}
