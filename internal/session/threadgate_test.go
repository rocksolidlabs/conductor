package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// The gate of a Codex terminal's move to Chat (threadgate.go), against fake
// processes: the terminal writes its window title as Codex 0.172.0 does with
// tui.terminal_title=["activity","run-state","thread-id"].

// otherProgram is a window title another program wrote (an editor the
// agent opened in the terminal).
const otherProgram = "\x1b]0;notes.txt - vim\x07"

// gatedMovable is a Codex terminal session whose first turn has ended, on
// the conversation convA, its launch having asked for the id in its title:
// at rest, and no title read yet.
func gatedMovable(t *testing.T) (*Local, *fakeProc) {
	t.Helper()
	p := newFakeProc()
	s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
		AgentSession: &AgentSession{ID: convA, Resumable: true}}, p, codexTerminal(true))
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	s.SetAttention(AttentionDone, "a turn of its own", SourceAPI)
	return s, p
}

// gateStarts are a move's starts with a fake chat and fake terminals.
func gateStarts(t *testing.T) (MoveStarts, *sessiontest.FakeProtocol, *terminals) {
	t.Helper()
	f := sessiontest.NewFakeProtocol()
	ts := &terminals{}
	ts.cleanup(t)
	return MoveStarts{Protocol: f.Start(), Terminal: ts.start, Gone: GroupGone}, f, ts
}

// refusedWith fails unless err is a refusal in words.
func refusedWith(t *testing.T, err error, words string) {
	t.Helper()
	var r *MoveRefusal
	if !errors.As(err, &r) || r.Words != words {
		t.Fatalf("the press: %v, want the refusal %q", err, words)
	}
}

// untouched fails unless the terminal's process runs, in its terminal, and
// no chat and no other terminal was started.
func untouched(t *testing.T, s *Local, p *fakeProc, f *sessiontest.FakeProtocol, ts *terminals) {
	t.Helper()
	select {
	case <-p.done:
		t.Fatal("the terminal's process was stopped")
	default:
	}
	if s.Way() != WayTerminal || s.Moving() || f.StartedOn() != "" || len(ts.started()) != 0 {
		t.Fatalf("way %q, moving %v, a chat on %q, terminals %q", s.Way(), s.Moving(), f.StartedOn(), ts.started())
	}
}

// gateWait waits for ch to close; the bound only bounds a hang.
func gateWait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(30 * time.Second):
		t.Fatalf("waited for %s", what)
	}
}

// prefix is the part of an id the session last read from a title ("" for
// none).
func prefix(s *Local) string { return partOf(s.threadPrefix.Load()) }

// 1: title A, kept A: the move is the base's. A new conversation B begun in
// the terminal (its title B), with and without B's report (larger: the kept
// id stays A): a press is refused in the gate's sentence and a noted move
// waits with it, nothing stopped; back on A, the noted move is made, and a
// press is the base's.
func TestACodexTerminalMovesOnlyWhileItsTitleNamesTheKeptConversation(t *testing.T) {
	t.Run("on the kept conversation", func(t *testing.T) {
		s, p := gatedMovable(t)
		m, f, _ := gateStarts(t)
		out(p, threadTitle(convA))
		if st, err := s.SwapWay(WayProtocol, m); err != nil || !st.Moving {
			t.Fatalf("SwapWay = %+v, %v", st, err)
		}
		settled(t, s)
		if s.Way() != WayProtocol || f.StartedOn() != convA {
			t.Fatalf("way %q, chat on %q", s.Way(), f.StartedOn())
		}
	})
	for _, reported := range []bool{false, true} {
		t.Run(map[bool]string{false: "a new conversation, no reply", true: "a new conversation, its reply"}[reported], func(t *testing.T) {
			s, p := gatedMovable(t)
			m, f, ts := gateStarts(t)
			out(p, threadTitle(convA))
			// Pressed during a turn on A: noted, as the base notes it.
			s.SetAttention(AttentionWorking, "", SourceAPI)
			if st, err := s.SwapWay(WayProtocol, m); err != nil || st.Noted != WayProtocol || st.Why != MovesToChatWords {
				t.Fatalf("the press during the turn: %+v %v", st, err)
			}
			out(p, threadTitle(convH))
			if reported {
				s.ReportAgentSession(convH, PolicyLowest, true)
			}
			if as := s.Info().AgentSession; as.ID != convA {
				t.Fatalf("kept %q", as.ID)
			}
			s.SetAttention(AttentionDone, "B's turn", SourceAPI)
			if to, why := s.Noted(); to != WayProtocol || why != OtherConversationWords {
				t.Fatalf("noted %q %q, want the gate's words", to, why)
			}
			untouched(t, s, p, f, ts)
			// The press of Chat now: taken back by the press of the way it
			// runs, then refused in the gate's words.
			if _, err := s.SwapWay(WayTerminal, m); err != nil {
				t.Fatal(err)
			}
			_, err := s.SwapWay(WayProtocol, m)
			refusedWith(t, err, OtherConversationWords)
			untouched(t, s, p, f, ts)
			// Noted again on A, with the title back on A it is made.
			out(p, threadTitle(convA))
			s.SetAttention(AttentionWorking, "", SourceAPI)
			if _, err := s.SwapWay(WayProtocol, m); err != nil {
				t.Fatal(err)
			}
			out(p, threadTitle(convH))
			s.SetAttention(AttentionDone, "B's turn", SourceAPI)
			if _, why := s.Noted(); why != OtherConversationWords {
				t.Fatalf("noted with %q", why)
			}
			out(p, threadTitle(convA))
			settled(t, s)
			moveWaitFor(t, "the noted move made", func() bool { return s.Way() == WayProtocol })
			if f.StartedOn() != convA {
				t.Fatalf("the chat started on %q", f.StartedOn())
			}
		})
	}
}

