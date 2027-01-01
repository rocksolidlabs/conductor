package sysres

import (
	"context"
	"os/exec"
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

// processes asks ps(1): the kernel's own list names no program's memory.
func processes() ([]process, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "/bin/ps", "-A", "-o", "pid=,ppid=,rss=").Output()
	if err != nil {
		return nil, false
	}
	return psProcesses(string(b)), true
}

// psProcesses reads ps's lines: a program's id, its parent's and the kilobytes
// it holds.
func psProcesses(text string) []process {
	var out []process
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		parent, err2 := strconv.Atoi(f[1])
		kb, err3 := strconv.ParseUint(f[2], 10, 53)
		if err == nil && err2 == nil && err3 == nil {
			out = append(out, process{pid: pid, parent: parent, memory: kb << 10})
		}
	}
	return out
}
