// Package pty starts commands attached to a pseudo-terminal and manages their
// lifecycle. It is used by both `conductor serve` and `conductor host`.
package pty

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	creack "github.com/creack/pty"
)

// Spec describes the process to start.
type Spec struct {
	Argv []string
	Dir  string
	// DirFile, when set, is Dir as its caller opened and checked it: the
	// process starts in that directory, not in whatever Dir names by then.
	// On Linux the child changes into the open directory itself (through
	// /proc/self/fd); elsewhere, or without /proc, Dir is used once it is
	// checked to still name DirFile's directory. Start does not close it.
	DirFile *os.File
	Env     []string
	Cols    uint16
	Rows    uint16
}

// ExitStatus describes how the process ended. CPU is the processor time it
// took, with that of every child it waited for.
type ExitStatus struct {
	Code   int
	Signal string
	Err    error
	CPU    time.Duration
}

// Process is a running command with its controlling PTY.
type Process struct {
	f    *os.File
	cmd  *exec.Cmd
	done chan struct{}

	// tty is the parent's own descriptor on the terminal's slave side,
	// kept where keepsTTY says so (macOS) until the process is reaped, or
	// until Stop gives up on it, Abort or Close, and closed once
	// (releaseTTY): while it is open the child's exit is not the
	// terminal's last close, so its output waits for the reader whenever
	// the reader comes. nil where it is not kept.
	tty     *os.File
	ttyOnce sync.Once

	mu   sync.Mutex
	exit ExitStatus

	// kill signals the process group: syscall.Kill, a test's recorder in
	// the package's tests (set before Stop or Abort, never during one).
	kill func(pid int, sig syscall.Signal) error

	// sigMu orders a group signal sent with signal (Hangup, Stop) against
	// the reap: reaped is set under it once the process has exited and
	// before the reap (where the exit can be waited for unreaped,
	// waitExited; after the reap elsewhere), and a signal is sent under it
	// only while reaped is false, so it reaches the process's own group,
	// never a group whose id is another's by then. beforeReap, when set (a test's
	// seam), runs once the process has exited, before the reap.
	sigMu      sync.Mutex
	reaped     bool
	beforeReap func()
	// exitWatch and exitFallback see the exit with the process left
	// unreaped (waitExited, then zombieWait); a test's seams, set with
	// kill and beforeReap before the wait begins (StartHeld's Release).
	exitWatch, exitFallback func(pid int) bool
	// unwatched says neither could see the exit: the group was ended at
	// once (wait), and Exit's Err says so.
	unwatched bool

	// hold, while open, keeps the process unreaped (StartHeld): its pid,
	// and so its group's id, stay its own however soon it exits. holding
	// says it is still open; under holdMu, which orders Abort's signal
	// before the reap.
	hold    chan struct{}
	holdMu  sync.Mutex
	holding bool
}

// KillWait is the most Stop waits for the process after SIGKILL: Stop
// returns within its grace plus KillWait.
const KillWait = 5 * time.Second

// errUnwatched is the exit's error of a process whose exit could not be
// watched, its group ended at once (wait).
var errUnwatched = errors.New("pty: the process could not be watched for its exit, so its group was ended")

// zombiePoll is how often zombieWait reads a process's state.
const zombiePoll = 20 * time.Millisecond

// ErrNoCommand is returned for an empty argv.
var ErrNoCommand = errors.New("pty: empty command")

// Start launches spec in a new session with a PTY of the requested size.
func Start(spec Spec) (*Process, error) { return start(spec, false) }

// StartHeld is Start with the process held unreaped until Release or
// Abort, whichever comes first: Done is not closed before one of them,
// however soon the process exits, so its pid and its group's id cannot be
// another's when Abort signals the group.
func StartHeld(spec Spec) (*Process, error) { return start(spec, true) }