// 3: the gate's second look. The title changes between the move's begin
// and the terminal's stop (written at the seam before the look): the move
// is refused, the terminal's process untouched, and the way message says
// why.
func TestTheGateLooksAgainBeforeTheTerminalStops(t *testing.T) {
	for _, title := range []string{threadTitle(convH), otherProgram} {
		s, p := gatedMovable(t)
		m, f, ts := gateStarts(t)
		out(p, threadTitle(convA))
		sink := newChanSink(false)
		if _, err := s.Attach("", RoleView, "", 80, 24, sink); err != nil {
			t.Fatal(err)
		}
		hook := func() { out(p, title) }
		s.beforeGateLook.Store(&hook)
		if st, err := s.SwapWay(WayProtocol, m); err != nil || !st.Moving {
			t.Fatalf("SwapWay = %+v, %v", st, err)
		}
		settled(t, s)
		untouched(t, s, p, f, ts)
		words := OtherConversationWords
		if title == otherProgram {
			words = CannotTellWords
		}
		wayMsg(t, sink, "the move's end", func(w proto.Way) bool { return !w.Moving && w.Way == WayTerminal && w.Why == words })
		if to, _ := s.Noted(); to != "" {
			t.Fatalf("a pressed move refused left a note to %q", to)
		}
	}
}

// 4: the order. A chunk that changes the title is judged by the gate as
// soon as any viewer may have it: a press while that chunk is held between
// its send to the viewers and the rest of what the pump does with it is
// judged by the new title.
func TestTheGateJudgesByTheTitleAViewerWasSent(t *testing.T) {
	s, p := gatedMovable(t)
	m, f, ts := gateStarts(t)
	out(p, threadTitle(convA))
	held, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	hook := func(chunk []byte) {
		if bytes.Contains(chunk, []byte(convH[:threadPartLen])) {
			close(held)
			<-release
		}
	}
	s.afterBroadcast.Store(&hook)
	go p.outW.Write([]byte(threadTitle(convH)))
	gateWait(t, held, "the chunk held after its send")
	_, err := s.SwapWay(WayProtocol, m)
	refusedWith(t, err, OtherConversationWords)
	once.Do(func() { close(release) })
	flushed(p)
	untouched(t, s, p, f, ts)
}

// 5: the reader. The id's part is the title's last part after " | ", 29
// characters in a UUID's shape and "...": taken off before the working
// state's match, which reads what it reads without it; anything else is
// no part.
func TestTheTitleReaderTakesTheIDsPartOff(t *testing.T) {
	part := convA[:threadPartLen]
	for _, c := range []struct {
		title, rest, part string
	}{
		{"⠋ Working | " + part + "...", "⠋ Working", part},
		{"Working | " + part + "...", "Working", part},
		{"● ⠋ Working | " + part + "...", "● ⠋ Working", part},
		{"[ ! ] Action Required | " + part + "...", "[ ! ] Action Required", part},
		{"Ready | " + part + "...", "Ready", part},
		{"Ready | " + strings.ToUpper(part) + "...", "Ready", strings.ToUpper(part)},
		{" | " + part + "...", "", part},
		// Any version: the part's shape alone.
		{"Ready | 550e8400-e29b-41d4-a716-44665...", "Ready", "550e8400-e29b-41d4-a716-44665"},
		{part + "...", part + "...", ""},
		{"Ready | " + part + "... | shop-api", "Ready | " + part + "... | shop-api", ""},
		{"Ready | " + part[:28] + "...", "Ready | " + part[:28] + "...", ""},
		{"Ready | " + convA + "...", "Ready | " + convA + "...", ""},
		{"Ready | " + part, "Ready | " + part, ""},
		{"Ready | " + part + "..", "Ready | " + part + "..", ""},
		{"Ready | " + strings.Replace(part, "-", "x", 1) + "...", "Ready | " + strings.Replace(part, "-", "x", 1) + "...", ""},
		{"Ready | " + strings.Replace(part, "0", "g", 1) + "...", "Ready | " + strings.Replace(part, "0", "g", 1) + "...", ""},
		{"notes.txt - vim", "notes.txt - vim", ""},
		{"", "", ""},
	} {
		rest, got, ok := splitThreadTitle(c.title)
		if rest != c.rest || got != c.part || ok != (c.part != "") {
			t.Errorf("%q: %q %q %v, want %q %q", c.title, rest, got, ok, c.rest, c.part)
		}
	}
}

