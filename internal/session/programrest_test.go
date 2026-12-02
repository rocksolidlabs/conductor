package session

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A Codex terminal's working shown follows the program's own word back to
// rest (watchRestLocked, programRested): the program writes working as it
// starts a conversation and idle once the start is over, and idle as a turn
// is interrupted, with no report of a turn's end. The watch's timer is the
// session's fake clock (Options.AfterFunc): every fire is the test's call.

// restSettle is the settle time of the sessions here: no other timer of
// theirs has it.
const restSettle = 7 * time.Second

// restLog is what the session hands on (Options.OnActivity), as the crew
// engine and the webhooks read it: each attention entry's state.
type restLog struct {
	mu     sync.Mutex
	states []AttentionState
}

func (l *restLog) add(_ string, e ActivityEntry, st AttentionState, _ string) {
	if e.Type != ActivityAttention {
		return
	}
	l.mu.Lock()
	l.states = append(l.states, st)
	l.mu.Unlock()
}

func (l *restLog) all() []AttentionState {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.states)
}

// handed waits until the session has handed on exactly want: an entry goes
// on after its change, outside the session's lock (recordOwn). The bound
// only bounds a hang.
func (l *restLog) handed(t *testing.T, want ...AttentionState) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !slices.Equal(l.all(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("handed on %v, want %v", l.all(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// every is each timer of d the clock was asked for: pending, fired or
// stopped.
func (c *fakeTimers) every(d time.Duration) []*fakeTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []*fakeTimer
	for _, tm := range c.ts {
		if tm.d == d {
			out = append(out, tm)
		}
	}
	return out
}

// callEach calls the callback of each of timers, stopped or fired ones
// too: a timer's Stop does not keep out a callback already under way.
func callEach(timers []*fakeTimer) {
	for _, tm := range timers {
		tm.f()
	}
}

// codexAtRest is a Codex terminal on the conversation convA, its title
// naming it, on a fake clock, handing its entries to the returned log.
// When replied, its first turn ended (a reported done, as its hook's) and
// a person's Enter came after it: the done withdrawn, the next turn's
// status shows.
func codexAtRest(t *testing.T, replied bool, opts ...func(*Options)) (*Local, *fakeProc, *fakeTimers, *restLog) {
	t.Helper()
	clock, log := &fakeTimers{}, &restLog{}
	o := codexTerminal(true)
	o.TitleSettle, o.AfterFunc, o.OnActivity = restSettle, clock.AfterFunc, log.add
	for _, f := range opts {
		f(&o)
	}
	p := newFakeProc()
	s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
		AgentSession: &AgentSession{ID: convA, Resumable: true}}, p, o)
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	if replied {
		s.SetAttention(AttentionDone, "a turn of its own", SourceAPI)
		log.handed(t, AttentionDone)
		sub, err := s.Attach("", RoleControl, "", 80, 24, newChanSink(false))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Input(sub, []byte("\r")); err != nil {
			t.Fatal(err)
		}
		nextWrite(t, p)
		waitAttention(t, s, func(a Attention) bool { return a.State == AttentionNone })
		s.Detach(sub)
	}
	out(p, threadTitle(convA))
	return s, p, clock, log
}

// atRest reports the empty state the program's word back to rest shows.
func atRest(a Attention) bool { return a.State == AttentionNone && a.Source == SourceStatus }

// apiWorks reports whether the session shows working from a report.
func apiWorks(a Attention) bool { return a.State == AttentionWorking && a.Source == SourceAPI }

// fireOnce fires the watch's timer, failing unless exactly one was armed.
func fireOnce(t *testing.T, clock *fakeTimers) {
	t.Helper()
	if n := clock.fire(restSettle); n != 1 {
		t.Fatalf("%d of the watch's timers fired, want 1", n)
	}
}

// 1: the program's working, then its idle or its done and no report: the
// row is at rest once the settle time has passed, and nothing is made of
// it: no entry, no done, no first reply.
func TestTheProgramsIdleOrDoneAfterItsWorkingShowsTheSessionAtRest(t *testing.T) {
	for _, end := range []string{StatusIdle, StatusDone} {
		t.Run(end, func(t *testing.T) {
			s, p, clock, log := codexAtRest(t, false)
			out(p, codexStatus(StatusWorking, ""))
			waitAttention(t, s, statusWorks)
			log.handed(t, AttentionWorking)
			out(p, codexStatus(end, ""))
			if a := s.Info().Attention; !statusWorks(a) {
				t.Fatalf("before the settle time: %+v", a)
			}
			fireOnce(t, clock)
			if a := s.Info().Attention; !atRest(a) {
				t.Fatalf("after the settle time: %+v", a)
			}
			if s.Info().FirstTurn {
				t.Fatal("a first reply was made of it")
			}
			if got := log.all(); !slices.Equal(got, []AttentionState{AttentionWorking}) {
				t.Fatalf("handed on %v", got)
			}
		})
	}
}

// 2: a report of the turn's end and the settle time's end, in both orders:
// before the fire, done, and the fire does nothing; after it, the empty
// state and then done. Handed on, either way: working, then one done,
// nothing between.
func TestAReportOfTheTurnsEndBeforeOrAfterTheProgramsRest(t *testing.T) {
	t.Run("the report first", func(t *testing.T) {
		s, p, clock, log := codexAtRest(t, true)
		out(p, codexStatus(StatusWorking, ""))
		waitAttention(t, s, statusWorks)
		out(p, codexStatus(StatusDone, ""))
		armed := clock.every(restSettle)
		if clock.pending(restSettle) != 1 {
			t.Fatal("the program's done armed nothing")
		}
		s.SetAttention(AttentionDone, "the turn's end", SourceAPI)
		callEach(armed)
		if a := s.Info().Attention; a.State != AttentionDone {
			t.Fatalf("after the fire: %+v", a)
		}
		log.handed(t, AttentionDone, AttentionWorking, AttentionDone)
	})
	t.Run("the fire first", func(t *testing.T) {
		s, p, clock, log := codexAtRest(t, true)
		out(p, codexStatus(StatusWorking, ""))
		waitAttention(t, s, statusWorks)
		out(p, codexStatus(StatusDone, ""))
		fireOnce(t, clock)
		if a := s.Info().Attention; !atRest(a) {
			t.Fatalf("after the fire: %+v", a)
		}
		s.SetAttention(AttentionDone, "the turn's end", SourceAPI)
		if a := s.Info().Attention; a.State != AttentionDone {
			t.Fatalf("after the report: %+v", a)
		}
		log.handed(t, AttentionDone, AttentionWorking, AttentionDone)
	})
}

// 3: a working its hook reported is put back to rest by the program's
// word, whichever came first: the hook's working then the program's idle,
// and a hook's working that comes after the idle.
func TestAHooksWorkingIsPutBackToRestByTheProgramsWord(t *testing.T) {
	t.Run("the hook's working, then the program's idle", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		out(p, codexStatus(StatusWorking, ""))
		s.SetAttention(AttentionWorking, "", SourceAPI)
		waitAttention(t, s, apiWorks)
		out(p, codexStatus(StatusIdle, ""))
		fireOnce(t, clock)
		if a := s.Info().Attention; !atRest(a) {
			t.Fatalf("after the fire: %+v", a)
		}
	})
	t.Run("the program's idle, then the hook's working", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		out(p, codexStatus(StatusIdle, ""))
		if n := clock.pending(restSettle); n != 0 {
			t.Fatalf("%d armed with no working shown", n)
		}
		s.SetAttention(AttentionWorking, "", SourceAPI)
		fireOnce(t, clock)
		if a := s.Info().Attention; !atRest(a) {
			t.Fatalf("after the fire: %+v", a)
		}
	})
}

