package sysres

import (
	"os"
	"testing"
)

func TestTheKernelsLines(t *testing.T) {
	if n := meminfo("MemTotal:       65 kB\nMemAvailable:   12 kB\n", "MemAvailable:"); n == nil || *n != 12<<10 {
		t.Errorf("available: %v", n)
	}
	for _, text := range []string{"", "MemAvailable: 12\n", "MemAvailable: x kB\n"} {
		if n := meminfo(text, "MemAvailable:"); n != nil {
			t.Errorf("%q: %d", text, *n)
		}
	}
	line := "42 (a (b) c) S 7 42 42 0 -1 4194560 1 2 3 4 50 60 70 80 20 0 1 0 100 9999 3 18446744073709551615"
	if p, ok := statProcess(42, line); !ok || p != (process{42, 7, uint64(3 * os.Getpagesize()), 2.6}) {
		t.Errorf("a program's line: %+v %v", p, ok)
	}
	if _, ok := statProcess(42, "42 (x) S 7"); ok {
		t.Error("half a line is read")
	}
	if idle, ok := idleSeconds("cpu  1 2 3 400 50 6 7 8 9 10\ncpu0 1 2 3 4 5 6 7 8 9 10\n"); !ok || idle != 4.5 {
		t.Errorf("the idle time: %v %v", idle, ok)
	}
	for _, text := range []string{"", "cpu0 1 2 3 4 5\n", "cpu  1 2 3\n", "cpu  1 2 3 x 5\n"} {
		if _, ok := idleSeconds(text); ok {
			t.Errorf("%q is read", text)
		}
	}
}