func start(spec Spec, held bool) (*Process, error) {
	if len(spec.Argv) == 0 || strings.TrimSpace(spec.Argv[0]) == "" {
		return nil, ErrNoCommand
	}
	for _, a := range spec.Argv {
		if strings.ContainsRune(a, 0) {
			return nil, errors.New("pty: argument contains NUL")
		}
	}
	cols, rows := spec.Cols, spec.Rows
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	dir, err := startDir(spec)
	if err != nil {
		return nil, fmt.Errorf("pty: start %s: %w", spec.Argv[0], err)
	}
	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = dir
	cmd.Env = spec.Env
	if cmd.Env == nil && dir != spec.Dir {
		// exec sets PWD to Dir without an environment of the caller's:
		// the directory's path, not the descriptor's.
		cmd.Env = append(os.Environ(), "PWD="+spec.Dir)
	}
	f, tty, err := startPTY(cmd, cols, rows)
	// The child has changed into DirFile's directory by now, or failed to.
	runtime.KeepAlive(spec.DirFile)
	if err != nil {
		return nil, fmt.Errorf("pty: start %s: %w", spec.Argv[0], err)
	}
	if !keepsTTY {
		tty.Close()
		tty = nil
	}
	p := &Process{f: f, tty: tty, cmd: cmd, done: make(chan struct{}), hold: make(chan struct{}), holding: held, kill: syscall.Kill,
		exitWatch: waitExited, exitFallback: zombieWait}
	if !held {
		close(p.hold)
	}
	go p.wait()
	return p, nil
}

// startPTY starts cmd on a new terminal of the given size, as creack/pty's
// StartWithSize does, and answers the master and the parent's descriptor
// on the slave side, which StartWithSize would close: Setsid and Setctty
// give the child its own session (its group's id is its pid) and the
// terminal as its controlling one.
func startPTY(cmd *exec.Cmd, cols, rows uint16) (master, tty *os.File, err error) {
	master, tty, err = creack.Open()
	if err != nil {
		return nil, nil, err
	}
	if err := creack.Setsize(master, &creack.Winsize{Cols: cols, Rows: rows}); err != nil {
		master.Close()
		tty.Close()
		return nil, nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		master.Close()
		tty.Close()
		return nil, nil, err
	}
	return master, tty, nil
}

// releaseTTY closes the parent's descriptor on the slave side, once; it
// does nothing where none is kept. Closed last, it may wait for the
// reader as any last close does (on macOS a bounded wait, after which
// what is unread is discarded).
func (p *Process) releaseTTY() {
	p.ttyOnce.Do(func() {
		if p.tty != nil {
			p.tty.Close()
		}
	})
}

func (p *Process) wait() {
	<-p.hold
	pid := p.cmd.Process.Pid
	var err error
	switch {
	case p.exitWatch(pid) || p.exitFallback(pid):
		// Exited and not reaped: a signal under way finishes first, and
		// none is sent from here on (signal), so none is sent after the
		// reap. The lock is not held across the reap, which on macOS may
		// wait for the terminal's reader (keepsTTY) while Stop, to let it
		// go, must not wait for the lock.
		if p.beforeReap != nil {
			p.beforeReap()
		}
		p.sigMu.Lock()
		p.reaped = true
		p.sigMu.Unlock()
		err = p.cmd.Wait()
	case !ordersSignals:
		// No way here to see the exit unreaped: reaped as before the
		// order was made (exited_other.go).
		err = p.cmd.Wait()
		p.sigMu.Lock()
		p.reaped = true
		p.sigMu.Unlock()
	default:
		// Neither way could see the exit (no kqueue, no state to read):
		// rather than reap with no order, the group is ended now, while
		// the child is still this process's and unreaped, under the lock
		// every signal takes, and marked reaped before the reap.
		p.sigMu.Lock()
		_ = p.kill(-pid, syscall.SIGKILL)
		p.reaped = true
		p.unwatched = true
		p.sigMu.Unlock()
		slog.Warn("pty: the process could not be watched for its exit; its group was ended", "pid", pid)
		err = p.cmd.Wait()
	}
	// The process is reaped: its exit has waited for the reader (keepsTTY),
	// so what it printed has been read, and the reader's end of file comes
	// with this close, unless something else of the process's still holds
	// the terminal.
	p.releaseTTY()
	st := ExitStatus{Code: -1}
	if err == nil {
		st.Code = 0
	} else {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
				if ws.Signaled() {
					st.Signal = ws.Signal().String()
					st.Code = 128 + int(ws.Signal())
				} else {
					st.Code = ws.ExitStatus()
				}
			} else {
				st.Code = ee.ExitCode()
			}
		} else {
			st.Err = err
		}
	}
	if p.unwatched && st.Err == nil {
		st.Err = errUnwatched
	}
	if state := p.cmd.ProcessState; state != nil {
		st.CPU = state.UserTime() + state.SystemTime()
	}
	p.mu.Lock()
	p.exit = st
	p.mu.Unlock()
	close(p.done)
}

