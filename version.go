package main

import (
	"runtime"
	"strconv"
	"strings"
)

// updateUserAgent identifies Meronpan in requests to GitHub (update checks,
// downloads and the changelog feed).
func updateUserAgent() string {
	return "Meronpan/" + appVersion() + " (" + runtime.GOOS + "; " + runtime.GOARCH + ")"
}

// compareVersions orders two dotted numeric versions ("0.1.12", "v0.2.0"),
// returning -1, 0 or 1. A leading "v" is ignored, missing components count as
// zero (so "0.2" == "0.2.0"), and any non-numeric component compares as zero.
func compareVersions(a, b string) int {
	left := versionParts(a)
	right := versionParts(b)
	for i := 0; i < len(left) || i < len(right); i++ {
		var lv, rv int
		if i < len(left) {
			lv = left[i]
		}
		if i < len(right) {
			rv = right[i]
		}
		if lv != rv {
			if lv < rv {
				return -1
			}
			return 1
		}
	}
	return 0
}

func versionParts(version string) []int {
	trimmed := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if index := strings.IndexAny(trimmed, "-+"); index >= 0 {
		trimmed = trimmed[:index]
	}
	if trimmed == "" {
		return nil
	}
	fields := strings.Split(trimmed, ".")
	parts := make([]int, 0, len(fields))
	for _, field := range fields {
		value, err := strconv.Atoi(field)
		if err != nil {
			value = 0
		}
		parts = append(parts, value)
	}
	return parts
}
