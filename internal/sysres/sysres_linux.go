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

// cpuSoFar says that a program's processor time, and the idle time of all of
// them, are seconds so far, with those of its children that have ended.
const cpuSoFar = true

// hertz is what the kernel counts a second of processor time in for programs
// (USER_HZ), on every machine Linux runs on.
const hertz = 100

// processes reads /proc/<pid>/stat of each program, and the processors' idle
// time.
func processes() (all []process, idle float64, ok bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return nil, 0, false
	}
	if idle, ok = idleSeconds(string(b)); !ok {
		return nil, 0, false
	}
	dir, err := os.Open("/proc")
	if err != nil {
		return nil, 0, false
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, 0, false
	}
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
			all = append(all, p)
		}
	}
	return all, idle, true
}

// idleSeconds reads the first line of /proc/stat (proc_stat(5)): after "cpu"
// come the times of all processors together, the fourth and the fifth idle.
func idleSeconds(text string) (float64, bool) {
	line, _, _ := strings.Cut(text, "\n")
	f := strings.Fields(line)
	if len(f) < 6 || f[0] != "cpu" {
		return 0, false
	}
	idle, err := strconv.ParseUint(f[4], 10, 63)
	waits, err2 := strconv.ParseUint(f[5], 10, 63)
	return float64(idle+waits) / hertz, err == nil && err2 == nil
}

// statProcess reads the line of /proc/<pid>/stat (proc_pid_stat(5)): after the
// name, which may hold spaces and brackets, come the state, the parent, from the
// 14th field of all its own processor time and its ended children's, four
// counts, and as the 24th the pages it holds.
func statProcess(pid int, line string) (process, bool) {
	f := strings.Fields(line[strings.LastIndexByte(line, ')')+1:])
	if len(f) < 22 {
		return process{}, false
	}
	parent, err := strconv.Atoi(f[1])
	pages, err2 := strconv.ParseUint(f[21], 10, 40)
	var ticks uint64
	for _, count := range f[11:15] {
		n, err := strconv.ParseUint(count, 10, 63)
		if err != nil {
			return process{}, false
		}
		ticks += n
	}
	return process{pid: pid, parent: parent, memory: pages * uint64(os.Getpagesize()), cpu: float64(ticks) / hertz}, err == nil && err2 == nil
}
