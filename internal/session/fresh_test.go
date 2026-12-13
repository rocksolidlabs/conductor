package session

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// freshSession is openingSession with a launch that could start a fresh
// chat (Options.FreshChat), changed by edit before it starts.
func freshSession(t *testing.T, edit func(*Info, *Options)) (*Local, *fakeProc) {
	t.Helper()
	p := newFakeProc()
	info := Info{ID: "fresh", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
		AgentSession: &AgentSession{ID: "11111111-2222-4333-8444-555555555555", Source: AgentSessionSet}}
	opts := Options{ScrollbackBytes: 4096, PromptShape: builtInShape(t, "claude"),
		TrustPattern: memberTrust, TrustAnswers: memberTrustAnswers, FreshChat: true}
	if edit != nil {
		edit(&info, &opts)
	}
	s := NewLocal(info, p, quiet(opts))
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	return s, p
}

// waysOf is every way message sink holds now, in order.
func waysOf(sink *chanSink) []proto.Way {
	var ways []proto.Way
	for i := 0; i < sink.count(); i++ {
		f, err := proto.Decode(sink.frame(i))
		if err != nil || f.Type != proto.TypeControl {
			continue
		}
		var w proto.Way
		if json.Unmarshal(f.Payload, &w) == nil && w.T == proto.CtlWay {
			ways = append(ways, w)
		}
	}
	return ways
}

// freshesOf is every fresh message sink holds now, in order: the fact
// each says.
func freshesOf(t *testing.T, sink *chanSink) []bool {
	t.Helper()
	var said []bool
	for i := 0; i < sink.count(); i++ {
		f, err := proto.Decode(sink.frame(i))
		if err != nil || f.Type != proto.TypeControl {
			continue
		}
		var m struct {
			T     string `json:"t"`
			Fresh *bool  `json:"fresh"`
		}
		if json.Unmarshal(f.Payload, &m) == nil && m.T == proto.CtlFresh {
			if m.Fresh == nil {
				t.Fatalf("a fresh message without its fact: %s", f.Payload)
			}
			said = append(said, *m.Fresh)
		}
	}
	return said
}

// welcomedFresh is the welcome's fresh, of the welcome sink was sent.
func welcomedFresh(t *testing.T, sink *chanSink) bool {
	t.Helper()
	var w proto.Welcome
	if err := json.Unmarshal(welcomeOf(t, sink), &w); err != nil || w.T != proto.CtlWelcome {
		t.Fatalf("the welcome: %v", err)
	}
	return w.Fresh
}

// toldNotFresh waits for a fresh message on sink saying the session is no
// longer fresh, and fails unless it is the one fresh message sink was
// sent and no way message came with it: the telling says the fact alone.
func toldNotFresh(t *testing.T, sub *Subscription, sink *chanSink) {
	t.Helper()
	moveWaitFor(t, "a fresh message", func() bool { return len(freshesOf(t, sink)) > 0 })
	drainedSub(t, sub)
	if said, ways := freshesOf(t, sink), waysOf(sink); len(said) != 1 || said[0] || len(ways) != 0 {
		t.Fatalf("the fresh messages %v, the way messages %+v", said, ways)
	}
}

// The fact at launch: a server session whose launch could start a fresh
// chat is fresh, as its welcome says; the Shell, an agent without a chat
// and a launch with an added folder (FreshChat false: api.freshCapable),
// a crew's member, a resumed conversation, a launch with a first message
// and a hosted session are not.
func TestTheFreshFactAtLaunch(t *testing.T) {
	for _, c := range []struct {
		name  string
		edit  func(*Info, *Options)
		fresh bool
	}{
		{"a server session of an agent that opens in Chat", nil, true},
		{"a Shell, an agent without a chat, an added folder", func(_ *Info, o *Options) { o.FreshChat = false }, false},
		{"a crew's member", func(i *Info, _ *Options) { i.Crew = &CrewRef{RunID: "run-1", Member: "lead"} }, false},
		{"a resumed conversation", func(i *Info, _ *Options) {
			i.AgentSession = &AgentSession{ID: "conv-1", Resumable: true, Source: AgentSessionResumed}
		}, false},
		{"a launch with a first message", func(_ *Info, o *Options) { o.LaunchMessage = true }, false},
		{"a hosted session", func(i *Info, _ *Options) { i.Kind = KindHosted }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := freshSession(t, c.edit)
			_, sink := openController(t, s)
			if got := welcomedFresh(t, sink); got != c.fresh || s.Fresh() != c.fresh {
				t.Fatalf("welcome fresh %v, Fresh %v, want %v", got, s.Fresh(), c.fresh)
			}
		})
	}
}