// 4: an idle written during a turn shows the session at rest and does
// nothing else: the move noted is not made, the terminal's process runs,
// and the move is made at the turn's end reported.
func TestAnIdleWrittenDuringATurnShowsTheSessionAtRestAndMovesNothing(t *testing.T) {
	s, p, clock, _ := codexAtRest(t, true)
	m, f, ts := gateStarts(t)
	out(p, codexStatus(StatusWorking, ""))
	waitAttention(t, s, statusWorks)
	if st, err := s.SwapWay(WayProtocol, m); err != nil || st.Noted != WayProtocol || st.Why != MovesToChatWords {
		t.Fatalf("the press during the turn: %+v %v", st, err)
	}
	out(p, codexStatus(StatusIdle, ""))
	fireOnce(t, clock)
	if a := s.Info().Attention; !atRest(a) {
		t.Fatalf("after the fire: %+v", a)
	}
	if to, _ := s.Noted(); to != WayProtocol {
		t.Fatalf("noted %q", to)
	}
	untouched(t, s, p, f, ts)
	s.SetAttention(AttentionDone, "the turn's end", SourceAPI)
	settled(t, s)
	if s.Way() != WayProtocol || f.StartedOn() != convA {
		t.Fatalf("way %q, a chat on %q", s.Way(), f.StartedOn())
	}
}

