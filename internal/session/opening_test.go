package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A session that opens in Chat (opening.go) and the written fact
// (written.go): the one admission of a fresh move, the opening's and a
// person's press alike, and what ends an opening.

// openingSession is a person's server session of Claude Code's prompt
// shape and trust question, launched fresh on a conversation of
// Conductor's (not resumable), in its terminal; opens says it opens in
// Chat, message that its launch carried a first message.
func openingSession(t *testing.T, opens, message bool) (*Local, *fakeProc) {
	t.Helper()
	p := newFakeProc()
	info := Info{ID: "opening", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
		AgentSession: &AgentSession{ID: "11111111-2222-4333-8444-555555555555", Source: AgentSessionSet}}
	s := NewLocal(info, p, quiet(Options{ScrollbackBytes: 4096, PromptShape: builtInShape(t, "claude"),
		TrustPattern: memberTrust, TrustAnswers: memberTrustAnswers, Opens: opens, LaunchMessage: message}))
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	return s, p
}

// openController attaches a controlling viewer to s.
func openController(t *testing.T, s *Local) (*Subscription, *chanSink) {
	t.Helper()
	sink := newChanSink(false)
	sub, err := s.Attach("", RoleControl, "", 80, 24, sink)
	if err != nil {
		t.Fatal(err)
	}
	return sub, sink
}

// trustShown waits for the trust question asked on s.
func trustShown(t *testing.T, s *Local) Attention {
	t.Helper()
	moveWaitFor(t, "the trust question asked", func() bool {
		att := s.Info().Attention
		return att.State == AttentionNeedsInput && att.Source == SourceTrust && att.ID != ""
	})
	return s.Info().Attention
}

// freshStarts is a fresh move's starts over f and ts, the way back from an
// unused chat over fresh.
func freshStarts(f *sessiontest.FakeProtocol, ts, fresh *terminals) MoveStarts {
	m := MoveStarts{Protocol: f.Start(), Terminal: ts.start, Gone: GroupGone}
	if fresh != nil {
		m.FreshTerminal = fresh.start
	}
	return m
}

// unusedNow is freshUnused under the lock.
func (s *Local) unusedNow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.freshUnused
}

// The written fact's matrix: the terminal's own automatic replies, whole or
// split across writes, are none; a mouse report, a key, a paste, a
// submitted line, an Enter alone and an extension's line are a write; an
// Escape is a write once the next committed write says it began no report
// (an exempt key after it too), and one nothing follows is unresolved; an
// arrow split across two writes is a write; a refused write establishes
// nothing, so a report-looking rest after a refused prefix is a write.
func TestWrittenFactMatrix(t *testing.T) {
	type step struct {
		keys     string
		refused  bool // written through a context already ended: refused, never committed
		question bool // AnswerInput naming the trust question shown
	}
	for _, c := range []struct {
		name       string
		trust      bool
		steps      []step
		written    bool
		unresolved bool
	}{
		{name: "a cursor position report", steps: []step{{keys: "\x1b[12;40R"}}},
		{name: "a status report and both device attributes", steps: []step{{keys: "\x1b[0n\x1b[?62;22c\x1b[>0;276;0c"}}},
		{name: "a mode report, a window report, focus in and out", steps: []step{{keys: "\x1b[?2004;1$y\x1b[8;24;80t\x1b[I\x1b[O"}}},
		{name: "kitty keyboard flags", steps: []step{{keys: "\x1b[?0u"}}},
		{name: "a colour reply", steps: []step{{keys: "\x1b]11;rgb:1e1e/1e1e/1e1e\x1b\\"}}},
		{name: "a DCS reply", steps: []step{{keys: "\x1bP>|xterm.js(5.5.0)\x1b\\"}}},
		{name: "a report split across writes", steps: []step{{keys: "\x1b[12;4"}, {keys: "0R"}}},
		{name: "a report's prefix nothing follows", steps: []step{{keys: "\x1b[12;4"}}, unresolved: true},
		{name: "an SGR mouse click", steps: []step{{keys: "\x1b[<0;10;5M"}}, written: true},
		{name: "a urxvt mouse click", steps: []step{{keys: "\x1b[32;10;5M"}}, written: true},
		{name: "a legacy mouse click", steps: []step{{keys: "\x1b[M #%"}}, written: true},
		// A pointer's move with no button held is a report like any other: the
		// page keeps it from the program while the session may still open in
		// Chat (withholdsMove), and the server does not guess it from bytes.
		{name: "an SGR move with no button held", steps: []step{{keys: "\x1b[<35;10;5M"}}, written: true},
		{name: "a legacy move with no button held", steps: []step{{keys: "\x1b[MC*%"}}, written: true},
		{name: "an SGR move's text typed key by key after an Escape", steps: []step{{keys: "\x1b"}, {keys: "["}, {keys: "<"}, {keys: "3"}, {keys: "5"}, {keys: ";"}, {keys: "1"}, {keys: ";"}, {keys: "1"}, {keys: "M"}}, written: true},
		{name: "a legacy move's text typed key by key after an Escape", steps: []step{{keys: "\x1b"}, {keys: "["}, {keys: "M"}, {keys: "C"}, {keys: "P"}, {keys: "]"}}, written: true},
		{name: "a key", steps: []step{{keys: "x"}}, written: true},
		{name: "a paste", steps: []step{{keys: "\x1b[200~fix it\x1b[201~"}}, written: true},
		{name: "an Enter alone", steps: []step{{keys: "\r"}}, written: true},
		{name: "a report then a key in one write", steps: []step{{keys: "\x1b[1;1Rx"}}, written: true},
		{name: "an Escape nothing follows", steps: []step{{keys: "\x1b"}}, unresolved: true},
		{name: "an Escape then a key", steps: []step{{keys: "\x1b"}, {keys: "a"}}, written: true},
		{name: "an Escape then an exempt digit", trust: true, steps: []step{{keys: "\x1b"}, {keys: "2"}}, written: true},
		{name: "an arrow split across two writes", steps: []step{{keys: "\x1b"}, {keys: "[A"}}, written: true},
		{name: "a refused prefix, then a report-looking rest", steps: []step{{keys: "\x1b[12;4", refused: true}, {keys: "0R"}}, written: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, p := openingSession(t, false, false)
			if c.trust {
				draw(t, s, p, memberTrustFrame)
				trustShown(t, s)
			}
			sub, _ := openController(t, s)
			for _, st := range c.steps {
				var err error
				switch {
				case st.refused:
					ctx, cancel := context.WithCancel(context.Background())
					cancel()
					if err = s.InputContext(ctx, sub, []byte(st.keys)); err == nil {
						t.Fatal("a write through an ended context was taken")
					}
					err = nil
				case st.question:
					err = s.AnswerInput(context.Background(), sub, s.Info().Attention.ID, []byte(st.keys))
				default:
					err = s.Input(sub, []byte(st.keys))
				}
				if err != nil {
					t.Fatalf("%q: %v", st.keys, err)
				}
				untilIdle(t, s)
			}
			if s.Written() != c.written || s.unresolved() != c.unresolved {
				t.Fatalf("written %v unresolved %v, want %v %v", s.Written(), s.unresolved(), c.written, c.unresolved)
			}
		})
	}
	// A submitted line and an extension's (an actor's line through Submit)
	// are a write, whatever their bytes.
	for name, sub := range map[string]Submission{
		"a submitted line":    {Text: "a line", ByName: "crew"},
		"an extension's line": {Text: "\x1b[1;1R", ByName: "an extension"},
	} {
		t.Run(name, func(t *testing.T) {
			s, p := openingSession(t, false, false)
			draw(t, s, p, claudePromptRow(""))
			if _, err := s.Submit(context.Background(), sub); err != nil && !errors.Is(err, ErrSubmitPending) {
				t.Fatal(err)
			}
			untilIdle(t, s)
			moveWaitFor(t, "the line written", s.Written)
		})
	}
}

