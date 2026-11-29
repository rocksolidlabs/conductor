package pty

import (
	"errors"
	"time"

	"golang.org/x/sys/unix"
)

// ordersSignals says the exit can be seen here with the process left
// unreaped, so its group's signals are ordered against the reap (wait).
const ordersSignals = true

// sZomb is the state of a process that has exited and is not reaped yet
// (SZOMB, the kernel's sys/proc.h).
const sZomb = 5

// waitExited blocks until the child pid has exited, leaving it unreaped
// (a kqueue's NOTE_EXIT: macOS has no waitid with WNOWAIT that Go
// reaches): its pid, and its group's id, stay its own until the reap that
// follows. A child that has exited already is answered at once (ESRCH on
// the registration: the parent has not reaped it, so it is a zombie).
// false when it cannot tell (the kqueue cannot be made, the registration
// fails otherwise): the caller asks zombieWait.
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

// zombieWait is waitExited's fallback: the kernel asked for the process's
// state (its kern.proc.pid record) until it is a zombie, exited and not
// reaped, which keeps no descriptor of the caller's and leaves it
// unreaped. false when the record cannot be read: nobody can tell then.
func zombieWait(pid int) bool {
	for {
		p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
		if err != nil || int(p.Proc.P_pid) != pid {
			return false
		}
		if p.Proc.P_stat == sZomb {
			return true
		}
		time.Sleep(zombiePoll)
	}
}