// 5: in a session. Every working title reads its working state as it does
// without the id's part; the part is read after the program has reported
// its status too (the working state's early return reads nothing more);
// a title without it, another program's and one cut at the capture's bound
// leave no part.
func TestATerminalReadsTheIDsPartFromEveryTitle(t *testing.T) {
	t.Run("the working state", func(t *testing.T) {
		s, p := newLocalWith(t, titled(0, codexTerminal(true)))
		out(p, threadTitle(convA))
		if a := s.Info().Attention; a.State != AttentionNone || prefix(s) != convA[:threadPartLen] {
			t.Fatalf("at rest: %+v, part %q", a, prefix(s))
		}
		out(p, "\x1b]0;"+codexFrames[0]+" Working | "+convA[:threadPartLen]+"...\x07")
		if a := s.Info().Attention; !titleWorks(a) {
			t.Fatalf("a working title with the id's part reads %+v", a)
		}
	})
	t.Run("after the program's status", func(t *testing.T) {
		s, p := newLocalWith(t, titled(0, codexTerminal(true)))
		out(p, codexStatus(StatusIdle, ""), threadTitle(convA))
		if prefix(s) != convA[:threadPartLen] {
			t.Fatalf("part %q after the status", prefix(s))
		}
		out(p, codexStatus(StatusWorking, ""), "\x1b]0;"+codexFrames[1]+" Working | "+convH[:threadPartLen]+"...\x07")
		if prefix(s) != convH[:threadPartLen] {
			t.Fatalf("part %q after the status", prefix(s))
		}
	})
	for name, title := range map[string]string{
		"without the part":   "\x1b]0;Ready\x07",
		"another program":    otherProgram,
		"cut at the capture": "\x1b]0;" + strings.Repeat("x", maxOSCCapture) + " | " + convA[:threadPartLen] + "...\x07",
		"an item after it":   "\x1b]0;Ready | " + convA[:threadPartLen] + "... | shop-api\x07",
	} {
		t.Run(name, func(t *testing.T) {
			s, p := newLocalWith(t, titled(0, codexTerminal(true)))
			out(p, threadTitle(convA))
			out(p, title)
			if prefix(s) != "" {
				t.Fatalf("part %q", prefix(s))
			}
		})
	}
	t.Run("a launch that did not ask for it", func(t *testing.T) {
		o := codexTerminal(true)
		o.ThreadTitle = false
		s, p := newLocalWith(t, titled(0, o))
		out(p, threadTitle(convA))
		if prefix(s) != "" {
			t.Fatalf("part %q", prefix(s))
		}
	})
}

// 6: a noted move waits while the title names no conversation and is made
// once it names the kept one: a launch as a chat whose first reply is
// reported before its title is read.
func TestALaunchAsAChatIsMadeWhenItsTitleArrives(t *testing.T) {
	p := newFakeProc()
	s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24}, p, codexTerminal(true))
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	m, f, ts := gateStarts(t)
	if st, err := s.NoteWay(WayProtocol, m); err != nil || st.Why != AfterFirstReplyWords {
		t.Fatalf("the note: %+v %v", st, err)
	}
	s.ReportAgentSession(convA, PolicyLowest, true)
	s.SetAttention(AttentionDone, "the first reply", SourceAPI)
	if to, why := s.Noted(); to != WayProtocol || why != CannotTellWords {
		t.Fatalf("noted %q %q", to, why)
	}
	untouched(t, s, p, f, ts)
	out(p, threadTitle(convA))
	moveWaitFor(t, "the noted move made", func() bool { return s.Way() == WayProtocol })
	settled(t, s)
	if f.StartedOn() != convA {
		t.Fatalf("the chat started on %q", f.StartedOn())
	}
}

// 6: a noted move refused at its second look keeps its note, and is made
// once the title names the kept conversation again: when it does after the
// refused move has unwound, and when it does while that move unwinds (the
// title read at the seam after the refusal, before the unwinding).
func TestANotedMoveRefusedBeforeTheStopKeepsItsNote(t *testing.T) {
	for _, during := range []bool{false, true} {
		t.Run(map[bool]string{false: "the title back after the unwinding", true: "the title back during the unwinding"}[during], func(t *testing.T) {
			s, p := gatedMovable(t)
			m, f, _ := gateStarts(t)
			out(p, threadTitle(convA))
			s.SetAttention(AttentionWorking, "", SourceAPI)
			if st, err := s.SwapWay(WayProtocol, m); err != nil || st.Noted != WayProtocol {
				t.Fatalf("the press during the turn: %+v %v", st, err)
			}
			var looks atomic.Int32
			look := func() {
				if looks.Add(1) == 1 {
					out(p, otherProgram)
				}
			}
			s.beforeGateLook.Store(&look)
			refused := make(chan struct{})
			after := func() {
				if during {
					out(p, threadTitle(convA))
					if s.hasNoted.Load() && prefix(s) == convA[:threadPartLen] && !s.Moving() {
						t.Error("the move had unwound at the seam")
					}
				}
				close(refused)
			}
			s.afterGateRefused.Store(&after)
			s.SetAttention(AttentionDone, "the turn's end", SourceAPI)
			gateWait(t, refused, "the gate's refusal before the stop")
			s.afterGateRefused.Store(nil)
			if !during {
				settled(t, s)
				if to, why := s.Noted(); to != WayProtocol || why != CannotTellWords {
					t.Fatalf("after the refusal: noted %q %q", to, why)
				}
				select {
				case <-p.done:
					t.Fatal("the terminal's process was stopped")
				default:
				}
				out(p, threadTitle(convA))
			}
			moveWaitFor(t, "the noted move made", func() bool { return s.Way() == WayProtocol })
			settled(t, s)
			if f.StartedOn() != convA || looks.Load() != 2 {
				t.Fatalf("the chat started on %q after %d looks", f.StartedOn(), looks.Load())
			}
		})
	}
}

