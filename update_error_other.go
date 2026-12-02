//go:build !windows && !android && !ios

package main

func pendingUpdateError(string) string { return "" }
