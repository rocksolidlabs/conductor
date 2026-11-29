package session

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

// hangupProc is a fakeProc that can be hung up, as the native Runtime's
// terminal can: it notes each hang-up and each stop in order, and, when
// endsAtHangup, goes at the hang-up, as an interactive shell does.
type hangupProc struct {
	*fakeProc
	endsAtHangup bool
	mu           sync.Mutex
	calls        []string
	hung         chan struct{}
	hungOnce     sync.Once
}

func newHangupProc(endsAtHangup bool) *hangupProc {
	return &hangupProc{fakeProc: newFakeProc(), endsAtHangup: endsAtHangup, hung: make(chan struct{})}
}

func (h *hangupProc) note(call string) {
	h.mu.Lock()
	h.calls = append(h.calls, call)
	h.mu.Unlock()
}

func (h *hangupProc) noted() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.calls)
}

func (h *hangupProc) Hangup() bool {
	h.note("hangup")
	if h.endsAtHangup {
		h.exit()
	}
	h.hungOnce.Do(func() { close(h.hung) })
	return true
}

func (h *hangupProc) Stop(ctx context.Context, grace time.Duration) error {
	h.note("stop")
	return h.fakeProc.Stop(ctx, grace)
}

func newHangupLocal(t *testing.T, p *hangupProc, hangUpFirst bool) *Local {
	t.Helper()
	s := NewLocal(Info{ID: "sess", Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24}, p, Options{HangUpFirst: hangUpFirst})
	t.Cleanup(func() { p.exit() })
	return s
}

// A session that ends as a closed terminal ends is hung up before it is
// stopped: a program that goes at the hang-up has ended by the stop, and
// the session says it was stopped.
func TestAStopHangsUpFirstASessionThatEndsAsATerminal(t *testing.T) {
	p := newHangupProc(true)
	s := newHangupLocal(t, p, true)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute) // bounds a hang
	defer cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if got := p.noted(); !slices.Equal(got, []string{"hangup", "stop"}) {
		t.Fatalf("what the stop did: %v, want the hang-up, then the stop", got)
	}
	if st := s.Info().Status; st != StatusStopped {
		t.Fatalf("the status: %s, want %s", st, StatusStopped)
	}
}

// A program that does not go at the hang-up is waited for no longer than
// the stop's context: the hang-up's wait is set far past anything the
// test may take, the context is ended once the terminal has been hung up,
// and the terminal's stop follows. The test's bounds only bound a hang.
func TestTheHangupsWaitEndsWithTheStopsContext(t *testing.T) {
	p := newHangupProc(false)
	s := NewLocal(Info{ID: "sess", Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24}, p, Options{HangUpFirst: true, HangupWait: time.Hour})
	t.Cleanup(func() { p.exit() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- s.Stop(ctx) }()
	select {
	case <-p.hung:
	case <-time.After(time.Minute): // bounds a hang
		t.Fatal("the stop sent no hang-up")
	}
	if got := p.noted(); !slices.Equal(got, []string{"hangup"}) {
		t.Fatalf("before the context ended: %v, want the hang-up alone", got)
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(time.Minute): // bounds a hang: the hang-up's own wait is an hour
		t.Fatal("the stop did not return once its context ended")
	}
	if got := p.noted(); !slices.Equal(got, []string{"hangup", "stop"}) {
		t.Fatalf("what the stop did: %v, want the hang-up, then the stop", got)
	}
}

// Every other session is stopped as it always was: its terminal, which
// could be hung up, is not.
func TestAStopSendsNoHangupToAnotherSession(t *testing.T) {
	p := newHangupProc(true)
	s := newHangupLocal(t, p, false)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute) // bounds a hang
	defer cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if got := p.noted(); !slices.Equal(got, []string{"stop"}) {
		t.Fatalf("what the stop did: %v, want the stop alone", got)
	}
}

// A session whose process has gone is sent no hang-up by its stop.
func TestAStopSendsNoHangupToAProcessThatHasGone(t *testing.T) {
	p := newHangupProc(false)
	s := newHangupLocal(t, p, true)
	p.exit()
	select {
	case <-s.Ended():
	case <-time.After(time.Minute): // bounds a hang
		t.Fatal("the session did not end with its process")
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := p.noted(); len(got) != 0 {
		t.Fatalf("what the stop did to a process that had gone: %v, want nothing", got)
	}
}