// 7: a terminal's process that ends, or starts, names no conversation: the
// part goes with the terminal a move stops, a move back's terminal has none
// until its own title is read (and a second move then waits for it), and
// an ended session keeps none.
func TestATerminalsEndAndStartEmptyTheTitlesPart(t *testing.T) {
	s, p := gatedMovable(t)
	m, f, ts := gateStarts(t)
	out(p, threadTitle(convA))
	toChat(t, s, f, ts)
	if prefix(s) != "" {
		t.Fatalf("part %q with the terminal stopped", prefix(s))
	}
	s.mu.Lock()
	// A title read late would come from nowhere now; the terminal started
	// by the move back empties it again.
	part := convH[:threadPartLen]
	s.threadPrefix.Store(&part)
	s.mu.Unlock()
	if _, err := s.SwapWay(WayTerminal, m); err != nil {
		t.Fatal(err)
	}
	settled(t, s)
	if s.Way() != WayTerminal || prefix(s) != "" {
		t.Fatalf("way %q, part %q after the move back", s.Way(), prefix(s))
	}
	_, err := s.SwapWay(WayProtocol, m)
	refusedWith(t, err, CannotTellWords)
	back := ts.procs[len(ts.procs)-1]
	if _, err := back.outW.Write([]byte(threadTitle(convA))); err != nil {
		t.Fatal(err)
	}
	flushed(back)
	if prefix(s) != convA[:threadPartLen] {
		t.Fatalf("part %q", prefix(s))
	}
	back.exit()
	moveWaitFor(t, "the session's end", func() bool { return s.Info().Status.Ended() })
	if prefix(s) != "" {
		t.Fatalf("part %q on an ended session", prefix(s))
	}
}

// 8: the words. Each state says its own sentence at a press and as a noted
// move's why: another conversation, none named, and (no reply yet) the
// words the session has without the gate.
func TestTheGatesWordsAreItsStates(t *testing.T) {
	for _, c := range []struct {
		name        string
		title       string
		firstReply  bool
		press, note string
	}{
		{"another conversation", threadTitle(convH), true, OtherConversationWords, OtherConversationWords},
		{"none named", otherProgram, true, CannotTellWords, CannotTellWords},
		// Before the first reply a press is noted as the launch's note is.
		{"no reply yet", threadTitle(convH), false, AfterFirstReplyWords, AfterFirstReplyWords},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newFakeProc()
			s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
				AgentSession: &AgentSession{ID: convA, Resumable: true}}, p, codexTerminal(true))
			t.Cleanup(func() {
				_ = s.Stop(context.Background())
				p.exit()
			})
			if c.firstReply {
				s.SetAttention(AttentionDone, "a turn of its own", SourceAPI)
			}
			m, f, ts := gateStarts(t)
			out(p, c.title)
			st, err := s.SwapWay(WayProtocol, m)
			if c.firstReply {
				refusedWith(t, err, c.press)
			} else if err != nil || st.Noted != WayProtocol || st.Why != c.press {
				t.Fatalf("the press: %+v %v, want noted: %q", st, err, c.press)
			}
			sink := newChanSink(false)
			if _, err := s.Attach("", RoleView, "", 80, 24, sink); err != nil {
				t.Fatal(err)
			}
			if st, err := s.NoteWay(WayProtocol, m); err != nil || st.Why != c.note {
				t.Fatalf("the note: %+v %v, want %q", st, err, c.note)
			}
			wayMsg(t, sink, "the noted move's way message", func(w proto.Way) bool { return w.Noted == WayProtocol && w.Why == c.note })
			untouched(t, s, p, f, ts)
		})
	}
}

// withThreadPart is the test that runs the working title's tests again
// with the id's part appended to every window title their terminal writes
// (newLocalWith: a run under it is a Codex terminal whose launch asked for
// the part, its fake process appending it as Codex 0.172.0 writes it).
const withThreadPart = "TestTheWorkingTitleReadsAsBeforeWithTheIDsPart"

// titleTail appends " | <part>..." to every window title (OSC 0 and 2) a
// fake process's output holds, across reads, as Codex 0.172.0 writes its
// title with the thread's id last; rewrote counts the titles it appended
// to. A read that outgrows the reader's buffer hands the rest to the next.
type titleTail struct {
	suffix  string
	state   int
	num     []byte
	pending []byte
	rewrote atomic.Int32
}

const (
	tailText = iota
	tailEsc
	tailNum
	tailTitle
	tailTitleEsc
	tailOther
	tailOtherEsc
)

