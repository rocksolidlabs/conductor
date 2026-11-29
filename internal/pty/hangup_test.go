package pty

import (
	"context"
	"errors"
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

// When the first way of seeing the exit unreaped fails, the fallback sees
// it: a Hangup and a Stop made while the exited process waits before its
// reap are sent to its own group, and nothing is sent after the reap.
func TestTheExitsFallbackKeepsTheSignalsBeforeTheReap(t *testing.T) {
	if !ordersSignals {
		t.Skip("signals are not ordered against the reap on this system")
	}
	p, err := StartHeld(Spec{Argv: []string{"/bin/sh", "-c", "exit 5"}, Env: BuildEnv(os.Environ(), nil, nil, nil)})
	if err != nil {
		t.Fatal(err)
	}
	var sig signals
	sig.observe(p)
	var firstAsked bool
	p.exitWatch = func(int) bool { firstAsked = true; return false }
	exited, reap := make(chan struct{}), make(chan struct{})
	p.beforeReap = func() {
		close(exited)
		<-reap
	}
	p.Release()
	select {
	case <-exited:
	case <-p.Done():
		t.Fatal("reaped with no fallback's sight of the exit")
	case <-time.After(30 * time.Second): // no cap of the code's: a hang fails
		t.Fatal("the exit was not seen")
	}
	if !firstAsked {
		t.Fatal("the first way was not asked")
	}
	if !p.Hangup() {
		t.Fatal("no hang-up sent before the reap")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- p.Stop(context.Background(), time.Hour) }()
	// The Stop's SIGTERM is sent before the reap is let go: it waits for
	// the process, which waits for the reap.
	until := time.Now().Add(30 * time.Second)
	for len(sig.got()) < 2 {
		if time.Now().After(until) {
			t.Fatalf("the Stop's SIGTERM was not sent before the reap: %v", sig.got())
		}
		time.Sleep(time.Millisecond)
	}
	close(reap)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if p.Hangup() {
		t.Fatal("a hang-up sent after the reap")
	}
	if err := p.Stop(context.Background(), time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := sig.got(); !slices.Equal(got, []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM}) {
		t.Fatalf("signals sent: %v, want the hang-up and the SIGTERM before the reap alone", got)
	}
	if st := p.Exit(); st.Code != 5 || st.Err != nil {
		t.Fatalf("exit %+v", st)
	}
}

// When neither way can see the exit, the process is not reaped with no
// order: its group is ended at once, under the lock, marked reaped, then
// reaped; nothing is signalled after, and its exit says why.
func TestAnExitNoWayCanSeeEndsTheGroupAtOnce(t *testing.T) {
	if !ordersSignals {
		t.Skip("signals are not ordered against the reap on this system")
	}
	p, err := StartHeld(Spec{Argv: []string{"/bin/sh", "-c", "while :; do sleep 1; done"}, Env: BuildEnv(os.Environ(), nil, nil, nil)})
	if err != nil {
		t.Fatal(err)
	}
	var sig signals
	sig.observe(p)
	p.exitWatch = func(int) bool { return false }
	p.exitFallback = func(int) bool { return false }
	p.Release()
	select {
	case <-p.Done():
	case <-time.After(30 * time.Second): // no cap of the code's: a hang fails
		_ = p.Stop(context.Background(), 0)
		t.Fatal("the process was not ended")
	}
	if p.Hangup() {
		t.Fatal("a hang-up sent after the reap")
	}
	if err := p.Stop(context.Background(), time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := sig.got(); !slices.Equal(got, []syscall.Signal{syscall.SIGKILL}) {
		t.Fatalf("signals sent: %v, want the one SIGKILL", got)
	}
	if st := p.Exit(); !errors.Is(st.Err, errUnwatched) || st.Signal != "killed" {
		t.Fatalf("exit %+v", st)
	}
}