// 5: the settle time runs from the last event. Idle, working, idle: the
// first idle's fire does nothing, the second's shows the session at rest.
// A key typed meanwhile, or a report made again, puts it off, and its fire
// still comes. A line
// entered meanwhile, the program's working after it: nothing fires.
func TestTheProgramsRestIsTimedFromTheLastEvent(t *testing.T) {
	t.Run("idle, working, idle", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		out(p, codexStatus(StatusWorking, ""), codexStatus(StatusIdle, ""))
		first := clock.every(restSettle)
		if len(first) != 1 {
			t.Fatalf("%d timers for the first idle", len(first))
		}
		out(p, codexStatus(StatusWorking, ""))
		if n := clock.pending(restSettle); n != 0 {
			t.Fatalf("%d armed while the program works", n)
		}
		out(p, codexStatus(StatusIdle, ""))
		callEach(first)
		if a := s.Info().Attention; !statusWorks(a) {
			t.Fatalf("after the first idle's fire: %+v", a)
		}
		fireOnce(t, clock)
		if a := s.Info().Attention; !atRest(a) {
			t.Fatalf("after the second idle's fire: %+v", a)
		}
	})
	t.Run("a key typed meanwhile", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		sub, err := s.Attach("", RoleControl, "", 80, 24, newChanSink(false))
		if err != nil {
			t.Fatal(err)
		}
		out(p, codexStatus(StatusWorking, ""), codexStatus(StatusIdle, ""))
		before := clock.every(restSettle)
		if len(before) != 1 {
			t.Fatalf("%d timers for the idle", len(before))
		}
		if err := s.Input(sub, []byte("x")); err != nil {
			t.Fatal(err)
		}
		nextWrite(t, p)
		callEach(before)
		if a := s.Info().Attention; !statusWorks(a) {
			t.Fatalf("the fire from before the key: %+v", a)
		}
		fireOnce(t, clock)
		if a := s.Info().Attention; !atRest(a) {
			t.Fatalf("the fire after the key: %+v", a)
		}
	})
	t.Run("a report again meanwhile", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		out(p, codexStatus(StatusWorking, ""))
		s.SetAttention(AttentionWorking, "", SourceAPI)
		waitAttention(t, s, apiWorks)
		out(p, codexStatus(StatusIdle, ""))
		before := clock.every(restSettle)
		s.SetAttention(AttentionWorking, "", SourceAPI)
		callEach(before)
		if a := s.Info().Attention; !apiWorks(a) {
			t.Fatalf("the fire from before the report: %+v", a)
		}
		fireOnce(t, clock)
		if a := s.Info().Attention; !atRest(a) {
			t.Fatalf("the fire after the report: %+v", a)
		}
	})
	t.Run("a line entered meanwhile", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		sub, err := s.Attach("", RoleControl, "", 80, 24, newChanSink(false))
		if err != nil {
			t.Fatal(err)
		}
		out(p, codexStatus(StatusWorking, ""), codexStatus(StatusIdle, ""))
		if err := s.Input(sub, []byte("go on\r")); err != nil {
			t.Fatal(err)
		}
		nextWrite(t, p)
		out(p, codexStatus(StatusWorking, ""))
		if n := clock.pending(restSettle); n != 0 {
			t.Fatalf("%d armed while the program works", n)
		}
		callEach(clock.every(restSettle))
		if a := s.Info().Attention; !statusWorks(a) {
			t.Fatalf("after the line: %+v", a)
		}
	})
}