func (r *titleTail) read(src io.Reader, b []byte) (int, error) {
	if len(r.pending) == 0 {
		tmp := make([]byte, len(b))
		n, err := src.Read(tmp)
		if n == 0 {
			return 0, err
		}
		r.pending = r.rewrite(tmp[:n])
	}
	n := copy(b, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

func (r *titleTail) rewrite(in []byte) []byte {
	out := make([]byte, 0, len(in)+64)
	for _, c := range in {
		out = r.step(out, c)
	}
	return out
}

func (r *titleTail) step(out []byte, c byte) []byte {
	switch r.state {
	case tailText:
		if c == 0x1b {
			r.state = tailEsc
		}
	case tailEsc:
		switch c {
		case ']':
			r.state, r.num = tailNum, r.num[:0]
		case 0x1b:
		default:
			r.state = tailText
		}
	case tailNum:
		switch {
		case c >= '0' && c <= '9':
			r.num = append(r.num, c)
		case c == ';' && (string(r.num) == "0" || string(r.num) == "2"):
			r.state = tailTitle
		case c == 0x07:
			r.state = tailText
		case c == 0x1b:
			r.state = tailOtherEsc
		default:
			r.state = tailOther
		}
	case tailTitle:
		switch c {
		case 0x07:
			r.rewrote.Add(1)
			r.state = tailText
			return append(append(out, r.suffix...), c)
		case 0x1b:
			// Held until the next byte says whether it ends the title.
			r.state = tailTitleEsc
			return out
		}
	case tailTitleEsc:
		if c == '\\' {
			r.rewrote.Add(1)
			r.state = tailText
			return append(append(append(out, r.suffix...), 0x1b), c)
		}
		out = append(out, 0x1b)
		r.state = tailEsc
		return r.step(out, c)
	case tailOther:
		switch c {
		case 0x07:
			r.state = tailText
		case 0x1b:
			r.state = tailOtherEsc
		}
	case tailOtherEsc:
		if c == '\\' {
			r.state = tailText
			break
		}
		r.state = tailEsc
		return r.step(append(out, 0x1b), c)
	}
	return append(out, c)
}

// tails are the title tails of the runs under withThreadPart, by test.
var tails sync.Map

// threadPartRun makes opts and p, for a test run under withThreadPart, a
// Codex terminal whose launch asked for the id's part and whose program
// appends it to every title.
func threadPartRun(t *testing.T, opts *Options, p *fakeProc) {
	if !strings.HasPrefix(t.Name(), withThreadPart+"/") {
		return
	}
	opts.ThreadGate, opts.ThreadTitle = true, true
	p.tail = &titleTail{suffix: " | " + convA[:threadPartLen] + "..."}
	tails.Store(t.Name(), p.tail)
}

// Every test of the working title, run again with the id's part appended to
// each title its terminal writes, on a terminal whose launch asked for it:
// the working state reads what it reads without the part (workingPart).
// Two are not run so: TestAStatusSpendsNoTokenWhenTheBucketIsEmpty writes
// no title, and TestATitleOfTheEndedTurnArmsNothingForTheNext picks its
// chunk by a whole title's exact bytes, which the part changes; its run
// with the part is TestATitleOfTheEndedTurnArmsNothingForTheNextWithTheIDsPart.
func TestTheWorkingTitleReadsAsBeforeWithTheIDsPart(t *testing.T) {
	for name, test := range map[string]func(*testing.T){
		"TestATitleThatSaysCodexWorksShowsWorkingOnce":                      TestATitleThatSaysCodexWorksShowsWorkingOnce,
		"TestATitleIsNotWeighedWithoutAWorkingTitle":                        TestATitleIsNotWeighedWithoutAWorkingTitle,
		"TestAWaitRaisedWhileCodexWorksGivesWay":                            TestAWaitRaisedWhileCodexWorksGivesWay,
		"TestAFrameWithinTheSettleChangesNothing":                           TestAFrameWithinTheSettleChangesNothing,
		"TestTheReproductionsOf186EndWorking":                               TestTheReproductionsOf186EndWorking,
		"TestAnApprovalsBellStandsUntilItsDialogIsAsked":                    TestAnApprovalsBellStandsUntilItsDialogIsAsked,
		"TestATitleLeavesAQuestionOnTheScreen":                              TestATitleLeavesAQuestionOnTheScreen,
		"TestATitleNeverShowsOverAHeldTurn":                                 TestATitleNeverShowsOverAHeldTurn,
		"TestATitleDoesNotUndoItsTurnsDone":                                 TestATitleDoesNotUndoItsTurnsDone,
		"TestATitleReadInTheEndedTurnIsItsOwn":                              TestATitleReadInTheEndedTurnIsItsOwn,
		"TestATitleLeavesNothingOnAnEndedSession":                           TestATitleLeavesNothingOnAnEndedSession,
		"TestTheSettleTimerActsOnlyOnItsWait":                               TestTheSettleTimerActsOnlyOnItsWait,
		"TestOneWorkingTitleAfterAWaitSettlesIt":                            TestOneWorkingTitleAfterAWaitSettlesIt,
		"TestActionRequiredHoldsAWaitUntilTheTitleSaysWorking":              TestActionRequiredHoldsAWaitUntilTheTitleSaysWorking,
		"TestATitleSpendsNoTokenWhenTheBucketIsEmpty":                       TestATitleSpendsNoTokenWhenTheBucketIsEmpty,
		"TestATitleReadAsTheSettleFiresCounts":                              TestATitleReadAsTheSettleFiresCounts,
		"TestTheLastTitleIsItsTurns":                                        TestTheLastTitleIsItsTurns,
		"TestTheSameApprovalInALaterTurnAsTheStubPlaysItIsAskedFresh":       TestTheSameApprovalInALaterTurnAsTheStubPlaysItIsAskedFresh,
		"TestAWorkingStatusSettlesAWaitUnderAnActionRequiredTitle":          TestAWorkingStatusSettlesAWaitUnderAnActionRequiredTitle,
		"TestABlockedStatusKeepsAWaitUntilWorking":                          TestABlockedStatusKeepsAWaitUntilWorking,
		"TestTheTitleIsNotWeighedOnceAStatusHasBeenRead":                    TestTheTitleIsNotWeighedOnceAStatusHasBeenRead,
		"TestAKindlessBlockedStatusRaisesNothingAndKeepsAWait":              TestAKindlessBlockedStatusRaisesNothingAndKeepsAWait,
		"TestABlockedStatusRaisesAWaitWithItsKindsWords":                    TestABlockedStatusRaisesAWaitWithItsKindsWords,
		"TestAStatusAndABellInOneReadMakeOneWaitWithTheStatusesWords":       TestAStatusAndABellInOneReadMakeOneWaitWithTheStatusesWords,
		"TestAStatusOutlivesTheTurn":                                        TestAStatusOutlivesTheTurn,
		"TestAStatusWithdrawsTheWaitItRaised":                               TestAStatusWithdrawsTheWaitItRaised,
		"TestAStatusNotUnderstoodIsReadConservatively":                      TestAStatusNotUnderstoodIsReadConservatively,
		"TestStatusesLeaveAQuestionHeldOnTheScreen":                         TestStatusesLeaveAQuestionHeldOnTheScreen,
		"TestAWorkingStatusReadUnderADialogShowsOnceTheDialogIsAnswered":    TestAWorkingStatusReadUnderADialogShowsOnceTheDialogIsAnswered,
		"TestABlockedStatusKeptOutByAHeldQuestionShowsOnceThatQuestionGoes": TestABlockedStatusKeptOutByAHeldQuestionShowsOnceThatQuestionGoes,
		"TestAnErrorStatusRaisesAWaitThatIdleLeaves":                        TestAnErrorStatusRaisesAWaitThatIdleLeaves,
		"TestWorkingAfterAnErrorWithdrawsItsWaitAndTheNextErrorIsToldAgain": TestWorkingAfterAnErrorWithdrawsItsWaitAndTheNextErrorIsToldAgain,
		"TestAnErrorStatusLeavesWhatHasWordsOfItsOwn":                       TestAnErrorStatusLeavesWhatHasWordsOfItsOwn,
		"TestAnErrorAndABlockedStatusTakeEachOthersPlace":                   TestAnErrorAndABlockedStatusTakeEachOthersPlace,
		"TestADoneAndTheEndWithdrawTheErrorsWait":                           TestADoneAndTheEndWithdrawTheErrorsWait,
		"TestAnErrorReadUnderADialogShowsOnceTheDialogIsAnswered":           TestAnErrorReadUnderADialogShowsOnceTheDialogIsAnswered,
	} {
		t.Run(name, test)
		n := int32(0)
		tails.Range(func(k, v any) bool {
			if strings.HasPrefix(k.(string), withThreadPart+"/"+name+"/") || k.(string) == withThreadPart+"/"+name {
				n += v.(*titleTail).rewrote.Load()
			}
			return true
		})
		if n == 0 && name != "TestATitleIsNotWeighedWithoutAWorkingTitle" {
			t.Errorf("%s: no title was written with the id's part", name)
		}
	}
}

// TestATitleOfTheEndedTurnArmsNothingForTheNext with the id's part in every
// title, on a terminal whose launch asked for it.
func TestATitleOfTheEndedTurnArmsNothingForTheNextWithTheIDsPart(t *testing.T) {
	tail := " | " + convA[:threadPartLen] + "..."
	with := func(title string) string { return strings.TrimSuffix(title, "\x07") + tail + "\x07" }
	for _, split := range []bool{false, true} {
		t.Run(fmt.Sprintf("split %v", split), func(t *testing.T) {
			const settle = 150 * time.Millisecond
			s, p := newLocalWith(t, titled(settle, codexTerminal(true)))
			sub, err := s.Attach("", RoleControl, "", 80, 24, newChanSink(false))
			if err != nil {
				t.Fatal(err)
			}
			out(p, with(codexReady))
			first := with(codexWorking(1))
			if split {
				first = "\x1b]0;\xe2\xa0"
			}
			read, look := make(chan struct{}), make(chan struct{})
			var once sync.Once
			hook := func(chunk []byte) {
				if string(chunk) == first {
					once.Do(func() {
						close(read)
						<-look
					})
				}
			}
			s.beforeScan.Store(&hook)
			go p.outW.Write([]byte(first))
			<-read
			if err := s.TrySetAttentionFull(AttentionDone, "ok", SourceAPI, KindDone, nil); err != nil {
				t.Fatal(err)
			}
			if err := s.Input(sub, []byte("\r")); err != nil {
				t.Fatal(err)
			}
			nextWrite(t, p)
			if err := s.TrySetAttentionFull(AttentionNeedsInput, "Which name?", SourceAPI, "", nil); err != nil {
				t.Fatal(err)
			}
			close(look)
			if split {
				out(p, "\x99 Working"+tail+"\x07")
			} else {
				flushed(p)
			}
			stays(t, s, 3*settle, "the next turn's wait after the ended turn's title", func(a Attention) bool { return waits(a) && a.Message == "Which name?" })
			out(p, with(codexWorking(2)))
			if a := s.Info().Attention; !titleWorks(a) {
				t.Fatalf("the next turn's own title: %+v", a)
			}
			if prefix(s) != convA[:threadPartLen] {
				t.Fatalf("part %q", prefix(s))
			}
		})
	}
}

// wayFrames counts the way messages sink holds, once the viewer sub has
// been handed every frame the session queued for it.
func wayFrames(t *testing.T, sub *Subscription, sink *chanSink) int {
	t.Helper()
	drainedSub(t, sub)
	n := 0
	for i := 0; i < sink.count(); i++ {
		f, err := proto.Decode(sink.frame(i))
		if err != nil || f.Type != proto.TypeControl {
			continue
		}
		var m struct {
			T string `json:"t"`
		}
		if json.Unmarshal(f.Payload, &m) == nil && m.T == proto.CtlWay {
			n++
		}
	}
	return n
}

// The gate's words are the gate's to take down: once a title the session
// reads names the conversation it keeps again, words the gate gave a
// window (a press's refusal, a refused move's way message) are withdrawn by
// a way message to every viewer, which replaces the line a window shows. A
// title that names another conversation, or none, leaves them; words that
// are not the gate's are never touched, and a title read puts up nothing.
func TestTheGatesWordsGoWhenTheTitleNamesTheKeptConversationAgain(t *testing.T) {
	attach := func(t *testing.T, s *Local) (*Subscription, *chanSink) {
		t.Helper()
		sink := newChanSink(false)
		sub, err := s.Attach("", RoleView, "", 80, 24, sink)
		if err != nil {
			t.Fatal(err)
		}
		return sub, sink
	}
	withdrawn := func(t *testing.T, s *Local, sink *chanSink) {
		t.Helper()
		wayMsg(t, sink, "the gate's words withdrawn", func(w proto.Way) bool {
			return w.Way == WayTerminal && !w.Moving && w.Noted == "" && w.Why == ""
		})
		if s.gateNoted.Load() {
			t.Fatal("the gate's words still noted as standing")
		}
	}
	for _, c := range []struct{ name, title, words string }{
		{"another conversation", threadTitle(convH), OtherConversationWords},
		{"none named", otherProgram, CannotTellWords},
	} {
		t.Run("a press refused, "+c.name, func(t *testing.T) {
			s, p := gatedMovable(t)
			m, f, ts := gateStarts(t)
			out(p, c.title)
			_, sink := attach(t, s)
			_, err := s.SwapWay(WayProtocol, m)
			refusedWith(t, err, c.words)
			out(p, threadTitle(convA))
			withdrawn(t, s, sink)
			untouched(t, s, p, f, ts)
			// The next press is the base's move.
			if st, err := s.SwapWay(WayProtocol, m); err != nil || !st.Moving {
				t.Fatalf("SwapWay = %+v, %v", st, err)
			}
			settled(t, s)
			if s.Way() != WayProtocol || f.StartedOn() != convA {
				t.Fatalf("way %q, chat on %q", s.Way(), f.StartedOn())
			}
		})
	}
	t.Run("a pressed move refused before the stop", func(t *testing.T) {
		s, p := gatedMovable(t)
		m, f, ts := gateStarts(t)
		out(p, threadTitle(convA))
		_, sink := attach(t, s)
		hook := func() { out(p, threadTitle(convH)) }
		s.beforeGateLook.Store(&hook)
		if st, err := s.SwapWay(WayProtocol, m); err != nil || !st.Moving {
			t.Fatalf("SwapWay = %+v, %v", st, err)
		}
		settled(t, s)
		wayMsg(t, sink, "the move's end in the gate's words", func(w proto.Way) bool { return !w.Moving && w.Why == OtherConversationWords })
		s.beforeGateLook.Store(nil)
		out(p, threadTitle(convA))
		withdrawn(t, s, sink)
		untouched(t, s, p, f, ts)
	})
	t.Run("a title that names another conversation, or none, leaves them", func(t *testing.T) {
		s, p := gatedMovable(t)
		m, _, _ := gateStarts(t)
		out(p, threadTitle(convH))
		sub, sink := attach(t, s)
		_, err := s.SwapWay(WayProtocol, m)
		refusedWith(t, err, OtherConversationWords)
		before := wayFrames(t, sub, sink)
		out(p, otherProgram)
		out(p, threadTitle(convL))
		out(p, "\x1b]0;Ready\x07")
		if n := wayFrames(t, sub, sink); n != before || !s.gateNoted.Load() {
			t.Fatalf("%d way messages after %d, the gate's words noted %v", n, before, s.gateNoted.Load())
		}
	})
	t.Run("words that are not the gate's are left", func(t *testing.T) {
		// A press before the first reply noted and taken back, then a noted
		// move's why: the title back on the kept conversation sends
		// nothing.
		p := newFakeProc()
		s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
			AgentSession: &AgentSession{ID: convA, Resumable: true}}, p, codexTerminal(true))
		t.Cleanup(func() {
			_ = s.Stop(context.Background())
			p.exit()
		})
		m, _, _ := gateStarts(t)
		out(p, threadTitle(convH))
		sub, sink := attach(t, s)
		if st, err := s.SwapWay(WayProtocol, m); err != nil || st.Why != AfterFirstReplyWords {
			t.Fatalf("the press before the first reply: %+v %v", st, err)
		}
		if _, err := s.SwapWay(WayTerminal, m); err != nil {
			t.Fatal(err)
		}
		before := wayFrames(t, sub, sink)
		out(p, threadTitle(convA))
		if n := wayFrames(t, sub, sink); n != before {
			t.Fatalf("%d way messages after %d for a refusal not the gate's", n, before)
		}
		s.SetAttention(AttentionDone, "the first reply", SourceAPI)
		s.SetAttention(AttentionWorking, "", SourceAPI)
		if st, err := s.SwapWay(WayProtocol, m); err != nil || st.Why != MovesToChatWords {
			t.Fatalf("the press during the turn: %+v %v", st, err)
		}
		out(p, threadTitle(convH))
		before = wayFrames(t, sub, sink)
		out(p, threadTitle(convA))
		if n := wayFrames(t, sub, sink); n != before {
			t.Fatalf("%d way messages after %d for a noted move's why", n, before)
		}
		if to, why := s.Noted(); to != WayProtocol || why != MovesToChatWords {
			t.Fatalf("noted %q %q", to, why)
		}
	})
	t.Run("a title read puts up nothing", func(t *testing.T) {
		s, p := gatedMovable(t)
		sub, sink := attach(t, s)
		before := wayFrames(t, sub, sink)
		out(p, threadTitle(convH), otherProgram, threadTitle(convA))
		if n := wayFrames(t, sub, sink); n != before || s.gateNoted.Load() {
			t.Fatalf("%d way messages after %d, the gate's words noted %v", n, before, s.gateNoted.Load())
		}
	})
}

