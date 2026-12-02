//go:build !darwin && !ios

package appletranslate

func osSupported() bool {
	return false
}
