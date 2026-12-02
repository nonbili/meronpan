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

func replaceTarget(channel updateChannel, payload string) error {
	return replaceTargetWithElevation(channel, payload, installWithPolicyKit)
}

func replaceTargetWithElevation(channel updateChannel, payload string, elevate func(string, string) error) error {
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
			if err := stageLinuxUpdate(channel, payload, staging); err != nil {
				return err
			}
			return elevate(staging, target)
		}
		return fmt.Errorf("update: %s is not writable — install the update manually: %w", parent, err)
	}

	staging := filepath.Join(parent, fmt.Sprintf(".meronpan-update-%d", os.Getpid()))
	_ = os.Remove(staging)

	if err := stageLinuxUpdate(channel, payload, staging); err != nil {
		_ = os.Remove(staging)
		return err
	}

	if err := os.Chmod(staging, 0o755); err != nil {
		_ = os.Remove(staging)
		return err
	}
	if err := os.Rename(staging, target); err != nil {
		_ = os.Remove(staging)
		return fmt.Errorf("update: could not replace %s: %w", target, err)
	}
	return nil
}

func stageLinuxUpdate(channel updateChannel, payload, staging string) error {
	switch channel.Kind {
	case channelAppImage:
		return copyFile(payload, staging, 0o755)
	case channelTarball:
		return extractBinaryFromTarGz(payload, "meronpan", staging)
	default:
		return fmt.Errorf("update: unsupported channel %q", channel.Kind)
	}
}

func extractBinaryFromTarGz(archive, name, dest string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gz.Close()

	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return fmt.Errorf("update: %s not found in the downloaded archive", name)
		}
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg || filepath.Base(header.Name) != name {
			continue
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, reader); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	}
}