// The one exemption, judged on present evidence: while the trust question
// is on the screen, one digit, one arrow, an Enter, and a reply naming it
// with exactly one of its choices' bytes leave the written fact unset;
// Down-Enter-123-Enter in one write, a digit and text, a key while no
// question is drawn set it. A raw digit or an Up key written after the
// prompt's output and before the question's withdrawal sets it: the
// question is no longer drawn, whatever the attention still says. A
// question drawn before it is asked exempts a single key already.
func TestOneKeyOrOneChoiceExempt(t *testing.T) {
	for _, keys := range []string{"1", "\x1b[B", "\x1b[A", "\r"} {
		t.Run("one key "+strings.ReplaceAll(keys, "\x1b", "ESC"), func(t *testing.T) {
			s, p := openingSession(t, false, false)
			draw(t, s, p, memberTrustFrame)
			trustShown(t, s)
			sub, _ := openController(t, s)
			if err := s.Input(sub, []byte(keys)); err != nil {
				t.Fatal(err)
			}
			untilIdle(t, s)
			if s.Written() || s.Exempted() != 1 {
				t.Fatalf("written %v, exempted %d", s.Written(), s.Exempted())
			}
		})
	}
	t.Run("a reply naming the question with one of its choices", func(t *testing.T) {
		s, p := openingSession(t, false, false)
		draw(t, s, p, memberTrustFrame)
		att := trustShown(t, s)
		sub, _ := openController(t, s)
		if err := s.AnswerInput(context.Background(), sub, att.ID, []byte(memberTrustAnswers[0].Input)); err != nil {
			t.Fatal(err)
		}
		untilIdle(t, s)
		if s.Written() || s.Exempted() != 1 {
			t.Fatalf("written %v, exempted %d", s.Written(), s.Exempted())
		}
	})
	t.Run("a single key on a question drawn and not yet asked", func(t *testing.T) {
		s, p := openingSession(t, false, false)
		_, _ = p.outW.Write([]byte("\x1b[2J\x1b[H" + memberTrustFrame))
		moveWaitFor(t, "the question on the screen", func() bool { return s.ReadPrompt().Question() })
		sub, _ := openController(t, s)
		if err := s.Input(sub, []byte("\x1b[B")); err != nil {
			t.Fatal(err)
		}
		untilIdle(t, s)
		if s.Written() {
			t.Fatal("a single key on the drawn question was taken for a write")
		}
	})
	for name, keys := range map[string]string{
		"Down-Enter-123-Enter":    "\x1b[B\r123\r",
		"a digit and text":        "1abc",
		"a paste on the question": "\x1b[200~1\x1b[201~",
	} {
		t.Run(name, func(t *testing.T) {
			s, p := openingSession(t, false, false)
			draw(t, s, p, memberTrustFrame)
			trustShown(t, s)
			sub, _ := openController(t, s)
			if err := s.Input(sub, []byte(keys)); err != nil && !errors.Is(err, ErrQuestion) {
				t.Fatal(err)
			}
			untilIdle(t, s)
			if !s.Written() {
				t.Fatal("not taken for a write")
			}
		})
	}
	t.Run("a key while no question is drawn", func(t *testing.T) {
		s, p := openingSession(t, false, false)
		draw(t, s, p, claudePromptRow(""))
		sub, _ := openController(t, s)
		if err := s.Input(sub, []byte("1")); err != nil {
			t.Fatal(err)
		}
		untilIdle(t, s)
		if !s.Written() {
			t.Fatal("a digit at the prompt was exempt")
		}
	})
	for _, keys := range []string{"2", "\x1b[A"} {
		t.Run("after the prompt's output, before the withdrawal: "+strings.ReplaceAll(keys, "\x1b", "ESC"), func(t *testing.T) {
			// The prompt is fed to the screen before the trust question's
			// attention is withdrawn (at the next quiet): a key written in
			// between is judged on the screen, which no longer draws it.
			s, p := openingSession(t, false, false)
			draw(t, s, p, memberTrustFrame)
			trustShown(t, s)
			sub, _ := openController(t, s)
			draw(t, s, p, claudePromptRow(""))
			if err := s.Input(sub, []byte(keys)); err != nil {
				t.Fatal(err)
			}
			untilIdle(t, s)
			if !s.Written() {
				t.Fatalf("a key at the prompt was exempt (attention %+v)", s.Info().Attention)
			}
		})
	}
	t.Run("a named choice after another question replaced its own", func(t *testing.T) {
		// The trust question asked, then the screen draws another screen
		// before the reply is written: the reply is refused (nothing
		// written) or a write, never exempt.
		s, p := openingSession(t, false, false)
		draw(t, s, p, memberTrustFrame)
		att := trustShown(t, s)
		sub, _ := openController(t, s)
		draw(t, s, p, toolsOneFrame)
		err := s.AnswerInput(context.Background(), sub, att.ID, []byte(memberTrustAnswers[0].Input))
		untilIdle(t, s)
		if err == nil && !s.Written() || s.Exempted() != 0 {
			t.Fatalf("the reply (%v): written %v, exempted %d", err, s.Written(), s.Exempted())
		}
	})
}

