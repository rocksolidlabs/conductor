//go:build !linux && !darwin

package pty

// waitExited cannot wait for an exit without the reap here: the caller
// reaps without that guarantee.
func waitExited(int) bool { return false }
