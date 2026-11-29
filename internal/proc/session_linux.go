package proc

import (
	"bytes"
	"os"
	"strconv"
)

// sessionMembers is the processes of the terminal session sid that have
// not exited, self left out: every process's stat read from /proc, its
// session the fourth field after its command's name.
func sessionMembers(sid, self int) ([]int, error) {
	d, err := os.Open("/proc")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil || pid == self {
			continue
		}
		if inSession(pid, sid) {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// inSession reports whether pid is a process of the session sid that has
// not exited.
func inSession(pid, sid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	i := bytes.LastIndexByte(b, ')')
	if i < 0 {
		return false
	}
	f := bytes.Fields(b[i+1:])
	if len(f) < 4 || f[0][0] == 'Z' || f[0][0] == 'X' {
		return false
	}
	s, err := strconv.Atoi(string(f[3]))
	return err == nil && s == sid
}