// A session that opens in Chat says so in its first welcome and to every
// later one, a reload's and a second window's, with its terminal shown
// once ShowOpening has said it; the way message says each change, and the
// opening's end; a session that does not open says neither.
func TestOpensReplayedInWelcome(t *testing.T) {
	welcome := func(t *testing.T, s *Local) map[string]any {
		t.Helper()
		_, sink := openController(t, s)
		m := waitControl(sink, func(m map[string]any) bool { return m["t"] == proto.CtlWelcome })
		if m == nil {
			t.Fatal("no welcome")
		}
		return m
	}
	s, _ := openingSession(t, true, false)
	if w := welcome(t, s); w["opens"] != true || w["opensShown"] != nil {
		t.Fatalf("the first welcome: opens %v shown %v", w["opens"], w["opensShown"])
	}
	_, sink := openController(t, s)
	s.ShowOpening()
	wayMsg(t, sink, "the terminal shown", func(w proto.Way) bool { return w.Opens && w.OpensShown })
	for _, who := range []string{"a reload", "a second window"} {
		if w := welcome(t, s); w["opens"] != true || w["opensShown"] != true {
			t.Fatalf("%s: opens %v shown %v", who, w["opens"], w["opensShown"])
		}
	}
	if !s.EndOpening() || s.EndOpening() {
		t.Fatal("the opening's end is not told once")
	}
	wayMsg(t, sink, "the opening over", func(w proto.Way) bool { return !w.Opens && !w.OpensShown && w.Way == WayTerminal })
	if w := welcome(t, s); w["opens"] != nil || w["opensShown"] != nil {
		t.Fatalf("after its end: opens %v shown %v", w["opens"], w["opensShown"])
	}
	plain, _ := openingSession(t, false, false)
	if w := welcome(t, plain); w["opens"] != nil {
		t.Fatalf("a session that does not open: %v", w["opens"])
	}
}

// The admission holds the session's lock and the screen's from the feed
// count's comparison to the commitment, in both legal orders: output fed
// after the reading and before the locks makes it look again, nothing
// stopped; output fed once the locks are taken waits until the session is
// committed as moving. Inside, both locks are held.
func TestAdmissionHoldsBothLocks(t *testing.T) {
	t.Run("fed before the locks", func(t *testing.T) {
		s, p := openingSession(t, true, false)
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		ts.cleanup(t)
		draw(t, s, p, claudePromptRow(""))
		r := s.ReadPrompt()
		if !r.Prompt() {
			t.Fatal("the prompt not read")
		}
		hook := func() {
			was := s.shot.Fed()
			_, _ = p.outW.Write([]byte("\r\n Do you trust the files in this folder?"))
			moveWaitFor(t, "the output fed", func() bool { return s.shot.Fed() != was })
		}
		s.beforeAdmit.Store(&hook)
		if err := s.OpenFresh(r, freshStarts(f, ts, nil)); !errors.Is(err, ErrNotAdmitted) {
			t.Fatalf("OpenFresh = %v, want not admitted", err)
		}
		if s.Moving() || s.Way() != WayTerminal || len(f.Calls()) != 0 {
			t.Fatalf("a move began: moving %v way %s calls %v", s.Moving(), s.Way(), f.Calls())
		}
	})
	t.Run("fed after the locks", func(t *testing.T) {
		s, p := openingSession(t, true, false)
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		ts.cleanup(t)
		gate := make(chan struct{})
		f.BeginGate = gate
		var once sync.Once
		open := func() { once.Do(func() { close(gate) }) }
		t.Cleanup(open)
		draw(t, s, p, claudePromptRow(""))
		r := s.ReadPrompt()
		movingAtFeed := make(chan bool, 1)
		var held [2]bool
		hook := func() {
			// Both locks held: neither can be taken here.
			taken := func(m interface {
				TryLock() bool
				Unlock()
			}) bool {
				if m.TryLock() {
					m.Unlock()
					return false
				}
				return true
			}
			held = [2]bool{taken(&s.mu), taken(&s.shot.mu)}
			go func() {
				s.shot.Feed([]byte("\r\n Do you trust the files in this folder?"))
				movingAtFeed <- s.Moving()
			}()
		}
		s.insideAdmit.Store(&hook)
		done := make(chan error, 1)
		go func() { done <- s.OpenFresh(r, freshStarts(f, ts, nil)) }()
		if !<-movingAtFeed {
			t.Fatal("the output was fed before the session was committed as moving")
		}
		if !held[0] || !held[1] {
			t.Fatalf("inside the admission: session's lock held %v, screen's %v", held[0], held[1])
		}
		open()
		if err := <-done; err != nil || s.Way() != WayProtocol {
			t.Fatalf("OpenFresh = %v, way %s", err, s.Way())
		}
	})
}

