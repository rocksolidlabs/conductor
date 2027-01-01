package sysres

import (
	"os"
	"os/exec"
	"reflect"
	"testing"
)

func TestLow(t *testing.T) {
	const gb = 1 << 30
	for _, c := range []struct {
		name                       string
		disk, disks, memory, chips uint64 // free and in all, 0 for not known
		want                       string
	}{
		{"room", 10 * gb, 500 * gb, 2 * gb, 64 * gb, ""},
		{"not known", 0, 0, 0, 0, ""},
		{"disk", 10*gb - 1, 500 * gb, 64 * gb, 64 * gb, "9.9 GB of disk free, less than 10 GB"},
		{"memory", 200 * gb, 0, 1 * gb, 0, "1 GB of memory free, less than 2 GB"},
		{"room on a small machine", 2 * gb, 20 * gb, 1 * gb, 4 * gb, ""},
		{"a small machine", 2 * gb, 20 * gb, gb / 4, 4 * gb, "0.2 GB of memory free, less than 0.3 GB"},
	} {
		n := func(v uint64) *uint64 {
			if v == 0 {
				return nil
			}
			return &v
		}
		if got := (Numbers{n(c.disk), n(c.disks), n(c.memory), n(c.chips)}).Low(); got != c.want {
			t.Errorf("%s: %q, not %q", c.name, got, c.want)
		}
	}
	if got := GB(200*gb + 1); got != "200 GB" {
		t.Errorf("a large number reads %q", got)
	}
}

// The memory of a program is its own and that of all under it, once each, also
// when the list names one twice or in a ring.
func TestWhatAProgramHolds(t *testing.T) {
	all := []process{{1, 0, 1}, {10, 1, 100}, {11, 10, 20}, {12, 11, 3}, {12, 11, 3}, {20, 1, 5000}, {30, 31, 7}, {31, 30, 8}}
	if got, want := heldOf(all, []int{10, 30, 99}), map[int]uint64{10: 123, 30: 15}; !reflect.DeepEqual(got, want) {
		t.Errorf("held %v, not %v", got, want)
	}
}

// This machine answers, and a child's memory is its starter's too.
func TestThisMachine(t *testing.T) {
	n := Read(t.TempDir())
	if n.DiskFreeBytes == nil || *n.DiskTotalBytes < *n.DiskFreeBytes || n.MemoryAvailableBytes == nil || *n.MemoryAvailableBytes == 0 || *n.MemoryTotalBytes < *n.MemoryAvailableBytes {
		t.Fatalf("not read: %+v", n)
	}
	before, ok := Held([]int{os.Getpid()})
	if !ok || before[os.Getpid()] == 0 {
		t.Fatalf("this program holds nothing: %v %v", before, ok)
	}
	child := exec.Command("sleep", "60")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Wait()
	defer child.Process.Kill()
	held, _ := Held([]int{os.Getpid(), child.Process.Pid})
	if held[child.Process.Pid] == 0 || held[os.Getpid()] <= held[child.Process.Pid] {
		t.Errorf("with a child: %v", held)
	}
}