// lastWay is the last way message sink holds, once the viewer sub has been
// handed every frame the session queued for it.
func lastWay(t *testing.T, sub *Subscription, sink *chanSink) proto.Way {
	t.Helper()
	drainedSub(t, sub)
	var last proto.Way
	seen := false
	for i := 0; i < sink.count(); i++ {
		f, err := proto.Decode(sink.frame(i))
		if err != nil || f.Type != proto.TypeControl {
			continue
		}
		var w proto.Way
		if json.Unmarshal(f.Payload, &w) == nil && w.T == proto.CtlWay {
			last, seen = w, true
		}
	}
	if !seen {
		t.Fatal("no way message")
	}
	return last
}

// The gate's words are taken down also where the title named the kept
// conversation again before they were noted: between the gate's judgement
// and the note, a title read finds nothing noted and takes nothing down, so
// the note looks at the gate once more and, the words no longer true, a way
// message replaces them at once, with no further output. The judgement
// stands: the press, or the move, stays refused, and nothing is stopped.
func TestTheGatesWordsGoWhereTheTitleCameBackBeforeTheyWereNoted(t *testing.T) {
	attach := func(t *testing.T, s *Local) (*Subscription, *chanSink) {
		t.Helper()
		sink := newChanSink(false)
		sub, err := s.Attach("", RoleView, "", 80, 24, sink)
		if err != nil {
			t.Fatal(err)
		}
		return sub, sink
	}
	withdrawn := func(t *testing.T, s *Local, sub *Subscription, sink *chanSink) {
		t.Helper()
		if w := lastWay(t, sub, sink); w.Way != WayTerminal || w.Moving || w.Noted != "" || w.Why != "" {
			t.Fatalf("the last way message %+v, want the gate's words withdrawn", w)
		}
		if s.gateNoted.Load() {
			t.Fatal("the gate's words still noted as standing")
		}
	}
	t.Run("a pressed move refused before the stop, the title back before the move unwound", func(t *testing.T) {
		s, p := gatedMovable(t)
		m, f, ts := gateStarts(t)
		out(p, threadTitle(convA))
		sub, sink := attach(t, s)
		look := func() { out(p, threadTitle(convH)) }
		s.beforeGateLook.Store(&look)
		// The title read here, by the pump, before finishMove: no move has
		// unwound yet and nothing is noted.
		back := func() {
			out(p, threadTitle(convA))
			if prefix(s) != convA[:threadPartLen] || s.gateNoted.Load() || !s.Moving() {
				t.Error("at the seam: the title not read, the words noted, or the move over")
			}
		}
		s.afterGateRefused.Store(&back)
		if st, err := s.SwapWay(WayProtocol, m); err != nil || !st.Moving {
			t.Fatalf("SwapWay = %+v, %v", st, err)
		}
		settled(t, s)
		s.beforeGateLook.Store(nil)
		s.afterGateRefused.Store(nil)
		wayMsg(t, sink, "the move's end in the gate's words", func(w proto.Way) bool { return !w.Moving && w.Why == OtherConversationWords })
		withdrawn(t, s, sub, sink)
		untouched(t, s, p, f, ts)
		// The next press is the base's move.
		if st, err := s.SwapWay(WayProtocol, m); err != nil || !st.Moving {
			t.Fatalf("SwapWay = %+v, %v", st, err)
		}
		settled(t, s)
		if s.Way() != WayProtocol || f.StartedOn() != convA {
			t.Fatalf("way %q, chat on %q", s.Way(), f.StartedOn())
		}
	})
	t.Run("a press refused, the title back before its words were noted", func(t *testing.T) {
		s, p := gatedMovable(t)
		m, f, ts := gateStarts(t)
		out(p, threadTitle(convH))
		sub, sink := attach(t, s)
		// The seam runs under the session's lock, where the pump's read
		// cannot finish: the part is set as a title read sets it, one that
		// looked for a note before the note was made.
		back := func() {
			part := convA[:threadPartLen]
			s.threadPrefix.Store(&part)
		}
		s.afterGateJudged.Store(&back)
		_, err := s.SwapWay(WayProtocol, m)
		s.afterGateJudged.Store(nil)
		refusedWith(t, err, OtherConversationWords)
		withdrawn(t, s, sub, sink)
		untouched(t, s, p, f, ts)
		if st, err := s.SwapWay(WayProtocol, m); err != nil || !st.Moving {
			t.Fatalf("SwapWay = %+v, %v", st, err)
		}
		settled(t, s)
		if s.Way() != WayProtocol || f.StartedOn() != convA {
			t.Fatalf("way %q, chat on %q", s.Way(), f.StartedOn())
		}
	})
}