// The opening's end is one operation under the session's lock: a press of
// Terminal ends it and notes nothing; EndOpening after it finds it over;
// EndOpening first, a press of Terminal after it notes nothing either; a
// press of Chat while it lives notes nothing beside it.
func TestOpeningEndsOnce(t *testing.T) {
	t.Run("Terminal pressed first", func(t *testing.T) {
		s, _ := openingSession(t, true, false)
		_, sink := openController(t, s)
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		if st, err := s.SwapWay(WayTerminal, freshStarts(f, ts, nil)); err != nil || st.Noted != "" {
			t.Fatalf("Terminal: %+v %v", st, err)
		}
		wayMsg(t, sink, "the opening over", func(w proto.Way) bool { return !w.Opens && w.Way == WayTerminal })
		if s.EndOpening() {
			t.Fatal("EndOpening after a press of Terminal ended it again")
		}
		if to, _ := s.Noted(); to != "" {
			t.Fatalf("noted %q after a press of Terminal", to)
		}
	})
	t.Run("ended first", func(t *testing.T) {
		s, _ := openingSession(t, true, false)
		if !s.EndOpening() {
			t.Fatal("EndOpening did not end it")
		}
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		if st, err := s.SwapWay(WayTerminal, freshStarts(f, ts, nil)); err != nil || st.Noted != "" {
			t.Fatalf("Terminal: %+v %v", st, err)
		}
		if o, _ := s.Opening(); o {
			t.Fatal("the opening lives")
		}
	})
	t.Run("Chat pressed while it lives", func(t *testing.T) {
		s, p := openingSession(t, true, false)
		_, _ = p.outW.Write([]byte("\x1b[2J\x1b[H" + claudeBanner + "   Loading…"))
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		fresh := freshStarts(sessiontest.NewFakeProtocol(), ts, nil)
		st, err := s.SwapWay(WayProtocol, MoveStarts{Protocol: f.Start(), Terminal: ts.start, Fresh: &fresh})
		if err != nil || st.Noted != "" || st.Moving {
			t.Fatalf("Chat while it opens: %+v %v", st, err)
		}
		if o, _ := s.Opening(); !o {
			t.Fatal("the press ended the opening")
		}
	})
}

// A person's press of Chat before the agent's first reply: on an untouched
// prompt a fresh move, at once, with no notice in its fresh chat; recalled text (an Up
// key) on an empty box is a write, and the press is noted, never moved; a
// startup question refuses it; a launch that carried a first message is
// never moved fresh, its press noted.
func TestPressAdmission(t *testing.T) {
	press := func(t *testing.T, s *Local, f *sessiontest.FakeProtocol, ts *terminals) (MoveState, error) {
		t.Helper()
		fresh := freshStarts(f, ts, nil)
		return s.SwapWay(WayProtocol, MoveStarts{Protocol: sessiontest.NewFakeProtocol().Start(), Terminal: ts.start, Gone: GroupGone, Fresh: &fresh})
	}
	t.Run("an untouched prompt", func(t *testing.T) {
		s, p := openingSession(t, false, false)
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		ts.cleanup(t)
		was := s.Info().AgentSession.ID
		draw(t, s, p, claudePromptRow(`Try "fix lint errors"`))
		st, err := press(t, s, f, ts)
		if err != nil || !st.Moving {
			t.Fatalf("the press: %+v %v", st, err)
		}
		settled(t, s)
		as := s.Info().AgentSession
		if s.Way() != WayProtocol || f.StartedOn() != as.ID || as.ID == was || !uuidShape.MatchString(as.ID) {
			t.Fatalf("after the press: way %s, conversation %+v, chat on %q", s.Way(), as, f.StartedOn())
		}
		if !s.unusedNow() {
			t.Fatal("the fresh chat is not unused")
		}
		// A fresh chat says nothing in its transcript; the activity says the move.
		moveWaitFor(t, "the move's activity", func() bool { return slices.Contains(statusLines(s), MovedToChatWords) })
		if got := notices(t, s); len(got) != 0 {
			t.Fatalf("the fresh chat's notices: %q", got)
		}
	})
	t.Run("recalled text on an empty box", func(t *testing.T) {
		s, p := openingSession(t, false, false)
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		draw(t, s, p, claudePromptRow(""))
		sub, _ := openController(t, s)
		if err := s.Input(sub, []byte("\x1b[A")); err != nil {
			t.Fatal(err)
		}
		untilIdle(t, s)
		st, err := press(t, s, f, ts)
		if err != nil || st.Moving || st.Noted != WayProtocol || st.Why != AfterFirstReplyWords || len(f.Calls()) != 0 {
			t.Fatalf("the press: %+v %v, calls %v", st, err, f.Calls())
		}
	})
	t.Run("a startup question", func(t *testing.T) {
		s, p := openingSession(t, false, false)
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		draw(t, s, p, memberTrustFrame)
		trustShown(t, s)
		_, err := press(t, s, f, ts)
		var r *MoveRefusal
		if !errors.As(err, &r) || r.Words != NotAtPromptYetWords || len(f.Calls()) != 0 {
			t.Fatalf("the press: %v", err)
		}
	})
	t.Run("a launch that carried a first message", func(t *testing.T) {
		s, p := openingSession(t, false, true)
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		draw(t, s, p, claudePromptRow(""))
		st, err := press(t, s, f, ts)
		if err != nil || st.Moving || st.Noted != WayProtocol || len(f.Calls()) != 0 {
			t.Fatalf("the press: %+v %v, calls %v", st, err, f.Calls())
		}
	})
}

