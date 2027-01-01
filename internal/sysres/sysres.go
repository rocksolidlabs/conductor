// Package sysres reads what this machine has left, the free space of the disk
// that holds a folder, the memory available and the processors idle, and what its
// programs take of them. A number is read when asked for and kept nowhere. One that
// cannot be read is nil: shown as not known, and it holds nothing back.
package sysres

import (
	"fmt"
	"slices"
	"syscall"
	"time"
)

// What counts as low, and on a small machine a tenth of all it has: no crew
// begins below either (crew/room.go).
const (
	lowDisk   = 10 << 30
	lowMemory = 2 << 30
)

// Numbers is what the machine had left when it was read, and what it has.
type Numbers struct {
	// DiskFreeBytes is what a program may still write on the disk that holds
	// the folder asked for.
	DiskFreeBytes  *uint64 `json:"diskFreeBytes"`
	DiskTotalBytes *uint64 `json:"diskTotalBytes"`
	// MemoryAvailableBytes is the memory a new program could take without
	// the machine swapping.
	MemoryAvailableBytes *uint64 `json:"memoryAvailableBytes"`
	MemoryTotalBytes     *uint64 `json:"memoryTotalBytes"`
}

// Read reads the numbers, the disk's for the one that holds folder.
func Read(folder string) (n Numbers) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(folder, &fs); err == nil {
		free, all := fs.Bavail*uint64(fs.Bsize), fs.Blocks*uint64(fs.Bsize)
		n.DiskFreeBytes, n.DiskTotalBytes = &free, &all
	}
	n.MemoryAvailableBytes, n.MemoryTotalBytes = memory()
	return n
}

// Low says in words what of n is low and how much is left: "" for nothing.
func (n Numbers) Low() string {
	if low := below(n.DiskFreeBytes, n.DiskTotalBytes, lowDisk); low != "" {
		return fmt.Sprintf(low, "disk")
	}
	if low := below(n.MemoryAvailableBytes, n.MemoryTotalBytes, lowMemory); low != "" {
		return fmt.Sprintf(low, "memory")
	}
	return ""
}

// Takes reports whether n is known to have room for one more program that holds
// memory: nothing of it is low then.
func (n Numbers) Takes(memory uint64) bool {
	if n.DiskFreeBytes == nil || n.MemoryAvailableBytes == nil {
		return false
	}
	left := *n.MemoryAvailableBytes - min(*n.MemoryAvailableBytes, memory)
	n.MemoryAvailableBytes = &left
	return n.Low() == ""
}

// below says that free is under limit, or a tenth of all when that is less,
// with a place for what of.
func below(free, all *uint64, limit uint64) string {
	if all != nil {
		limit = min(limit, *all/10)
	}
	if free == nil || *free >= limit {
		return ""
	}
	return GB(*free) + " of %s free, less than " + GB(limit)
}

// GB is n bytes in gigabytes of 1024 MB, with one decimal below 100 unless it
// is whole, cut and never rounded up: a number under a limit never reads as the
// limit ("10.0 GB free, less than 10 GB").
func GB(n uint64) string {
	const gb = 1 << 30
	if n >= 100*gb || n%gb == 0 {
		return fmt.Sprintf("%d GB", n/gb)
	}
	return fmt.Sprintf("%d.%d GB", n/gb, n%gb*10/gb)
}

// process is one program running on the machine: its id, its parent's, the
// memory it holds, and its processor time (cpuSoFar).
type process struct {
	pid, parent int
	memory      uint64
	cpu         float64
}

// Use is what a program takes with every program under it: the memory they hold,
// and how many processors they kept busy since the look before, 0 at the first.
// A program whose own starter has ended is under nobody, and not counted.
type Use struct {
	Memory     uint64
	Processors float64
}

// Seen is one look: what each program asked about takes, by its id, and how many
// processors had nothing to do since the look before, nil at the first.
type Seen struct {
	Uses map[int]Use
	Idle *float64
}

// Looker looks at the machine's programs time after time: how busy they are
// shows between two looks.
type Looker struct {
	at   time.Time
	cpu  map[int]float64
	idle float64
}

// Look looks at the programs roots. ok is false where the machine's programs
// cannot be listed.
func (l *Looker) Look(roots []int) (seen Seen, ok bool) {
	before := *l
	*l = Looker{}
	if len(roots) == 0 {
		return seen, true // the list is not read for nobody
	}
	all, idle, ok := processes()
	if !ok {
		return seen, false
	}
	*l = Looker{at: time.Now(), cpu: map[int]float64{}, idle: idle}
	// busy is how many processors a count stands for that was was at the look
	// before and is now: itself, or its rise by the second (cpuSoFar).
	busy := func(was, now float64) float64 {
		if !cpuSoFar {
			return now
		}
		return max(now-was, 0) / l.at.Sub(before.at).Seconds()
	}
	seen.Uses = under(all, roots)
	for root, u := range seen.Uses {
		l.cpu[root] = u.Processors
		if was, known := before.cpu[root]; known {
			u.Processors = busy(was, u.Processors)
		} else {
			u.Processors = 0
		}
		seen.Uses[root] = u
	}
	if !before.at.IsZero() {
		n := busy(before.idle, idle)
		seen.Idle = &n
	}
	return seen, true
}

// under sums what each of roots and all the programs under it take.
func under(all []process, roots []int) map[int]Use {
	children, uses := map[int][]process{}, make(map[int]Use, len(roots))
	for _, p := range all {
		children[p.parent] = append(children[p.parent], p)
	}
	for _, root := range all {
		if !slices.Contains(roots, root.pid) {
			continue
		}
		// A list read while programs come and go may name one twice: each is
		// counted once.
		var u Use
		counted := map[int]bool{}
		for next := []process{root}; len(next) > 0; next = next[1:] {
			if p := next[0]; !counted[p.pid] {
				counted[p.pid] = true
				u.Memory, u.Processors = u.Memory+p.memory, u.Processors+p.cpu
				next = append(next, children[p.pid]...)
			}
		}
		uses[root.pid] = u
	}
	return uses
}
