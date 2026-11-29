//go:build !linux && !darwin

package pty

// ordersSignals is false here: the exit cannot be seen with the process
// left unreaped, so a group signal is not ordered against the reap (as
// before the order was made on Linux and macOS): one checked just before
// the reap may be sent just after it.
const ordersSignals = false

// waitExited cannot wait for an exit without the reap here.
func waitExited(int) bool { return false }

// zombieWait cannot tell either.
func zombieWait(int) bool { return false }