// A press and the opening's own move reach the admission together: in
// either order, exactly one move, one chat started.
func TestPressAndOpeningRace(t *testing.T) {
	for _, first := range []string{"the opening", "the press"} {
		t.Run(first+" first", func(t *testing.T) {
			s, p := openingSession(t, true, false)
			fo, fp, ts := sessiontest.NewFakeProtocol(), sessiontest.NewFakeProtocol(), &terminals{}
			ts.cleanup(t)
			draw(t, s, p, claudePromptRow(""))
			r := s.ReadPrompt()
			release := make(chan struct{})
			inside := make(chan struct{})
			var once sync.Once
			hook := func() {
				once.Do(func() {
					close(inside)
					<-release
				})
			}
			s.insideAdmit.Store(&hook)
			opened := make(chan error, 1)
			pressed := make(chan error, 1)
			doOpen := func() { opened <- s.OpenFresh(r, freshStarts(fo, ts, nil)) }
			doPress := func() {
				fresh := freshStarts(fp, ts, nil)
				_, err := s.SwapWay(WayProtocol, MoveStarts{Protocol: sessiontest.NewFakeProtocol().Start(), Terminal: ts.start, Fresh: &fresh})
				pressed <- err
			}
			if first == "the opening" {
				go doOpen()
				<-inside
				go doPress()
			} else {
				go doPress()
				<-inside
				go doOpen()
			}
			close(release)
			oerr, perr := <-opened, <-pressed
			settled(t, s)
			if n := len(fo.Calls()) + len(fp.Calls()); n == 0 || fo.StartedOn() != "" && fp.StartedOn() != "" {
				t.Fatalf("chats started: the opening's %q, the press's %q (open %v, press %v)", fo.StartedOn(), fp.StartedOn(), oerr, perr)
			}
			if s.Way() != WayProtocol {
				t.Fatalf("way %s (open %v, press %v)", s.Way(), oerr, perr)
			}
		})
	}
}

// Only a chat a fresh move began, unused, goes back to a fresh terminal: on
// a new conversation, by FreshTerminal, the chat's conversation left. A
// refused line leaves it unused; a line appended to its queue makes it used
// for good, withdrawn or not, and it goes back as any chat does; a chat
// entered by an ordinary move from a terminal that had turns is never
// unused, and goes back on its conversation.
func TestUnusedChatGoesBackFresh(t *testing.T) {
	opened := func(t *testing.T) (*Local, *sessiontest.FakeProtocol, *terminals, *terminals) {
		t.Helper()
		s, p := openingSession(t, true, false)
		f, ts, fresh := sessiontest.NewFakeProtocol(), &terminals{}, &terminals{}
		ts.cleanup(t)
		fresh.cleanup(t)
		draw(t, s, p, claudePromptRow(""))
		if err := s.OpenFresh(s.ReadPrompt(), freshStarts(f, ts, fresh)); err != nil {
			t.Fatalf("OpenFresh = %v", err)
		}
		if !s.unusedNow() {
			t.Fatal("not unused")
		}
		return s, f, ts, fresh
	}
	back := func(t *testing.T, s *Local, f *sessiontest.FakeProtocol, ts, fresh *terminals) {
		t.Helper()
		st, err := s.SwapWay(WayTerminal, freshStarts(f, ts, fresh))
		if err != nil || !st.Moving {
			t.Fatalf("Terminal: %+v %v", st, err)
		}
		settled(t, s)
	}
	t.Run("unused", func(t *testing.T) {
		s, f, ts, fresh := opened(t)
		chat := s.Info().AgentSession.ID
		back(t, s, f, ts, fresh)
		got := fresh.started()
		if s.Way() != WayTerminal || len(got) != 1 || got[0] == chat || len(ts.started()) != 0 || s.Info().AgentSession.ID != got[0] {
			t.Fatalf("way %s, fresh terminals %v (the chat's %q), resumed %v", s.Way(), got, chat, ts.started())
		}
	})
	t.Run("a refused line leaves it unused", func(t *testing.T) {
		s, _, _, _ := opened(t)
		if _, err := s.Submit(context.Background(), Submission{Text: "hi", ByName: "x", Expand: true}); !errors.Is(err, ErrNoExpand) {
			t.Fatalf("Submit = %v, want refused", err)
		}
		if !s.unusedNow() {
			t.Fatal("a refused line made it used")
		}
	})
	t.Run("an appended line, withdrawn", func(t *testing.T) {
		s, f, ts, fresh := opened(t)
		gate := make(chan struct{})
		f.BeforeSend = func(Message) { <-gate }
		if _, err := s.Submit(context.Background(), Submission{Text: "hi", ByName: "x"}); err != nil && !errors.Is(err, ErrSubmitPending) {
			t.Fatal(err)
		}
		if s.unusedNow() {
			t.Fatal("an appended line left it unused")
		}
		close(gate)
		chat := s.Info().AgentSession.ID
		// Its first message on its way: the press is noted, and the chat
		// never goes back fresh.
		st, err := s.SwapWay(WayTerminal, freshStarts(f, ts, fresh))
		if err == nil && st.Moving {
			settled(t, s)
		}
		if len(fresh.started()) != 0 || s.unusedNow() {
			t.Fatalf("a used chat went back fresh (%+v %v): %v", st, err, fresh.started())
		}
		if as := s.Info().AgentSession; s.Way() == WayTerminal && as.ID != chat {
			t.Fatalf("its conversation changed: %q, was %q", as.ID, chat)
		}
	})
	t.Run("an ordinary move's chat", func(t *testing.T) {
		p := newFakeProc()
		s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
			AgentSession: &AgentSession{ID: "conv-1", Resumable: true}}, p, quiet(Options{ScrollbackBytes: 4096}))
		t.Cleanup(func() { _ = s.Stop(context.Background()); p.exit() })
		s.SetAttention(AttentionDone, "a turn", SourceAPI)
		f, ts, fresh := sessiontest.NewFakeProtocol(), &terminals{}, &terminals{}
		ts.cleanup(t)
		fresh.cleanup(t)
		toChat(t, s, f, ts)
		if s.unusedNow() {
			t.Fatal("a chat on a conversation the terminal began is unused")
		}
		back(t, s, f, ts, fresh)
		if got := ts.started(); len(got) != 1 || got[0] != "conv-1" || len(fresh.started()) != 0 {
			t.Fatalf("the way back: resumed %v, fresh %v", got, fresh.started())
		}
	})
}

