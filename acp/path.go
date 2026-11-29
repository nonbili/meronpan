package acp

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var (
	resolvedPATHOnce  sync.Once
	resolvedPATHValue string
)

// ResolvedPATH returns the host PATH augmented with the user's login-shell
// PATH (resolved once with a short timeout) and common agent CLI directories.
func ResolvedPATH() string {
	resolvedPATHOnce.Do(func() {
		resolvedPATHValue = buildResolvedPATH(runtime.GOOS, os.Getenv, loginShellPATH)
	})
	return resolvedPATHValue
}

func buildResolvedPATH(goos string, getenv func(string) string, shellPATH func() string) string {
	var parts []string
	seen := make(map[string]bool)
	addList := func(raw string) {
		for _, p := range filepath.SplitList(raw) {
			p = strings.TrimSpace(p)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			parts = append(parts, p)
		}
	}

	addList(getenv("PATH"))
	if shellPATH != nil {
		addList(shellPATH())
	}
	for _, dir := range commonAgentDirs(goos, getenv) {
		if dir != "" && !seen[dir] {
			seen[dir] = true
			parts = append(parts, dir)
		}
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

const (
	pathSentinelStart = "__MERONPAN_PATH_START__"
	pathSentinelEnd   = "__MERONPAN_PATH_END__"
)

func loginShellPATH() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" {
		return ""
	}
	base := strings.ToLower(filepath.Base(shell))
	// Interactive login shells (-ilc) read ~/.zshrc / ~/.bashrc where tools
	// like nvm and ~/.local/bin are often added. Skip -i for fish/nushell and
	// fall back to -lc if -ilc fails.
	if base != "fish" && base != "nu" && base != "nushell" {
		if path, ok := runShellPATHProbe(shell, shellPATHArgs(shell, true)); ok {
			return path
		}
	}
	if path, ok := runShellPATHProbe(shell, shellPATHArgs(shell, false)); ok {
		return path
	}
	return ""
}

func shellPATHArgs(shell string, interactive bool) []string {
	base := strings.ToLower(filepath.Base(shell))
	switch base {
	case "fish":
		return []string{"-l", "-c", "printf '" + pathSentinelStart + "%s" + pathSentinelEnd + "' (string join : $PATH)"}
	case "nu", "nushell":
		return []string{"-l", "-c", "print -n '" + pathSentinelStart + "'; print -n ($env.PATH | str join ':'); print -n '" + pathSentinelEnd + "'"}
	default:
		flag := "-lc"
		if interactive {
			flag = "-ilc"
		}
		return []string{flag, "printf '" + pathSentinelStart + "%s" + pathSentinelEnd + "' \"$PATH\""}
	}
}

func runShellPATHProbe(shell string, args []string) (string, bool) {
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		return "", false
	}
	defer func() { _ = devNull.Close() }()

	cmd := exec.Command(shell, args...)
	cmd.Stdin = devNull
	configureProcessGroup(cmd)

	outPipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", false
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return "", false
	}

	readDone := make(chan string, 1)
	go func() {
		data := make([]byte, 0, 4096)
		tmp := make([]byte, 4096)
		for len(data) < 64*1024 {
			n, rErr := outPipe.Read(tmp)
			if n > 0 {
				data = append(data, tmp[:n]...)
			}
			if rErr != nil {
				break
			}
		}
		readDone <- string(data)
	}()

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()

	select {
	case err := <-waitDone:
		out := <-readDone
		if err != nil {
			return "", false
		}
		return extractMarkedPATH(out)
	case <-timer.C:
		killProcessTree(cmd)
		<-waitDone
		<-readDone
		return "", false
	}
}

func extractMarkedPATH(out string) (string, bool) {
	start := strings.Index(out, pathSentinelStart)
	if start < 0 {
		return "", false
	}
	rest := out[start+len(pathSentinelStart):]
	end := strings.Index(rest, pathSentinelEnd)
	if end < 0 {
		return "", false
	}
	val := strings.TrimSpace(rest[:end])
	if val == "" {
		return "", false
	}
	return val, true
}

func commonAgentDirs(goos string, getenv func(string) string) []string {
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if goos == "windows" {
		var dirs []string
		if appData := getenv("APPDATA"); appData != "" {
			dirs = append(dirs, filepath.Join(appData, "npm"))
		}
		if localAppData := getenv("LOCALAPPDATA"); localAppData != "" {
			dirs = append(dirs, filepath.Join(localAppData, "Programs"))
		}
		if home != "" {
			dirs = append(dirs,
				filepath.Join(home, ".local", "bin"),
				filepath.Join(home, ".claude", "local"),
			)
		}
		return dirs
	}
	var dirs []string
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".claude", "local"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, "pkg", "npm", "node_modules", ".bin"),
		)
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	return dirs
}

// LookPathIn finds an executable named file inside the directories listed in pathEnv.
func LookPathIn(file, pathEnv string) (string, error) {
	if strings.ContainsAny(file, `/\`) {
		return exec.LookPath(file)
	}
	exts := []string{""}
	if runtime.GOOS == "windows" {
		pathExt := os.Getenv("PATHEXT")
		if pathExt == "" {
			pathExt = ".COM;.EXE;.BAT;.CMD"
		}
		exts = nil
		for _, ext := range strings.Split(pathExt, ";") {
			ext = strings.TrimSpace(ext)
			if ext != "" {
				exts = append(exts, strings.ToLower(ext))
			}
		}
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			continue
		}
		for _, ext := range exts {
			cand := filepath.Join(dir, file+ext)
			info, err := os.Stat(cand)
			if err != nil || info.IsDir() {
				continue
			}
			if runtime.GOOS == "windows" || info.Mode()&0o111 != 0 {
				return cand, nil
			}
		}
	}
	return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
}

func envWithPATH(base []string, pathEnv string, extra []string) []string {
	out := make([]string, 0, len(base)+len(extra)+1)
	replacedPATH := false
	for _, kv := range base {
		if pathEnv != "" && (strings.HasPrefix(kv, "PATH=") || (runtime.GOOS == "windows" && strings.HasPrefix(strings.ToUpper(kv), "PATH="))) {
			out = append(out, "PATH="+pathEnv)
			replacedPATH = true
			continue
		}
		out = append(out, kv)
	}
	if pathEnv != "" && !replacedPATH {
		out = append(out, "PATH="+pathEnv)
	}
	out = append(out, extra...)
	return out
}
