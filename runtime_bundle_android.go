//go:build android

package main

import "path/filepath"

// On Android, MainActivity extracts the bundled lid.176.ftz asset into
// <filesDir>/meronpan/bergamot/runtime/lid.176.ftz before Go initializes so
// native fastText can open it directly from disk.
func mobileBundledRuntimeDir() string {
	return filepath.Join(appStateDir(), "bergamot", "runtime")
}