// A line sent for the agent to expand never reaches a terminal: accepted
// into the chat's queue and the session then gone back to its terminal, or
// the session back first and the line after, zero bytes of it are written.
func TestAnExpandLineNeverReachesATerminal(t *testing.T) {
	for _, order := range []string{"queued first", "back first"} {
		t.Run(order, func(t *testing.T) {
			p := newFakeProc()
			s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
				AgentSession: &AgentSession{ID: "conv-1", Resumable: true}}, p, quiet(Options{ScrollbackBytes: 4096}))
			t.Cleanup(func() { _ = s.Stop(context.Background()); p.exit() })
			s.SetAttention(AttentionDone, "a turn", SourceAPI)
			f, ts := sessiontest.NewFakeProtocol(), &terminals{}
			f.IsVerbatim = true
			ts.cleanup(t)
			toChat(t, s, f, ts)
			sub, _ := openController(t, s)
			sub.owner, sub.viewerSocket = true, true
			line := Submission{Text: "the pending line", By: sub, Expand: true}
			if order == "queued first" {
				gate := make(chan struct{})
				f.BeforeSend = func(Message) { <-gate }
				t.Cleanup(func() { close(gate) })
				_, err := s.Submit(context.Background(), line)
				if err != nil && !errors.Is(err, ErrSubmitPending) && !errors.Is(err, ErrNoExpand) {
					t.Fatal(err)
				}
				if _, err := s.SwapWay(WayTerminal, MoveStarts{Protocol: f.Start(), Terminal: ts.start, Gone: GroupGone}); err != nil && !errors.Is(err, ErrMoveRefused) {
					t.Fatal(err)
				}
			} else {
				st, err := s.SwapWay(WayTerminal, MoveStarts{Protocol: f.Start(), Terminal: ts.start, Gone: GroupGone})
				if err != nil || !st.Moving {
					t.Fatalf("Terminal: %+v %v", st, err)
				}
				settled(t, s)
				if _, err := s.Submit(context.Background(), line); !errors.Is(err, ErrNoExpand) && !errors.Is(err, ErrMoving) {
					t.Fatalf("Submit after the way back = %v", err)
				}
			}
			settled(t, s)
			ts.mu.Lock()
			procs := append([]*fakeProc(nil), ts.procs...)
			ts.mu.Unlock()
			for _, tp := range procs {
				for len(tp.input) > 0 {
					if b := <-tp.input; strings.Contains(string(b), "pending line") {
						t.Fatalf("the line reached the terminal: %q", b)
					}
				}
			}
		})
	}
}

// The trust question as the current program draws it, its choices not
// numbered, is no prompt: refused by its own pattern on the reading, also
// beside a box in the prompt's shape, and before any attention is raised.
func TestUnnumberedTrustQuestionIsNoPrompt(t *testing.T) {
	unnumbered := " Do you trust the files in this folder?\r\n\r\n Is this a project you created or one you trust?\r\n\r\n ❯ Yes, I trust this folder\r\n   No, exit\r\n\r\n Enter to confirm · Esc to exit"
	for name, screen := range map[string]string{
		"alone":              unnumbered,
		"above a prompt box": claudeBanner + unnumbered + "\r\n" + rule80 + "\r\n❯ \r\n" + rule80 + "\r\n  ? for shortcuts",
	} {
		t.Run(name, func(t *testing.T) {
			s, p := openingSession(t, true, false)
			_, _ = p.outW.Write([]byte("\x1b[2J\x1b[H" + screen))
			moveWaitFor(t, "the question on the screen", func() bool { return s.ReadPrompt().Question() })
			r := s.ReadPrompt()
			if r.Prompt() || !r.Question() {
				t.Fatalf("read: prompt %v question %v", r.Prompt(), r.Question())
			}
			f, ts := sessiontest.NewFakeProtocol(), &terminals{}
			if err := s.OpenFresh(r, freshStarts(f, ts, nil)); !errors.Is(err, ErrNotAdmitted) || len(f.Calls()) != 0 {
				t.Fatalf("OpenFresh = %v", err)
			}
		})
	}
}

// quietWatchers waits until each of s's screen watchers has looked at its
// last feed and its look's callback has returned: nothing of theirs takes a
// lock after it until output or a key comes.
func quietWatchers(t *testing.T, s *Local) {
	t.Helper()
	for _, w := range []*PatternWatcher{s.pattern, s.trust, s.asked, s.shot} {
		if w == nil {
			continue
		}
		moveWaitFor(t, "a watcher's look", func() bool {
			w.mu.Lock()
			done := w.checked == w.feeds
			w.mu.Unlock()
			return done
		})
		// The look's callback runs under fireMu: taken, it has returned.
		func() {
			w.fireMu.Lock()
			defer w.fireMu.Unlock()
			_ = w.quiet
		}()
	}
}

// writeCost is how many holds of the session's lock and readings of its
// screens one write of keys takes, s quiet before it.
func writeCost(t *testing.T, s *Local, sub *Subscription, keys string) (locks, reads uint64) {
	t.Helper()
	quietWatchers(t, s)
	screenReads := func() (n uint64) {
		for _, w := range []*PatternWatcher{s.pattern, s.trust, s.asked, s.shot} {
			if w != nil {
				n += w.Reads()
			}
		}
		return n
	}
	l0, r0 := s.mu.Locks(), screenReads()
	if err := s.Input(sub, []byte(keys)); err != nil {
		t.Fatal(err)
	}
	untilIdle(t, s)
	return s.mu.Locks() - l0, screenReads() - r0
}

