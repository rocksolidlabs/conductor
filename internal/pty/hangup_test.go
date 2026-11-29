package pty

import (
	"context"
	"os"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
)

// Hangup sends SIGHUP to the group of a process that runs, and to one that
// has exited and is not reaped yet (its group's id is still its own), and
// nothing once it has been reaped: the reap waits for no signal after it.
func TestHangupIsSentOnlyBeforeTheReap(t *testing.T) {
	env := BuildEnv(os.Environ(), nil, nil, nil)
	// Running: the hang-up ends it.
	running, err := Start(Spec{Argv: []string{"/bin/sh", "-c", "while :; do sleep 1; done"}, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	var asked signals
	asked.observe(running)
	if !running.Hangup() {
		t.Fatal("no hang-up sent to a running process")
	}
	select {
	case <-running.Done():
	case <-time.After(30 * time.Second): // no cap of the code's: a hang fails
		_ = running.Stop(context.Background(), 0)
		t.Fatal("the hang-up did not end it")
	}
	if got := asked.got(); !slices.Equal(got, []syscall.Signal{syscall.SIGHUP}) {
		t.Fatalf("signals sent: %v", got)
	}

	// Exited, held before its reap: the hang-up still goes to its own
	// group; reaped, nothing is sent, Stop's signals neither.
	p, err := StartHeld(Spec{Argv: []string{"/bin/sh", "-c", "exit 3"}, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	var sig signals
	sig.observe(p)
	exited, reap := make(chan struct{}), make(chan struct{})
	p.beforeReap = func() {
		close(exited)
		<-reap
	}
	p.Release()
	waitExitedSeen := true
	select {
	case <-exited:
	case <-p.Done():
		// This system cannot wait for the exit unreaped (waitExited).
		waitExitedSeen = false
	case <-time.After(30 * time.Second):
		t.Fatal("the process did not exit")
	}
	if !waitExitedSeen && (runtime.GOOS == "linux" || runtime.GOOS == "darwin") {
		t.Fatal("the exit was not seen before the reap")
	}
	if waitExitedSeen {
		if !p.Hangup() {
			t.Fatal("no hang-up sent to an exited process not yet reaped")
		}
		close(reap)
	}
	select {
	case <-p.Done():
	case <-time.After(30 * time.Second):
		t.Fatal("the process was not reaped")
	}
	before := len(sig.got())
	if p.Hangup() {
		t.Fatal("a hang-up sent to a reaped process")
	}
	if err := p.Stop(context.Background(), time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := sig.got(); len(got) != before {
		t.Fatalf("signals sent after the reap: %v", got[before:])
	}
	if st := p.Exit(); st.Code != 3 {
		t.Fatalf("exit %+v", st)
	}
}
