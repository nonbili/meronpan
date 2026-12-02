//go:build android

package main

// On Android, Bergamot WASM + fastText LID runtime files are packaged in the
// APK's assets/bergamot-runtime/ directory and streamed directly by
// MainActivity.serveBergamotAsset via AssetManager.open().
func mobileBundledRuntimeDir() string {
	return ""
}