// 6: what the session keeps stays, and so does the working shown: a
// question kept aside, a permission request kept aside, a claim, a turn
// held for a typed text, a submission under way, the box's ask. A claim
// let go and a submission's end are events: the watch fires after them.
func TestTheProgramsRestLeavesWhatTheSessionKeeps(t *testing.T) {
	// armedOverWorking: the program's working, a working shown, then idle.
	armedOverWorking := func(t *testing.T, s *Local, p *fakeProc) {
		t.Helper()
		out(p, codexStatus(StatusWorking, ""))
		waitAttention(t, s, statusWorks)
	}
	for _, kind := range []string{KindPrompt, KindPermission} {
		t.Run("a "+kind+" kept aside", func(t *testing.T) {
			s, p, clock, _ := codexAtRest(t, true)
			armedOverWorking(t, s, p)
			s.Ask("Which file?", SourceAPI, kind, []Option{{Label: "Yes", Input: "1"}, {Label: "No", Input: "2"}})
			q := waitAttention(t, s, waits)
			s.SetAttention(AttentionWorking, "", SourceAPI)
			waitAttention(t, s, apiWorks)
			if !slices.Contains(s.Info().Kept, q.ID) {
				t.Fatalf("not kept aside: %v", s.Info().Kept)
			}
			out(p, codexStatus(StatusIdle, ""))
			fireOnce(t, clock)
			if a := s.Info().Attention; !apiWorks(a) || !slices.Contains(s.Info().Kept, q.ID) {
				t.Fatalf("after the fire: %+v, kept %v", a, s.Info().Kept)
			}
			s.SetAttention(AttentionDone, "", SourceAPI)
			if a := s.Info().Attention; a.ID != q.ID {
				t.Fatalf("at the turn's end: %+v, want the question %s again", a, q.ID)
			}
		})
	}
	t.Run("a claim", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		armedOverWorking(t, s, p)
		c := questionClaim{id: "q-claimed", token: 1 << 40}
		s.mu.Lock()
		if s.claims == nil {
			s.claims = map[string]questionClaim{}
		}
		s.claims[c.id] = c
		s.mu.Unlock()
		out(p, codexStatus(StatusIdle, ""))
		fireOnce(t, clock)
		if a := s.Info().Attention; !statusWorks(a) || !s.claimed(c.id) {
			t.Fatalf("after the fire: %+v", a)
		}
		s.mu.Lock()
		s.dropClaimLocked(c)
		s.mu.Unlock()
		fireOnce(t, clock)
		if a := s.Info().Attention; !atRest(a) {
			t.Fatalf("after the claim: %+v", a)
		}
	})
	t.Run("a turn held for a typed text", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		armedOverWorking(t, s, p)
		held := make(chan struct{})
		s.mu.Lock()
		s.held = held
		s.mu.Unlock()
		t.Cleanup(func() {
			s.mu.Lock()
			if s.held == held {
				s.held = nil
				close(held)
			}
			s.mu.Unlock()
		})
		out(p, codexStatus(StatusIdle, ""))
		fireOnce(t, clock)
		s.mu.Lock()
		still := s.held == held
		s.mu.Unlock()
		if a := s.Info().Attention; !statusWorks(a) || !still {
			t.Fatalf("after the fire: %+v, held %v", a, still)
		}
	})
	t.Run("a submission under way", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		armedOverWorking(t, s, p)
		s.submitting <- struct{}{}
		out(p, codexStatus(StatusIdle, ""))
		fireOnce(t, clock)
		if a := s.Info().Attention; !statusWorks(a) {
			t.Fatalf("after the fire: %+v", a)
		}
		s.giveTurn()
		fireOnce(t, clock)
		if a := s.Info().Attention; !atRest(a) {
			t.Fatalf("after the submission: %+v", a)
		}
	})
	t.Run("the box's ask", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		armedOverWorking(t, s, p)
		s.AskBox(false)
		out(p, codexStatus(StatusIdle, ""))
		fireOnce(t, clock)
		if a := s.AgentAttention(); !statusWorks(a) {
			t.Fatalf("after the fire: %+v", a)
		}
		if a := s.Info().Attention; a.Source != SourceBox {
			t.Fatalf("the box's ask: %+v", a)
		}
	})
}

