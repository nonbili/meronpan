//go:build darwin && !ios

package appletranslate

import "syscall"

const minMacOSMajor = 26

func osSupported() bool {
	ver, err := syscall.Sysctl("kern.osproductversion")
	if err != nil {
		return false
	}
	return parseMajorVersion(ver) >= minMacOSMajor
}
