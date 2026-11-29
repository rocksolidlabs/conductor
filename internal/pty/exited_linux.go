package pty

import (
	"errors"

	"golang.org/x/sys/unix"
)

// waitExited blocks until the child pid has exited, leaving it unreaped
// (waitid with WNOWAIT): its pid, and its group's id, stay its own until
// the reap that follows. false when it cannot tell (an error but EINTR):
// the caller reaps without that guarantee.
func waitExited(pid int) bool {
	for {
		var info unix.Siginfo
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if err == nil {
			return true
		}
		if !errors.Is(err, unix.EINTR) {
			return false
		}
	}
}
