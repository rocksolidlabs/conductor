package crew

import (
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// restSettle is the members' settle time on the fake clock (restClock):
// only its fire is the test's call.
const restSettle = 7 * time.Second

// restClock is the sessions' timer (Options.AfterFunc) that fires only when
// the test says.
type restClock struct {
	mu sync.Mutex
	fs []*restTimer
}

type restTimer struct {
	d    time.Duration
	f    func()
	over bool
}

func (c *restClock) afterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &restTimer{d: d, f: f}
	c.fs = append(c.fs, t)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := !t.over
		t.over = true
		return was
	}
}

// pending counts the timers of the settle time not fired or stopped.
func (c *restClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, t := range c.fs {
		if t.d == restSettle && !t.over {
			n++
		}
	}
	return n
}

// fire runs the timers of the settle time not fired or stopped.
func (c *restClock) fire() int {
	c.mu.Lock()
	var run []func()
	for _, t := range c.fs {
		if t.d == restSettle && !t.over {
			t.over = true
			run = append(run, t.f)
		}
	}
	c.mu.Unlock()
	for _, f := range run {
		f()
	}
	return len(run)
}

// A member whose program's word puts its working back to rest has reported
// no turn's end: the member after it is not started and nothing is handed
// on; the member reads as running and waiting on nobody, the run as
// running. Its reported done then starts the member after it.
func TestAMemberPutBackToRestByItsProgramsWordHandsNothingOn(t *testing.T) {
	e, fl := newEngine(t)
	clock := &restClock{}
	fl.afterFunc, fl.titleSettle = clock.afterFunc, restSettle
	fl.onLaunch = func(name string, p *sessiontest.FakeProc, _ *session.Local) {
		if name == "lead" {
			_ = p.Print(programStatus("working") + "> ")
		}
	}
	run, err := e.Launch(t.Context(), testCrew(immediate("lead", "Plan it."), after("next", "Go on.", "lead")))
	if err != nil {
		t.Fatal(err)
	}
	waitLogged(t, e, run.ID, "typed lead's prompt", 1, 30*time.Second)
	l, p := fl.member("lead")
	waitTrue(t, "lead working", func() bool {
		a := l.Info().Attention
		return a.State == session.AttentionWorking && a.Source == session.SourceStatus
	})
	if err := p.Print(programStatus("idle")); err != nil {
		t.Fatal(err)
	}
	waitTrue(t, "the watch armed", func() bool { return clock.pending() == 1 })
	if n := clock.fire(); n != 1 {
		t.Fatalf("%d fired", n)
	}
	if a := l.Info().Attention; a.State != session.AttentionNone || a.Source != session.SourceStatus {
		t.Fatalf("lead shows %+v", a)
	}
	lead, next := memberOf(t, e, run.ID, "lead"), memberOf(t, e, run.ID, "next")
	if lead.Status != MemberRunning || lead.NeedsInput || lead.Unconfirmed != "" || next.Status != MemberPending {
		t.Fatalf("lead %+v, next %+v", lead, next)
	}
	if r, _ := e.Get(run.ID); r.State != RunRunning || r.NeedsInput != 0 {
		t.Fatalf("the run: %s, %d need input", r.State, r.NeedsInput)
	}
	if got := fl.launched(); len(got) != 1 {
		t.Fatalf("launched %v", got)
	}
	if err := l.TrySetAttentionFull(session.AttentionDone, "planned", session.SourceAPI, session.KindDone, nil); err != nil {
		t.Fatal(err)
	}
	waitMember(t, e, run.ID, "next", func(m MemberState) bool { return m.Status != MemberPending && m.SessionID != "" })
}
