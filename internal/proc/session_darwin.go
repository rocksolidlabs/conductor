package proc

import "golang.org/x/sys/unix"

// sessionMembers is the processes of the terminal session sid that have
// not exited, self left out: the kernel's list of the session's processes
// (sysctl kern.proc.session).
func sessionMembers(sid, self int) ([]int, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.session", sid)
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, p := range procs {
		if pid := int(p.Proc.P_pid); pid != self && p.Proc.P_stat != sZomb {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}
