//go:build !android && !ios && !(embedhelper && (linux || windows))

package bergamot

// embeddedHelper is empty in development builds and on macOS, where the helper
// ships inside the signed app bundle next to the main binary.
var embeddedHelper []byte
