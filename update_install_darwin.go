//go:build darwin && !ios

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

func applyUpdate(channel updateChannel, payload, _ string, relaunchArgs []string) error {
	if channel.Kind != channelDMG {
		return fmt.Errorf("update: unsupported channel %q", channel.Kind)
	}
	bundle := channel.Target
	parent := filepath.Dir(bundle)
	if err := ensureWritableDir(parent); err != nil {
		return fmt.Errorf("update: %s is not writable — install the update manually: %w", parent, err)
	}

	mount, err := os.MkdirTemp("", "meronpan-update-mount-")
	if err != nil {
		return err
	}
	defer os.Remove(mount)

	if out, err := exec.Command("hdiutil", "attach", payload,
		"-nobrowse", "-readonly", "-noautoopen", "-mountpoint", mount).CombinedOutput(); err != nil {
		return fmt.Errorf("update: mount failed: %v: %s", err, strings.TrimSpace(string(out)))
	}
	defer func() { _ = exec.Command("hdiutil", "detach", mount, "-force").Run() }()

	source, err := bundleInside(mount)
	if err != nil {
		return err
	}
	if err := verifyBundleSignature(source, bundle); err != nil {
		return err
	}

	staging := filepath.Join(parent, fmt.Sprintf(".meronpan-update-%d.app", os.Getpid()))
	_ = os.RemoveAll(staging)
	if out, err := exec.Command("ditto", source, staging).CombinedOutput(); err != nil {
		_ = os.RemoveAll(staging)
		return fmt.Errorf("update: copy failed: %v: %s", err, strings.TrimSpace(string(out)))
	}

	previous := filepath.Join(parent, fmt.Sprintf(".meronpan-old-%d.app", os.Getpid()))
	_ = os.RemoveAll(previous)
	if err := os.Rename(bundle, previous); err != nil {
		_ = os.RemoveAll(staging)
		return fmt.Errorf("update: could not move the old app aside: %w", err)
	}
	if err := os.Rename(staging, bundle); err != nil {
		_ = os.Rename(previous, bundle)
		_ = os.RemoveAll(staging)
		return fmt.Errorf("update: could not move the new app into place: %w", err)
	}
	_ = os.RemoveAll(previous)

	argv := []string{"/usr/bin/open", "-n", bundle}
	if len(relaunchArgs) > 0 {
		argv = append(argv, "--args")
		argv = append(argv, relaunchArgs...)
	}
	return scheduleRelaunch(argv...)
}

func bundleInside(mount string) (string, error) {
	entries, err := os.ReadDir(mount)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".app") {
			return filepath.Join(mount, entry.Name()), nil
		}
	}
	return "", fmt.Errorf("update: no .app found in the downloaded disk image")
}

var teamIdentifierPattern = regexp.MustCompile(`(?m)^TeamIdentifier=(.+)$`)

func verifyBundleSignature(candidate, current string) error {
	if out, err := exec.Command("codesign", "--verify", "--deep", "--strict", candidate).CombinedOutput(); err != nil {
		return fmt.Errorf("update: the downloaded app is not correctly signed: %s", strings.TrimSpace(string(out)))
	}
	expected := teamIdentifier(current)
	if expected == "" || expected == "not set" {
		return nil
	}
	if got := teamIdentifier(candidate); got != expected {
		return fmt.Errorf("update: the downloaded app is signed by %q, expected %q", got, expected)
	}
	return nil
}

func teamIdentifier(bundle string) string {
	out, err := exec.Command("codesign", "-dv", "--verbose=4", bundle).CombinedOutput()
	if err != nil {
		return ""
	}
	match := teamIdentifierPattern.FindSubmatch(out)
	if match == nil {
		return ""
	}
	return strings.TrimSpace(string(match[1]))
}