// The first write of every kind ends the fact, once, told to every viewer
// by one fresh message, and no way message: a key, a paste, a click's report, a move's report
// from a page that sends one, a submitted line. An answer the exemption
// takes and the terminal's own report are no write, and say nothing.
func TestTheFirstWriteEndsTheFreshFact(t *testing.T) {
	for _, c := range []struct {
		name string
		keys string
	}{
		{"a key", "x"},
		{"a paste", "\x1b[200~fix it\x1b[201~"},
		{"a click's report", "\x1b[<0;10;5M"},
		{"a move's report from a page that sends one", "\x1b[<35;10;5M"},
		{"a legacy move's report", "\x1b[MC*%"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, p := freshSession(t, nil)
			draw(t, s, p, claudePromptRow(""))
			sub, _ := openController(t, s)
			other, sink := openController(t, s)
			if !welcomedFresh(t, sink) {
				t.Fatal("not fresh before the write")
			}
			if err := s.Input(sub, []byte(c.keys)); err != nil {
				t.Fatal(err)
			}
			toldNotFresh(t, other, sink)
			if s.Fresh() {
				t.Fatal("still fresh")
			}
			// Another write says nothing more.
			if err := s.Input(sub, []byte("y")); err != nil {
				t.Fatal(err)
			}
			untilIdle(t, s)
			toldNotFresh(t, other, sink)
		})
	}
	t.Run("a submitted line", func(t *testing.T) {
		s, p := freshSession(t, nil)
		draw(t, s, p, claudePromptRow(""))
		other, sink := openController(t, s)
		if _, err := s.Submit(context.Background(), Submission{Text: "a line", ByName: "crew"}); err != nil && !errors.Is(err, ErrSubmitPending) {
			t.Fatal(err)
		}
		toldNotFresh(t, other, sink)
	})
	for _, c := range []struct {
		name  string
		keys  string
		trust bool
	}{
		{"an answer the exemption takes", "2", true},
		{"the terminal's own report", "\x1b[12;40R", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, p := freshSession(t, nil)
			if c.trust {
				draw(t, s, p, memberTrustFrame)
				trustShown(t, s)
			} else {
				draw(t, s, p, claudePromptRow(""))
			}
			sub, sink := openController(t, s)
			if err := s.Input(sub, []byte(c.keys)); err != nil {
				t.Fatal(err)
			}
			untilIdle(t, s)
			if s.Written() || !s.Fresh() {
				t.Fatalf("written %v, fresh %v", s.Written(), s.Fresh())
			}
			drainedSub(t, sub)
			if said, ways := freshesOf(t, sink), waysOf(sink); len(said) != 0 || len(ways) != 0 {
				t.Fatalf("told %v, ways %+v", said, ways)
			}
		})
	}
}

// The first write is never held for the telling: with the telling held
// before its lock, the write is done and the fact ended, and the viewers
// are told once it goes on.
func TestTheFirstWriteIsNotHeldForItsTelling(t *testing.T) {
	s, p := freshSession(t, nil)
	draw(t, s, p, claudePromptRow(""))
	sub, _ := openController(t, s)
	other, sink := openController(t, s)
	reached, release := make(chan struct{}), make(chan struct{})
	hold := func() {
		close(reached)
		<-release
	}
	s.beforeFreshTell.Store(&hold)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	if err := s.Input(sub, []byte("x")); err != nil {
		t.Fatal(err)
	}
	untilIdle(t, s)
	<-reached
	if !s.Written() || s.Fresh() {
		t.Fatalf("written %v, fresh %v while the telling is held", s.Written(), s.Fresh())
	}
	drainedSub(t, other)
	if said := freshesOf(t, sink); len(said) != 0 {
		t.Fatalf("told before the telling: %v", said)
	}
	close(release)
	toldNotFresh(t, other, sink)
}