// Read reads PTY output. It returns an error once the process has exited and
// the kernel closed the slave side; where the parent keeps a descriptor of
// its own on it (keepsTTY), only once the process is reaped as well.
func (p *Process) Read(b []byte) (int, error) { return p.f.Read(b) }

// Write sends input to the process.
func (p *Process) Write(b []byte) (int, error) { return p.f.Write(b) }

// Resize changes the terminal window size and signals the process group.
func (p *Process) Resize(cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return errors.New("pty: dimensions must be positive")
	}
	return creack.Setsize(p.f, &creack.Winsize{Cols: cols, Rows: rows})
}

// Done is closed when the process has exited.
func (p *Process) Done() <-chan struct{} { return p.done }

// Exit returns the exit status once Done is closed.
func (p *Process) Exit() ExitStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exit
}

// PID returns the child process ID.
func (p *Process) PID() int { return p.cmd.Process.Pid }

// signal sends sig to the process's group while its leader is not yet
// reaped, and says whether it did: under sigMu, which the reap takes, so
// the group's id is the process's own whenever it is sent.
func (p *Process) signal(sig syscall.Signal) bool {
	p.sigMu.Lock()
	defer p.sigMu.Unlock()
	if p.reaped {
		return false
	}
	_ = p.kill(-p.cmd.Process.Pid, sig)
	return true
}

// Hangup sends SIGHUP to the process group, as a terminal closing does,
// while the process is not yet reaped, and says whether it did: an
// interactive shell passes it on to its jobs and ends. Nothing is sent
// once the process has been reaped.
func (p *Process) Hangup() bool { return p.signal(syscall.SIGHUP) }

// Stop sends SIGTERM to the process group, waits up to grace, then SIGKILLs.
// It always closes the PTY afterwards. Neither is sent once the process has
// been reaped (signal).
func (p *Process) Stop(ctx context.Context, grace time.Duration) error {
	defer p.f.Close()
	select {
	case <-p.done:
		return nil
	default:
	}
	p.signal(syscall.SIGTERM)
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-p.done:
		return nil
	case <-timer.C:
	case <-ctx.Done():
	}
	p.signal(syscall.SIGKILL)
	// A leader that has exited with output its reader has not taken waits
	// for it while the parent holds the terminal (keepsTTY): a caller that
	// is not reading would wait out KillWait. Let go of it, so the exit
	// waits only as long as the system lets a last close wait.
	p.releaseTTY()
	select {
	case <-p.done:
		return nil
	case <-time.After(KillWait):
		return errors.New("pty: process did not exit after SIGKILL")
	}
}

// Release lets a held process (StartHeld) be reaped: from here it is as
// Start's. It does nothing on a process not held, or released already.
func (p *Process) Release() {
	p.holdMu.Lock()
	defer p.holdMu.Unlock()
	if p.holding {
		p.holding = false
		close(p.hold)
	}
}

// Abort ends a held process (StartHeld) and its whole group: SIGKILL to
// the group while the leader is unreaped, so the group's id is still its
// own whether or not the leader has exited, then the reap, waited for at
// most KillWait, and the PTY closed. A member that left the group (its own
// setsid) is not reached. On a process released already it is Stop with
// no grace.
func (p *Process) Abort() error {
	p.holdMu.Lock()
	if !p.holding {
		p.holdMu.Unlock()
		return p.Stop(context.Background(), 0)
	}
	_ = p.kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	p.holding = false
	close(p.hold)
	p.holdMu.Unlock()
	defer p.f.Close()
	// Nobody reads a held process: its exit must not wait for a reader
	// (Stop, at its SIGKILL).
	p.releaseTTY()
	select {
	case <-p.done:
		return nil
	case <-time.After(KillWait):
		return errors.New("pty: process did not exit after SIGKILL")
	}
}

// Close releases the PTY without signalling the process: the master, then
// the parent's descriptor on the slave side where one is kept.
func (p *Process) Close() error {
	err := p.f.Close()
	p.releaseTTY()
	return err
}
