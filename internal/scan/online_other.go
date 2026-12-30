//go:build !windows

package scan

func onlineOnly(string) bool { return false }