// An ordinary terminal session's write takes no new lock and no new
// reading of a screen: one write of each kind, the session quiet before
// it, holds the session's lock and reads its screens as often as the
// writer did before the written fact (counted on that code, 87f692d09,
// with these same counters); a session that opens in Chat takes the one
// locked last check more.
func TestOrdinaryWriteAddsNoLockOrScreenRead(t *testing.T) {
	for _, c := range []struct {
		name         string
		keys         string
		trust        bool
		locks, reads uint64
	}{
		{"a key at the prompt", "x", false, 10, 3},
		{"an Enter at the prompt", "\r", false, 12, 3},
		{"a cursor position report", "\x1b[12;40R", false, 5, 1},
		{"a digit on the trust question", "1", true, 10, 8},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, opens := range []bool{false, true} {
				s, p := openingSession(t, opens, false)
				sub, _ := openController(t, s)
				if c.trust {
					draw(t, s, p, memberTrustFrame)
					trustShown(t, s)
				} else {
					draw(t, s, p, claudePromptRow(""))
				}
				locks, reads := writeCost(t, s, sub, c.keys)
				want := c.locks
				if opens {
					want++
				}
				if locks != want || reads != c.reads {
					t.Fatalf("opens %v: %d holds of the lock and %d readings, want %d and %d", opens, locks, reads, want, c.reads)
				}
			}
		})
	}
}

// A write and a person's fresh move never cross on an ordinary terminal
// (not opening in Chat), in either order: a write held inside the write
// gate as Chat is pressed is accounted before the press reads the fact,
// and the press is noted, not moved; a write held before the gate while
// the press is admitted is refused, nothing of it in the terminal the move
// stops. Never both a write in the terminal and a fresh conversation.
func TestAWriteAndAFreshPressNeverCross(t *testing.T) {
	hold := func(t *testing.T, seam *atomic.Pointer[func()]) (reached, release chan struct{}) {
		t.Helper()
		reached, release = make(chan struct{}), make(chan struct{})
		var once sync.Once
		hook := func() { once.Do(func() { close(reached); <-release }) }
		seam.Store(&hook)
		t.Cleanup(func() {
			select {
			case <-release:
			default:
				close(release)
			}
		})
		return reached, release
	}
	press := func(s *Local, f *sessiontest.FakeProtocol, ts *terminals) (MoveState, error) {
		fresh := freshStarts(f, ts, nil)
		return s.SwapWay(WayProtocol, MoveStarts{Protocol: sessiontest.NewFakeProtocol().Start(), Terminal: ts.start, Gone: GroupGone, Fresh: &fresh})
	}
	t.Run("the write registered first", func(t *testing.T) {
		s, p := openingSession(t, false, false)
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		ts.cleanup(t)
		draw(t, s, p, claudePromptRow(""))
		sub, _ := openController(t, s)
		reached, release := hold(t, &s.inWriteGate)
		typed := make(chan error, 1)
		go func() { typed <- s.Input(sub, []byte("x")) }()
		<-reached
		pressed := make(chan struct{})
		var st MoveState
		var err error
		go func() {
			defer close(pressed)
			st, err = press(s, f, ts)
		}()
		// The press has closed the gate and waits for the write inside it.
		moveWaitFor(t, "the gate closed", s.writeGate.closed.Load)
		close(release)
		<-pressed
		if err := <-typed; err != nil {
			t.Fatal(err)
		}
		if err != nil || st.Moving || st.Noted != WayProtocol || len(f.Calls()) != 0 || !s.Written() {
			t.Fatalf("the press: %+v %v, calls %v, written %v", st, err, f.Calls(), s.Written())
		}
	})
	t.Run("the gate closed first", func(t *testing.T) {
		s, p := openingSession(t, false, false)
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		ts.cleanup(t)
		draw(t, s, p, claudePromptRow(""))
		sub, _ := openController(t, s)
		reached, release := hold(t, &s.beforeWriteGate)
		typed := make(chan error, 1)
		go func() { typed <- s.Input(sub, []byte("x")) }()
		<-reached
		if st, err := press(s, f, ts); err != nil || !st.Moving {
			t.Fatalf("the press: %+v %v", st, err)
		}
		close(release)
		if err := <-typed; !errors.Is(err, ErrMoving) {
			t.Fatalf("the write: %v, want refused as moving", err)
		}
		settled(t, s)
		for len(p.input) > 0 {
			if b := <-p.input; strings.Contains(string(b), "x") {
				t.Fatalf("the write reached the terminal the move stopped: %q", b)
			}
		}
		if s.Way() != WayProtocol || s.Written() {
			t.Fatalf("way %s, written %v", s.Way(), s.Written())
		}
	})
}

