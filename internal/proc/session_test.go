//go:build linux || darwin

package proc

import (
	"os"
	"os/exec"
	"slices"
	"syscall"
	"testing"
	"time"
)

// A terminal session's processes are listed whatever their group, and
// EndSession ends each of them: a job in a group of its own and one that
// ignores the hang-up too.
func TestEndSessionEndsEveryProcessOfTheSession(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "set -m; sleep 1000 & (trap '' HUP; exec sleep 1001) & wait")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	sid := cmd.Process.Pid
	t.Cleanup(func() {
		_, _ = EndSession(sid, false)
		_ = syscall.Kill(-sid, syscall.SIGKILL)
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Error("the session's leader did not end at the cleanup")
		}
	})
	var left []int
	deadline := time.Now().Add(20 * time.Second)
	for len(left) < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("the session's processes: %v, want the shell and its two jobs", left)
		}
		var err error
		if left, err = SessionLeft(sid); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !slices.Contains(left, sid) {
		t.Fatalf("the session's leader %d is not among %v", sid, left)
	}
	if !LeadsSession(sid) || LeadsSession(os.Getpid()) {
		t.Fatalf("LeadsSession: the leader %v, this process %v", LeadsSession(sid), LeadsSession(os.Getpid()))
	}
	// Told its leader was reaped while a process of that pid is listed,
	// it ends nothing: that is another session's leader.
	if n, err := EndSession(sid, true); err != nil || n != 0 {
		t.Fatalf("EndSession of a number taken again: %d, %v", n, err)
	}
	n, err := EndSession(sid, false)
	if err != nil || n < 3 {
		t.Fatalf("EndSession: %d, %v", n, err)
	}
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the session's leader did not end")
	}
	for time.Now().Before(deadline) {
		if left, _ = SessionLeft(sid); len(left) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("still in the session: %v", left)
}

// No session, or none of that id, has nothing left.
func TestSessionLeftOfNone(t *testing.T) {
	if left, err := SessionLeft(0); err != nil || len(left) != 0 {
		t.Fatalf("SessionLeft(0) = %v, %v", left, err)
	}
	if n, err := EndSession(0, false); err != nil || n != 0 {
		t.Fatalf("EndSession(0) = %d, %v", n, err)
	}
	if err := Hangup(0); err != nil {
		t.Fatal(err)
	}
}
