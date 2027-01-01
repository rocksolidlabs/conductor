package sysres

import (
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"testing"
	"time"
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
	free, all := uint64(5*gb), uint64(64*gb)
	n := Numbers{DiskFreeBytes: &all, MemoryAvailableBytes: &free, MemoryTotalBytes: &all}
	if !n.Takes(3*gb) || n.Takes(3*gb+1) || n.Takes(9*gb) || free != 5*gb {
		t.Error("5 GB free take a program of 3 GB and none larger")
	}
	if (Numbers{DiskFreeBytes: &all}).Takes(0) || (Numbers{MemoryAvailableBytes: &all}).Takes(0) {
		t.Error("what is not known is taken for room")
	}
	if got := GB(200*gb + 1); got != "200 GB" {
		t.Errorf("a large number reads %q", got)
	}
}

// What a program takes is its own and that of all under it, once each, also when
// the list names one twice or in a ring.
func TestWhatAProgramTakes(t *testing.T) {
	all := []process{{1, 0, 1, 9}, {10, 1, 100, 2}, {11, 10, 20, 0.5}, {12, 11, 3, 1}, {12, 11, 3, 1}, {20, 1, 5000, 4}, {30, 31, 7, 1}, {31, 30, 8, 1}}
	if got, want := under(all, []int{10, 30, 99}), map[int]Use{10: {123, 3.5}, 30: {15, 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("they take %v, not %v", got, want)
	}
}

// This machine answers: a child's memory is its starter's too, and one that
// keeps a processor busy is seen to.
func TestThisMachine(t *testing.T) {
	n := Read(t.TempDir())
	if n.DiskFreeBytes == nil || *n.DiskTotalBytes < *n.DiskFreeBytes || n.MemoryAvailableBytes == nil || *n.MemoryAvailableBytes == 0 || *n.MemoryTotalBytes < *n.MemoryAvailableBytes {
		t.Fatalf("not read: %+v", n)
	}
	me := os.Getpid()
	var l Looker
	if first, ok := l.Look([]int{me}); !ok || first.Uses[me].Memory == 0 {
		t.Fatalf("this program holds nothing: %+v %v", first, ok)
	}
	child := exec.Command("sh", "-c", "while :; do :; done")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Wait()
	defer child.Process.Kill()
	pid := child.Process.Pid
	for deadline := time.Now().Add(20 * time.Second); ; {
		time.Sleep(200 * time.Millisecond)
		seen, ok := l.Look([]int{me, pid})
		if !ok || seen.Idle == nil || *seen.Idle < 0 || *seen.Idle > float64(runtime.NumCPU()) {
			t.Fatalf("not read: %+v %v", seen, ok)
		}
		if seen.Uses[pid].Memory == 0 || seen.Uses[me].Memory <= seen.Uses[pid].Memory {
			t.Fatalf("with a child: %+v", seen)
		}
		if seen.Uses[pid].Processors > 0.1 && seen.Uses[me].Processors >= seen.Uses[pid].Processors {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("a busy child uses %+v", seen)
		}
	}
}

// Nobody asked about: the programs are not listed, the idle processors read.
func TestALookForNobody(t *testing.T) {
	var l Looker
	if seen, ok := l.Look(nil); !ok || len(seen.Uses) != 0 {
		t.Errorf("%+v %v", seen, ok)
	}
}
