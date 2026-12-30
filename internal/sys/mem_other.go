//go:build !windows

package sys

// Memory is made up during development.
func Memory() uint64 { return 32 << 30 }

// OnBattery is a question for real PCs.
func OnBattery() bool { return false }