// claimed is claimedLocked under the lock.
func (s *Local) claimed(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.claimedLocked(id)
}

// 7: clear arms nothing and drops what was armed; a fire after a stop,
// after a move began, or once the terminal was started again does nothing.
func TestTheProgramsRestDoesNothingAfterAClearAStopAMoveOrANewTerminal(t *testing.T) {
	t.Run("clear", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		out(p, codexStatus(StatusWorking, ""), codexStatus(StatusIdle, ""))
		armed := clock.every(restSettle)
		out(p, codexStatus(StatusClear, ""))
		if n := clock.pending(restSettle); n != 0 {
			t.Fatalf("%d armed after clear", n)
		}
		callEach(armed)
		if a := s.Info().Attention; !statusWorks(a) {
			t.Fatalf("after clear: %+v", a)
		}
	})
	t.Run("a stop", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		out(p, codexStatus(StatusWorking, ""), codexStatus(StatusIdle, ""))
		armed := clock.every(restSettle)
		if err := s.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
		callEach(armed)
		if a := s.Info().Attention; atRest(a) {
			t.Fatalf("after the stop: %+v", a)
		}
	})
	t.Run("a move begun", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		out(p, codexStatus(StatusWorking, ""), codexStatus(StatusIdle, ""))
		armed := clock.every(restSettle)
		s.mu.Lock()
		s.beginMoveLocked()
		s.mu.Unlock()
		callEach(armed)
		a := s.Info().Attention
		s.finishMove("", "")
		if !statusWorks(a) {
			t.Fatalf("after the move began: %+v", a)
		}
	})
	t.Run("a terminal started again", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		out(p, codexStatus(StatusWorking, ""), codexStatus(StatusIdle, ""))
		armed := clock.every(restSettle)
		s.SetAttention(AttentionDone, "the turn's end", SourceAPI)
		ts := &terminals{}
		ts.cleanup(t)
		f := sessiontest.NewFakeProtocol()
		toChatWith(t, s, f.Start(), ts)
		f.TurnStarted("t")
		f.TurnEnded("done", Usage{})
		moveWaitFor(t, "the chat's turn's end", func() bool { return s.Info().Attention.State == AttentionDone })
		if _, err := s.SwapWay(WayTerminal, MoveStarts{Terminal: ts.start}); err != nil {
			t.Fatal(err)
		}
		settled(t, s)
		if s.Way() != WayTerminal || len(ts.started()) != 1 {
			t.Fatalf("way %q, terminals %v", s.Way(), ts.started())
		}
		// The terminal before wrote idle last; the one now has said nothing.
		s.SetAttention(AttentionWorking, "", SourceAPI)
		if n := clock.pending(restSettle); n != 0 {
			t.Fatalf("%d armed on the terminal before's word", n)
		}
		callEach(armed)
		if a := s.Info().Attention; !apiWorks(a) {
			t.Fatalf("after the old fire: %+v", a)
		}
		ts.mu.Lock()
		np := ts.procs[0]
		ts.mu.Unlock()
		out(np, codexStatus(StatusIdle, ""))
		fireOnce(t, clock)
		if a := s.Info().Attention; !atRest(a) {
			t.Fatalf("on the new terminal's idle: %+v", a)
		}
	})
}