// A turn begun ends the fact for the terminal: once the conversation is
// one a turn has begun in, the viewers are told, and a conversation the
// agent takes up afterwards that no turn has begun in leaves it ended
// (latched), telling nothing more.
func TestATurnBegunEndsTheFreshFactForItsTerminal(t *testing.T) {
	s, _ := freshSession(t, nil)
	other, sink := openController(t, s)
	s.ReportAgentSession("22222222-2222-4333-8444-555555555555", PolicyLatest, true)
	toldNotFresh(t, other, sink)
	s.ReportAgentSession("33333333-2222-4333-8444-555555555555", PolicyLatest, false)
	if s.turnBegunNow() || s.Fresh() {
		t.Fatalf("turn begun %v, fresh %v after another conversation", s.turnBegunNow(), s.Fresh())
	}
	toldNotFresh(t, other, sink)
}

// turnBegunNow is turnBegunLocked under the lock.
func (s *Local) turnBegunNow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnBegunLocked()
}

// A crew formed around the session ends the fact, told; a reservation of
// the session for one that fails leaves it.
func TestACrewEndsTheFreshFactAndAFailedAdoptionDoesNot(t *testing.T) {
	s, _ := freshSession(t, nil)
	other, sink := openController(t, s)
	release, err := s.ReserveAdoption()
	if err != nil {
		t.Fatal(err)
	}
	release()
	drainedSub(t, other)
	if !s.Fresh() || len(freshesOf(t, sink)) != 0 || len(waysOf(sink)) != 0 {
		t.Fatalf("after a failed adoption: fresh %v, told %v, ways %+v", s.Fresh(), freshesOf(t, sink), waysOf(sink))
	}
	if !s.SetCrew(CrewRef{RunID: "run-1", Member: "lead"}) {
		t.Fatal("SetCrew refused")
	}
	toldNotFresh(t, other, sink)
}

// A move ends the fact as it is committed (its way message, moving, says
// it), and a fresh move whose chat does not start goes back to a terminal
// started anew on the fresh conversation, fresh again: told by the way message at the move's end,
// and not before, while the new terminal's output already reaches the
// viewer (the way message that began the move holds every window's keys
// meanwhile).
func TestAMoveEndsTheFreshFactAndAFreshTerminalBringsItBack(t *testing.T) {
	s, p := freshSession(t, nil)
	draw(t, s, p, claudePromptRow(""))
	other, sink := openController(t, s)
	f, ts, fresh := sessiontest.NewFakeProtocol(), &terminals{}, &terminals{}
	ts.cleanup(t)
	fresh.cleanup(t)
	f.BeginErr = errors.New("the chat does not start")
	reached, release := make(chan struct{}), make(chan struct{})
	hold := func() {
		close(reached)
		<-release
	}
	s.beforeMoveEnd.Store(&hold)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	starts := freshStarts(f, ts, fresh)
	st, err := s.SwapWay(WayProtocol, MoveStarts{Protocol: f.Start(), Terminal: ts.start, Gone: GroupGone, Fresh: &starts})
	if err != nil || !st.Moving {
		t.Fatalf("the press: %+v %v", st, err)
	}
	<-reached
	if s.Fresh() {
		t.Fatal("fresh while the move runs")
	}
	var np *fakeProc
	moveWaitFor(t, "the terminal started anew", func() bool {
		ts.mu.Lock()
		defer ts.mu.Unlock()
		if len(ts.procs) == 1 {
			np = ts.procs[0]
		}
		return np != nil
	})
	np.outW.Write([]byte("the new terminal's output"))
	moveWaitFor(t, "the new output", func() bool {
		for i := 0; i < sink.count(); i++ {
			if f, err := proto.Decode(sink.frame(i)); err == nil && f.Type == proto.TypeOutput && string(f.Payload) == "the new terminal's output" {
				return true
			}
		}
		return false
	})
	drainedSub(t, other)
	ways := waysOf(sink)
	if len(ways) == 0 || ways[0].Fresh || !ways[0].Moving {
		t.Fatalf("the move's first way message: %+v", ways)
	}
	for _, w := range ways {
		if w.Fresh {
			t.Fatalf("told fresh before the move's end: %+v", ways)
		}
	}
	close(release)
	settled(t, s)
	drainedSub(t, other)
	last := waysOf(sink)
	if w := last[len(last)-1]; !w.Fresh || w.Moving || w.Way != WayTerminal || !s.Fresh() {
		t.Fatalf("after the move: %+v, fresh %v", last, s.Fresh())
	}
}

