package sysres

import (
	"os"
	"strconv"
	"strings"
)

// memory is /proc/meminfo's MemAvailable, the kernel's own estimate, and
// MemTotal.
func memory() (available, all *uint64) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return nil, nil
	}
	return meminfo(string(b), "MemAvailable:"), meminfo(string(b), "MemTotal:")
}

func meminfo(text, name string) *uint64 {
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) != 3 || f[0] != name || f[2] != "kB" {
			continue
		}
		kb, err := strconv.ParseUint(f[1], 10, 53)
		if err != nil {
			return nil
		}
		n := kb << 10
		return &n
	}
	return nil
}

// processes reads /proc/<pid>/stat of each program.
func processes() ([]process, bool) {
	dir, err := os.Open("/proc")
	if err != nil {
		return nil, false
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, false
	}
	var out []process
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + name + "/stat")
		if err != nil {
			continue // it ended meanwhile
		}
		if p, ok := statProcess(pid, string(b)); ok {
			out = append(out, p)
		}
	}
	return out, true
}

// statProcess reads the line of /proc/<pid>/stat (proc_pid_stat(5)): after the
// name, which may hold spaces and brackets, come the state, the parent and, as
// the 24th field of all, the pages it holds.
func statProcess(pid int, line string) (process, bool) {
	f := strings.Fields(line[strings.LastIndexByte(line, ')')+1:])
	if len(f) < 22 {
		return process{}, false
	}
	parent, err := strconv.Atoi(f[1])
	pages, err2 := strconv.ParseUint(f[21], 10, 40)
	return process{pid: pid, parent: parent, memory: pages * uint64(os.Getpagesize())}, err == nil && err2 == nil
}
