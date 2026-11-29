package pty

import (
	"errors"

	"golang.org/x/sys/unix"
)

// waitExited blocks until the child pid has exited, leaving it unreaped
// (a kqueue's NOTE_EXIT: macOS has no waitid with WNOWAIT that Go
// reaches): its pid, and its group's id, stay its own until the reap that
// follows. A child that has exited already is answered at once (ESRCH on
// the registration: the parent has not reaped it, so it is a zombie).
// false when it cannot tell: the caller reaps without that guarantee.
func waitExited(pid int) bool {
	kq, err := unix.Kqueue()
	if err != nil {
		return false
	}
	defer unix.Close(kq)
	var ev unix.Kevent_t
	unix.SetKevent(&ev, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
	ev.Fflags = unix.NOTE_EXIT
	out := make([]unix.Kevent_t, 1)
	for {
		n, err := unix.Kevent(kq, []unix.Kevent_t{ev}, out, nil)
		switch {
		case errors.Is(err, unix.ESRCH):
			return true
		case errors.Is(err, unix.EINTR):
			continue
		case err != nil:
			return false
		case n == 1 && out[0].Flags&unix.EV_ERROR != 0:
			return unix.Errno(out[0].Data) == unix.ESRCH
		case n == 1:
			return true
		}
	}
}
