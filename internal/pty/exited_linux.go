package pty

import (
	"bytes"
	"errors"
	"os"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// ordersSignals says the exit can be seen here with the process left
// unreaped, so its group's signals are ordered against the reap (wait).
const ordersSignals = true

// waitExited blocks until the child pid has exited, leaving it unreaped
// (waitid with WNOWAIT): its pid, and its group's id, stay its own until
// the reap that follows. false when it cannot tell (an error but EINTR):
// the caller asks zombieWait.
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

// zombieWait is waitExited's fallback: the process's own state read
// (/proc/<pid>/stat) until it is a zombie, exited and not reaped, which
// keeps no descriptor of the caller's and leaves it unreaped. false when
// the state cannot be read: nobody can tell then.
func zombieWait(pid int) bool {
	path := "/proc/" + strconv.Itoa(pid) + "/stat"
	for {
		b, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		i := bytes.LastIndexByte(b, ')')
		if i < 0 || i+2 >= len(b) {
			return false
		}
		if b[i+2] == 'Z' {
			return true
		}
		time.Sleep(zombiePoll)
	}
}
