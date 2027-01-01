package sysres

import (
	"context"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// memory is the share of the memory the kernel counts as available
// (kern.memorystatus_level, the percentage memory_pressure(1) prints) of all of
// it, and all of it: free pages alone say little on macOS, which keeps few.
func memory() (available, all *uint64) {
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return nil, nil
	}
	level, err := unix.SysctlUint32("kern.memorystatus_level")
	if err != nil || level > 100 {
		return nil, &total
	}
	n := total / 100 * uint64(level)
	return &n, &total
}

// cpuSoFar says that a program's processor time is how many processors it keeps
// busy now, over about the last minute: what ps(1) tells, and the only count that
// has the children that have ended.
const cpuSoFar = false

// processes asks ps(1), the kernel's own list names no program's memory, and
// takes the processors nobody keeps busy for the idle ones.
func processes() (all []process, idle float64, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "/bin/ps", "-A", "-o", "pid=,ppid=,rss=,%cpu=").Output()
	if err != nil {
		return nil, 0, false
	}
	all = psProcesses(string(b))
	idle = float64(runtime.NumCPU())
	for _, p := range all {
		idle -= p.cpu
	}
	return all, max(idle, 0), true
}

// psProcesses reads ps's lines: a program's id, its parent's, the kilobytes it
// holds and the percentage of one processor it uses, which some languages write
// with a comma.
func psProcesses(text string) []process {
	var out []process
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) != 4 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		parent, err2 := strconv.Atoi(f[1])
		kb, err3 := strconv.ParseUint(f[2], 10, 53)
		cpu, err4 := strconv.ParseFloat(strings.Replace(f[3], ",", ".", 1), 64)
		if err == nil && err2 == nil && err3 == nil && err4 == nil {
			out = append(out, process{pid: pid, parent: parent, memory: kb << 10, cpu: cpu / 100})
		}
	}
	return out
}