// A write accounted for the terminal before is never told over the
// terminal started anew: its telling is dropped, and the fact of the new
// terminal stands as its own way message said it.
func TestAFirstWritesTellingIsDroppedForATerminalStartedAnew(t *testing.T) {
	s, p := freshSession(t, nil)
	draw(t, s, p, claudePromptRow(""))
	sub, _ := openController(t, s)
	reached, release := make(chan struct{}), make(chan struct{})
	hold := func() {
		close(reached)
		<-release
	}
	s.beforeFreshTell.Store(&hold)
	if err := s.Input(sub, []byte("x")); err != nil {
		t.Fatal(err)
	}
	<-reached
	s.beforeFreshTell.Store(nil)
	// What a terminal started anew does to the fact meanwhile
	// (renewTerminalLocked, then its way message in startWay): nothing
	// written to it.
	s.mu.Lock()
	s.renewWritten()
	s.turnLatched = s.turnBegunLocked()
	s.freshGen.Add(1)
	s.sendWayLocked("")
	s.mu.Unlock()
	if !s.Fresh() {
		t.Fatal("the terminal started anew is not fresh")
	}
	other, sink := openController(t, s)
	close(release)
	moveWaitFor(t, "the dropped telling", func() bool { return s.freshTells.Load() == 1 })
	drainedSub(t, other)
	if said, ways := freshesOf(t, sink), waysOf(sink); len(said) != 0 || len(ways) != 0 || !welcomedFresh(t, sink) {
		t.Fatalf("after the dropped telling: %v %+v", said, ways)
	}
}

// An ended session takes no fresh move: its viewers are told as it ends,
// by a fresh message alone.
func TestTheEndEndsTheFreshFact(t *testing.T) {
	s, _ := freshSession(t, nil)
	_, sink := openController(t, s)
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	moveWaitFor(t, "a fresh message", func() bool { return len(freshesOf(t, sink)) > 0 })
	if said, ways := freshesOf(t, sink), waysOf(sink); len(said) != 1 || said[0] || len(ways) != 0 || s.Fresh() {
		t.Fatalf("at the end: told %v, ways %+v", said, ways)
	}
}

// A fresh move whose chat did not start went back to a terminal started
// anew, its way message saying why: a window attached after it is welcomed
// fresh, and its first key tells it and the first window the fact alone.
// Neither is handed the move's sentence again, nor any way message: what
// each shows of the failed move stays as it was.
func TestAFirstWriteAfterAFailedMoveTellsTheFactAlone(t *testing.T) {
	s, p := freshSession(t, nil)
	draw(t, s, p, claudePromptRow(""))
	first, sink := openController(t, s)
	f, ts, fresh := sessiontest.NewFakeProtocol(), &terminals{}, &terminals{}
	ts.cleanup(t)
	fresh.cleanup(t)
	f.BeginErr = errors.New("the chat does not start")
	starts := freshStarts(f, ts, fresh)
	st, err := s.SwapWay(WayProtocol, MoveStarts{Protocol: f.Start(), Terminal: ts.start, Gone: GroupGone, Fresh: &starts})
	if err != nil || !st.Moving {
		t.Fatalf("the press: %+v %v", st, err)
	}
	settled(t, s)
	drainedSub(t, first)
	ways := waysOf(sink)
	last := ways[len(ways)-1]
	if last.Why == "" || !last.Fresh || last.Way != WayTerminal || !s.Fresh() {
		t.Fatalf("the move's end: %+v, fresh %v", ways, s.Fresh())
	}
	second, later := openController(t, s)
	if !welcomedFresh(t, later) {
		t.Fatal("the later window is not welcomed fresh")
	}
	if err := s.Input(second, []byte("x")); err != nil {
		t.Fatal(err)
	}
	toldNotFresh(t, second, later)
	moveWaitFor(t, "the first window's fresh message", func() bool { return len(freshesOf(t, sink)) > 0 })
	drainedSub(t, first)
	if said, now := freshesOf(t, sink), waysOf(sink); len(said) != 1 || said[0] || len(now) != len(ways) {
		t.Fatalf("the first window after the key: told %v, ways %+v (had %d)", said, now, len(ways))
	}
}
