package proc

import "golang.org/x/sys/unix"

// sessionMembers is the processes of the terminal session sid that have
// not exited, self left out: every process the kernel lists (sysctl
// kern.proc.all; macOS gives kern.proc.session no name to ask it by), each
// asked its session (getsid). A process gone meanwhile is passed over.
func sessionMembers(sid, self int) ([]int, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, p := range procs {
		pid := int(p.Proc.P_pid)
		if pid <= 0 || pid == self || p.Proc.P_stat == sZomb {
			continue
		}
		if s, err := unix.Getsid(pid); err == nil && s == sid {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}
