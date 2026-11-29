package proc

import "os"

// SessionLeft is the processes still in the terminal session sid (the
// session a terminal's first process leads, its id that process's pid),
// this process left out: what a terminal's end left running, a shell's
// background jobs in process groups of their own among them. An error
// where the platform cannot list a session's processes.
func SessionLeft(sid int) ([]int, error) {
	if sid <= 0 {
		return nil, nil
	}
	return sessionMembers(sid, os.Getpid())
}
