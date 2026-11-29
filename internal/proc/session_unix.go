//go:build unix

package proc

import (
	"errors"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"
)

// Hangup sends SIGHUP to the process group pgid, as a terminal's hang-up
// does: an interactive shell passes it on to its jobs and ends. A group
// gone already is no error.
func Hangup(pgid int) error {
	if pgid <= 0 {
		return nil
	}
	if err := syscall.Kill(-pgid, syscall.SIGHUP); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// LeadsSession reports whether pid leads a terminal session of its own
// (its session's id is its pid), and that session is not this process's:
// the only session EndSession may be asked to end.
func LeadsSession(pid int) bool {
	if pid <= 0 {
		return false
	}
	sid, err := unix.Getsid(pid)
	if err != nil || sid != pid {
		return false
	}
	own, err := unix.Getsid(0)
	return err == nil && own != sid
}

// EndSession sends SIGKILL to every process still in the terminal session
// sid (SessionLeft), and says how many it was sent to. Each is one the
// session's end left: a job a shell put in a group of its own, which the
// end of the shell's group does not reach. A process that left the
// session (its own setsid) is not reached. reaped says the session's
// leader, pid sid, has ended and been waited for: a process listed with
// that pid then leads a session that took the number since, and nothing
// is ended (the number is the kernel's to give again only once no process
// of the old session is left).
func EndSession(sid int, reaped bool) (int, error) {
	pids, err := SessionLeft(sid)
	if err != nil {
		return 0, err
	}
	if reaped && slices.Contains(pids, sid) {
		return 0, nil
	}
	n := 0
	for _, pid := range pids {
		if err := syscall.Kill(pid, syscall.SIGKILL); err == nil {
			n++
		}
	}
	return n, nil
}