// 8: a move noted while working shows, the working then put back to rest:
// the line says the move waits for the agent's next reply, the move stays
// noted, and goes back to the turn's sentence while the program works; a
// press on a terminal at rest is noted with that sentence, nothing
// stopped. A reported end makes either.
func TestAMoveNotedOnATerminalAtRestWaitsForTheAgentsNextReply(t *testing.T) {
	t.Run("noted during the turn", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		sink := newChanSink(false)
		sub, err := s.AttachWith(AttachOptions{Role: RoleControl, Name: "Ada", Cols: 80, Rows: 24}, sink)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Detach(sub) })
		m, f, ts := gateStarts(t)
		out(p, codexStatus(StatusWorking, ""))
		waitAttention(t, s, statusWorks)
		if st, err := s.SwapWay(WayProtocol, m); err != nil || st.Why != MovesToChatWords {
			t.Fatalf("the press during the turn: %+v %v", st, err)
		}
		out(p, codexStatus(StatusIdle, ""))
		fireOnce(t, clock)
		wayMsg(t, sink, "the next reply's sentence", func(w proto.Way) bool { return w.Noted == proto.WayProtocol && w.Why == AfterNextReplyWords })
		if to, why := s.Noted(); to != WayProtocol || why != AfterNextReplyWords {
			t.Fatalf("noted %q %q", to, why)
		}
		untouched(t, s, p, f, ts)
		out(p, codexStatus(StatusWorking, ""))
		wayMsg(t, sink, "the turn's sentence again", func(w proto.Way) bool { return w.Noted == proto.WayProtocol && w.Why == MovesToChatWords })
		s.SetAttention(AttentionDone, "the turn's end", SourceAPI)
		settled(t, s)
		if s.Way() != WayProtocol {
			t.Fatalf("way %q", s.Way())
		}
	})
	t.Run("pressed at rest", func(t *testing.T) {
		s, p, clock, _ := codexAtRest(t, true)
		m, f, ts := gateStarts(t)
		out(p, codexStatus(StatusWorking, ""), codexStatus(StatusIdle, ""))
		fireOnce(t, clock)
		st, err := s.SwapWay(WayProtocol, m)
		if err != nil || st.Noted != WayProtocol || st.Why != AfterNextReplyWords || st.Moving {
			t.Fatalf("the press: %+v %v", st, err)
		}
		untouched(t, s, p, f, ts)
		s.SetAttention(AttentionDone, "the turn's end", SourceAPI)
		settled(t, s)
		if s.Way() != WayProtocol {
			t.Fatalf("way %q", s.Way())
		}
	})
}

// 9: a line re-entered into a session whose working the program's word
// put back to rest, its agent not reporting taking it, is Unconfirmed: the
// session shows no turn. The same line while the working shows is not.
func TestALineReenteredAfterTheProgramsRestIsUnconfirmed(t *testing.T) {
	for _, rested := range []bool{false, true} {
		t.Run(map[bool]string{false: "working shown", true: "at rest"}[rested], func(t *testing.T) {
			s, p, clock, _ := codexAtRest(t, true, func(o *Options) { o.ConfirmSubmit, o.ConfirmWait = true, 50*time.Millisecond })
			out(p, codexStatus(StatusWorking, ""), codexStatus(StatusIdle, ""))
			if rested {
				fireOnce(t, clock)
			}
			res, err := s.Submit(t.Context(), Submission{Text: "Plan it.", Confirm: true})
			if err != nil || !res.Entered || !res.Reentered || res.Unconfirmed != rested {
				t.Fatalf("the line: %+v %v", res, err)
			}
			for _, want := range []string{"Plan it.", "\r", "\r"} {
				if got := written(t, p); got != want {
					t.Fatalf("written %q, want %q", got, want)
				}
			}
		})
	}
}