// A press holds the session's lock while it waits for the writes inside the
// gate, so none of them takes that lock there: not keys typed, and neither the
// text nor the Enter of a line, which begins the agent's turn.
func TestAWriteInsideTheGateTakesNoLock(t *testing.T) {
	s, p := openingSession(t, false, false)
	draw(t, s, p, claudePromptRow(""))
	typist, _ := openController(t, s)
	at, inside := make(chan chan struct{}), make(chan struct{}, 4)
	wait := func() { goOn := make(chan struct{}); at <- goOn; <-goOn }
	in := func() { inside <- struct{}{} }
	s.beforeWriteGate.Store(&wait)
	s.inWriteGate.Store(&in)
	for _, c := range []struct {
		name   string
		writes int
		write  func() error
	}{
		{"keys typed", 1, func() error { return s.Input(typist, []byte("\r")) }},
		{"a line", 2, func() error { _, err := s.Submit(t.Context(), Submission{Text: "go on"}); return err }},
	} {
		done := make(chan error, 1)
		go func() { done <- c.write() }()
		for i := range c.writes {
			goOn := <-at
			s.mu.Lock()
			close(goOn)
			var stuck bool
			select {
			case <-inside:
			case <-time.After(5 * time.Second):
				stuck = true
			}
			s.mu.Unlock()
			if stuck {
				t.Fatalf("%s, write %d: inside the gate it waits for the session's lock", c.name, i+1)
			}
		}
		if err := returnsWithin(t, 5*time.Second, c.name, func() error { return <-done }); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
}

// The end of an opening and its note are one step: the note a launch as
// Chat makes is owed from the end, ended by the opening's look or by its
// fresh move's fall back, and a press of Terminal made before the note
// (its callback held) withdraws it: nothing is noted after. Without the
// press it is noted once.
func TestTheOpeningsNoteIsWithdrawnByTerminal(t *testing.T) {
	noChat := ProtocolStart(func(context.Context, string) (Child, Protocol, error) {
		return nil, nil, errors.New("the chat's child did not start")
	})
	ends := map[string]func(t *testing.T, s *Local, p *fakeProc, ts *terminals){
		"ended by its look": func(t *testing.T, s *Local, _ *fakeProc, _ *terminals) {
			if !s.EndOpening() {
				t.Fatal("the opening did not end")
			}
		},
		"ended by its fall back": func(t *testing.T, s *Local, p *fakeProc, ts *terminals) {
			draw(t, s, p, claudePromptRow(""))
			if err := s.OpenFresh(s.ReadPrompt(), MoveStarts{Protocol: noChat, Terminal: ts.start, Gone: GroupGone}); !errors.Is(err, ErrMoveFellBack) {
				t.Fatalf("OpenFresh = %v, want the fall back", err)
			}
		},
	}
	for name, end := range ends {
		for _, pressed := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, Terminal pressed %v", name, pressed), func(t *testing.T) {
				s, p := openingSession(t, true, false)
				f, ts := sessiontest.NewFakeProtocol(), &terminals{}
				ts.cleanup(t)
				end(t, s, p, ts)
				m := MoveStarts{Protocol: f.Start(), Terminal: ts.start, Gone: GroupGone}
				if pressed {
					if _, err := s.SwapWay(WayTerminal, m); err != nil {
						t.Fatal(err)
					}
				}
				// The note's callback, held until now.
				_, err := s.NoteOpeningEnd(m)
				to, _ := s.Noted()
				switch {
				case pressed && (!errors.Is(err, ErrOpeningNoteWithdrawn) || to != ""):
					t.Fatalf("after a press of Terminal: %v, noted %q", err, to)
				case !pressed && (err != nil || to != WayProtocol):
					t.Fatalf("with no press: %v, noted %q", err, to)
				}
				if _, err := s.NoteOpeningEnd(m); !errors.Is(err, ErrOpeningNoteWithdrawn) {
					t.Fatalf("a second note: %v", err)
				}
			})
		}
	}
}

// An unused chat whose fresh terminal did not start goes back to its chat
// started afresh, on a new conversation, and is unused still: the next
// press of Terminal takes the fresh way again. The unused conversation is
// never resumed.
func TestAnUnusedChatThatCouldNotGoBackIsStillUnused(t *testing.T) {
	s, p := openingSession(t, true, false)
	f, ts, fresh := sessiontest.NewFakeProtocol(), &terminals{}, &terminals{}
	ts.cleanup(t)
	fresh.cleanup(t)
	draw(t, s, p, claudePromptRow(""))
	if err := s.OpenFresh(s.ReadPrompt(), MoveStarts{Protocol: f.Start(), Terminal: ts.start, Gone: GroupGone}); err != nil {
		t.Fatalf("OpenFresh = %v", err)
	}
	unused := s.Info().AgentSession.ID
	var resumed []string
	var mu sync.Mutex
	resume := ProtocolStart(func(_ context.Context, conv string) (Child, Protocol, error) {
		mu.Lock()
		resumed = append(resumed, conv)
		mu.Unlock()
		return nil, nil, errors.New("a resume")
	})
	var tries atomic.Int32
	failOnce := func(ctx context.Context, conv string, cols, rows uint16) (Process, error) {
		if tries.Add(1) == 1 {
			return nil, errors.New("the terminal did not start")
		}
		return fresh.start(ctx, conv, cols, rows)
	}
	again := sessiontest.NewFakeProtocol()
	m := MoveStarts{Protocol: resume, Terminal: ts.start, FreshTerminal: failOnce, FreshProtocol: again.Start(), Gone: GroupGone}
	if st, err := s.SwapWay(WayTerminal, m); err != nil || !st.Moving {
		t.Fatalf("the first press: %+v %v", st, err)
	}
	settled(t, s)
	back := s.Info().AgentSession.ID
	if s.Way() != WayProtocol || s.Info().Status.Ended() || again.StartedOn() != back || back == unused || !s.unusedNow() {
		t.Fatalf("after the failed fresh terminal: way %s, ended %v, chat afresh on %q (the session's %q, the unused %q), unused %v",
			s.Way(), s.Info().Status.Ended(), again.StartedOn(), back, unused, s.unusedNow())
	}
	if st, err := s.SwapWay(WayTerminal, m); err != nil || !st.Moving {
		t.Fatalf("the second press: %+v %v", st, err)
	}
	settled(t, s)
	got := fresh.started()
	if s.Way() != WayTerminal || len(got) != 1 || got[0] == unused || got[0] == back || len(ts.started()) != 0 {
		t.Fatalf("the second press: way %s, fresh terminals %v, resumed terminals %v", s.Way(), got, ts.started())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(resumed) != 0 {
		t.Fatalf("a chat resumed: %v", resumed)
	}
}
