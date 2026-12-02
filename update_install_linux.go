//go:build linux && !android

package main

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func applyUpdate(channel updateChannel, payload, _ string, relaunchArgs []string) error {
	if err := replaceTarget(channel, payload); err != nil {
		return err
	}
	argv := append([]string{channel.Target}, relaunchArgs...)
	return scheduleRelaunch(argv...)
}

// bergamotHelperName is the native translation helper shipped next to the
// binary in the Linux tarball.
const bergamotHelperName = "meronpan-bergamot"

func replaceTarget(channel updateChannel, payload string) error {
	return replaceTargetWithElevation(channel, payload, installWithPolicyKit)
}

func replaceTargetWithElevation(channel updateChannel, payload string, elevate func(string, string, string) error) error {
	target := channel.Target
	if !channel.SelfUpdatable() || (channel.Kind != channelAppImage && channel.Kind != channelTarball) {
		return fmt.Errorf("update: unsupported channel %q", channel.Kind)
	}
	parent := filepath.Dir(target)
	if err := ensureWritableDir(parent); err != nil {
		if errors.Is(err, os.ErrPermission) {
			dir, err := os.MkdirTemp("", "meronpan-update-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(dir)
			staging := filepath.Join(dir, "meronpan")
			helperStaging := filepath.Join(dir, bergamotHelperName)
			hasHelper, err := stageLinuxUpdate(channel, payload, staging, helperStaging)
			if err != nil {
				return err
			}
			if !hasHelper {
				helperStaging = ""
			}
			return elevate(staging, helperStaging, target)
		}
		return fmt.Errorf("update: %s is not writable — install the update manually: %w", parent, err)
	}

	staging := filepath.Join(parent, fmt.Sprintf(".meronpan-update-%d", os.Getpid()))
	helperStaging := filepath.Join(parent, fmt.Sprintf(".meronpan-bergamot-update-%d", os.Getpid()))
	cleanup := func() {
		_ = os.Remove(staging)
		_ = os.Remove(helperStaging)
	}
	cleanup()

	hasHelper, err := stageLinuxUpdate(channel, payload, staging, helperStaging)
	if err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(staging, 0o755); err != nil {
		cleanup()
		return err
	}
	// The tarball ships the native translation helper next to the binary; move
	// it into place first so the relaunched app finds a matching helper.
	if hasHelper {
		if err := os.Chmod(helperStaging, 0o755); err != nil {
			cleanup()
			return err
		}
		if err := os.Rename(helperStaging, filepath.Join(parent, bergamotHelperName)); err != nil {
			cleanup()
			return fmt.Errorf("update: could not install %s: %w", bergamotHelperName, err)
		}
	}
	if err := os.Rename(staging, target); err != nil {
		cleanup()
		return fmt.Errorf("update: could not replace %s: %w", target, err)
	}
	return nil
}

// stageLinuxUpdate writes the new binary to staging and, for tarballs that ship
// it, the native translation helper to helperStaging. It reports whether a
// helper was staged.
func stageLinuxUpdate(channel updateChannel, payload, staging, helperStaging string) (bool, error) {
	switch channel.Kind {
	case channelAppImage:
		return false, copyFile(payload, staging, 0o755)
	case channelTarball:
		found, err := extractFilesFromTarGz(payload, map[string]string{
			"meronpan":         staging,
			bergamotHelperName: helperStaging,
		})
		if err != nil {
			return false, err
		}
		if !found["meronpan"] {
			_ = os.Remove(helperStaging)
			return false, fmt.Errorf("update: meronpan not found in the downloaded archive")
		}
		return found[bergamotHelperName], nil
	default:
		return false, fmt.Errorf("update: unsupported channel %q", channel.Kind)
	}
}

// extractFilesFromTarGz copies the regular files whose base names are keys of
// dests to the mapped paths, and reports which names it found.
func extractFilesFromTarGz(archive string, dests map[string]string) (map[string]bool, error) {
	file, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	found := make(map[string]bool, len(dests))
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return found, nil
		}
		if err != nil {
			return nil, err
		}
		name := filepath.Base(header.Name)
		dest, ok := dests[name]
		if header.Typeflag != tar.TypeReg || !ok || found[name] {
			continue
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return nil, err
		}
		if _, err := io.Copy(out, reader); err != nil {
			_ = out.Close()
			return nil, err
		}
		if err := out.Close(); err != nil {
			return nil, err
		}
		found[name] = true
	}
}
