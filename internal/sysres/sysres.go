// Package sysres reads what this machine has left, the free space of the disk
// that holds a folder and the memory available, and what its programs hold of
// that memory. A number is read when asked for and kept nowhere. One that
// cannot be read is nil: shown as not known, and it holds nothing back.
package sysres

import (
	"fmt"
	"slices"
	"syscall"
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

// process is one program running on the machine: its id, its parent's, and the
// memory it holds.
type process struct {
	pid, parent int
	memory      uint64
}

// Held is the memory the programs started by each of roots hold now, its own
// and that of every program under it, in bytes, by root. A program whose own
// starter has ended is under nobody, and not counted. ok is false where the
// machine's programs cannot be listed.
func Held(roots []int) (held map[int]uint64, ok bool) {
	if len(roots) == 0 {
		return nil, true // the list is not read for nobody
	}
	all, ok := processes()
	if !ok {
		return nil, false
	}
	return heldOf(all, roots), true
}

func heldOf(all []process, roots []int) map[int]uint64 {
	under, held := map[int][]process{}, make(map[int]uint64, len(roots))
	for _, p := range all {
		under[p.parent] = append(under[p.parent], p)
	}
	for _, root := range all {
		if !slices.Contains(roots, root.pid) {
			continue
		}
		// A list read while programs come and go may name one twice: each is
		// counted once.
		seen := map[int]bool{}
		for next := []process{root}; len(next) > 0; next = next[1:] {
			if p := next[0]; !seen[p.pid] {
				seen[p.pid] = true
				held[root.pid] += p.memory
				next = append(next, under[p.pid]...)
			}
		}
	}
	return held
}
