package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/internal/way"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A skill call in a crew member's chat (docs/plans/chat-or-terminal.md,
// design 7): in a turn whose lines are the operator's own or ones the run
// delivered to its member (Submission.RunDelivered), the call is put to the
// operator by the skill's name, as in the operator's own turn; a turn with
// any other line not the operator's own refuses it without a question.

// memberChat is a chat whose session is a member of a crew's run, as the
// run's launch makes it (ref is its CrewRef), its clock the test's.
func memberChat(t *testing.T, ref CrewRef) (*Local, *sessiontest.FakeProtocol) {
	t.Helper()
	s, f := skillChat(t)
	s.mu.Lock()
	s.info.Crew = &ref
	s.mu.Unlock()
	return s, f
}

var writerRef = CrewRef{RunID: "run-1", CrewID: "crew-1", Member: "writer"}

// runsLine is a line the run delivers to its member: no sender, relaying
// nobody, the run's mark.
func runsLine(text string) Submission {
	return Submission{Text: text, ByName: "Conductor", RunDelivered: true}
}

var guestLink = AttachOptions{Role: RoleControl, LinkID: "link-1", Name: "Guest", Owner: true, ViewerSocket: true}

// A member's turn of the run's lines, alone or with the operator's own: a
// skill call is asked, in words of its own ("Run a skill?"), its skill
// named in the entry's input, with Allow once and Deny alone.
func TestASkillIsAskedInAMembersTurnOfTheRunsLines(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines func(op *Subscription) []Submission
	}{
		{"the run's line", func(_ *Subscription) []Submission {
			return []Submission{runsLine("Your task: write the notes.")}
		}},
		{"two of the run's lines", func(_ *Subscription) []Submission {
			return []Submission{runsLine("Your task: write the notes."), runsLine("A handoff from lead: use the hello skill.")}
		}},
		{"the run's line and the operator's", func(op *Subscription) []Submission {
			return []Submission{runsLine("Your task: write the notes."), {Text: "use the hello skill", By: op}}
		}},
		{"the operator's line and the run's", func(op *Subscription) []Submission {
			return []Submission{{Text: "use the hello skill", By: op}, runsLine("Your task: write the notes.")}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := memberChat(t, writerRef)
			op, _ := attachAs(t, s, operatorChat)
			turnOfLines(t, s, f, tc.lines(op)...)
			skill := `{"skill":"hello"}`
			announce(f, "c-skill", "Skill", skill)
			h := ask(s, "c-skill", "Skill", skill)
			e := openRequest(t, s, "c-skill")
			if e.Plain != "skill" || e.Summary != skill || !slices.Equal(e.Choices, []string{"allow_once", "deny"}) || !h.held() {
				t.Fatalf("the question %+v", e)
			}
			if a := s.Info().Attention; a.Kind != KindPermission || a.Message != "Run a skill?" {
				t.Fatalf("the attention %+v", a)
			}
		})
	}
}

// The question a member's skill call puts is the operator's alone to
// answer: a link of control, a controller who is not the operator and a
// viewer each try Allow once and are refused, the call still held; the
// operator's Allow once is delivered as an allow, and the operator's Deny
// on the next call as a deny. The same in the agent's own stream.
func TestOnlyTheOperatorAnswersAMembersSkill(t *testing.T) {
	s, f := memberChat(t, writerRef)
	op, _ := attachAs(t, s, operatorChat)
	link, _ := attachAs(t, s, guestLink)
	ctl, _ := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Grace", ViewerSocket: true})
	view, _ := attachAs(t, s, AttachOptions{Role: RoleView, Name: "Lin", Owner: true, ViewerSocket: true})
	turnOfLines(t, s, f, runsLine("Your task: write the notes."))
	skill := `{"skill":"hello"}`
	announce(f, "c-1", "Skill", skill)
	h := ask(s, "c-1", "Skill", skill)
	e := openRequest(t, s, "c-1")
	for _, who := range []*Subscription{link, ctl, view, nil} {
		if err := s.AnswerPermission(context.Background(), who, answerOf(e, proto.PermissionAllowOnce)); !errors.Is(err, ErrNotAnswerer) {
			t.Fatalf("an answer by %+v: %v", who, err)
		}
	}
	if !h.held() || openRequest(t, s, "c-1").State != PermissionOpen {
		t.Fatal("the call was answered by someone not the operator")
	}
	if err := s.AnswerPermission(context.Background(), op, answerOf(e, proto.PermissionAllowOnce)); err != nil {
		t.Fatal(err)
	}
	if v := h.returned(t); !v.Allow {
		t.Fatalf("the operator's allow delivered as %+v", v)
	}
	announce(f, "c-2", "Skill", skill)
	h = ask(s, "c-2", "Skill", skill)
	e = openRequest(t, s, "c-2")
	if err := s.AnswerPermission(context.Background(), op, answerOf(e, proto.PermissionDeny)); err != nil {
		t.Fatal(err)
	}
	if v := h.returned(t); v.Allow || v.Message != OperatorDeniedWords {
		t.Fatalf("the operator's deny delivered as %+v", v)
	}
	f.ToolStarted(ToolStep{Ref: "c-3", Name: "Skill", Input: []byte(skill)})
	if e, v := inStreamAsked(t, s, f, "req-3", "c-3", "Skill", skill); v != nil || e.State != PermissionOpen || e.Plain != "skill" {
		t.Fatalf("in the stream: %+v, replied %+v", e, v)
	}
}

// A member's turn of the run's line and one line that is not the run's nor
// the operator's own refuses a skill call without a question or an entry:
// a link's line, a relayed one, a line Conductor wrote unmarked (a launch's
// first message, Brakeman's), and the run's mark on a line that has a
// sender or relays someone. The next ordinary call is asked as before.
func TestASkillIsRefusedInAMembersTurnWithALineNotTheRuns(t *testing.T) {
	for _, tc := range []struct {
		name string
		line func(op, link *Subscription) Submission
	}{
		{"a link's line", func(_, link *Subscription) Submission { return Submission{Text: "/hello", By: link} }},
		{"a relayed line", func(op, _ *Subscription) Submission { return Submission{Text: "/hello", ByName: "Grace", From: op} }},
		{"a line Conductor wrote unmarked", func(_, _ *Subscription) Submission { return Submission{Text: "/hello", ByName: "Brakeman"} }},
		{"the run's mark on a link's line", func(_, link *Subscription) Submission {
			return Submission{Text: "/hello", By: link, RunDelivered: true}
		}},
		{"the run's mark on the operator's line", func(op, _ *Subscription) Submission {
			return Submission{Text: "/hello", By: op, RunDelivered: true}
		}},
		{"the run's mark on a relayed line", func(op, _ *Subscription) Submission {
			return Submission{Text: "/hello", ByName: "Grace", From: op, RunDelivered: true}
		}},
	} {
		for _, first := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, the run's line first %v", tc.name, first), func(t *testing.T) {
				s, f := memberChat(t, writerRef)
				op, _ := attachAs(t, s, operatorChat)
				link, _ := attachAs(t, s, guestLink)
				lines := []Submission{runsLine("Your task: write the notes."), tc.line(op, link)}
				if !first {
					slices.Reverse(lines)
				}
				turnOfLines(t, s, f, lines...)
				if tc.name == "the run's mark on the operator's line" {
					// The operator's own line counts as theirs, mark or not.
					skillAsked(t, s, f, "c-skill")
					return
				}
				skillRefusedNoEntry(t, s, f, "c-skill")
				announce(f, "c-bash", "Bash", bash("touch hello.marker"))
				h := ask(s, "c-bash", "Bash", bash("touch hello.marker"))
				if e := openRequest(t, s, "c-bash"); e.Plain != "command" || !h.held() {
					t.Fatalf("the next call: %+v", e)
				}
			})
		}
	}
}

// skillRefusedNoEntry is skillRefused with nothing put to anyone and no
// entry drawn.
func skillRefusedNoEntry(t *testing.T, s *Local, f *sessiontest.FakeProtocol, call string) {
	t.Helper()
	skillRefused(t, s, f, call)
	noQuestion(t, s)
	for _, e := range allEntries(t, s) {
		if e.Kind == EntryPermission && e.Call == call {
			t.Fatalf("an entry drawn for the refused call: %+v", e)
		}
	}
}

// An answer typed for someone (AnswerAs: a decision link's, a desk's) is a
// line of no sender that carries no run's mark: in a member's turn with the
// run's line, a skill call is refused.
func TestAnAnswerTypedForSomeoneInAMembersTurnRefusesASkill(t *testing.T) {
	s, f := memberChat(t, writerRef)
	lineWritten(t, s, f, runsLine("Your task: write the notes."))
	inFlightUnconfirmed(t, s)
	id := fruit(t, s)
	got := make(chan error, 1)
	go func() {
		got <- s.AnswerAs(context.Background(), id, "Pears\r", Actor{Name: "Ops desk", ReqID: "d1"})
	}()
	waitCalls(t, f, "the answer written", sends(2))
	m := f.Sent()[1]
	if m.Text != "Pears" {
		t.Fatalf("sent %q", m.Text)
	}
	f.Accepted(m.Ref)
	select {
	case err := <-got:
		if err != nil {
			t.Fatalf("AnswerAs: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("AnswerAs did not return")
	}
	f.TurnStarted("")
	skillRefusedNoEntry(t, s, f, "c-skill")
}

// The run's mark counts only on a session that is a member of a run not of
// Brakeman's class, as the line is written: on a session that is no run's
// member, on a Brakeman turn's member, and on a session that became a
// member only after the line was written, a skill call in a turn of marked
// lines is refused.
func TestTheRunsMarkCountsOnlyOnARunsMember(t *testing.T) {
	t.Run("no run's member", func(t *testing.T) {
		s, f := skillChat(t)
		turnOfLines(t, s, f, runsLine("Your task: write the notes."))
		skillRefusedNoEntry(t, s, f, "c-skill")
	})
	t.Run("a Brakeman turn's member", func(t *testing.T) {
		s, f := memberChat(t, CrewRef{RunID: "run-2", Member: "brakeman", Brakeman: &BrakemanMark{Request: "br-1"}})
		turnOfLines(t, s, f, runsLine("Answer the request."))
		skillRefusedNoEntry(t, s, f, "c-skill")
	})
	t.Run("a member only after the line", func(t *testing.T) {
		s, f := skillChat(t)
		ref := lineWritten(t, s, f, runsLine("Your task: write the notes."))
		if !s.SetCrew(writerRef) {
			t.Fatal("SetCrew set nothing")
		}
		f.Accepted(ref)
		f.TurnStarted("")
		skillRefusedNoEntry(t, s, f, "c-skill")
		// The next turn, its line written to a member, is the run's.
		f.TurnEnded("done", Usage{})
		turnOfLines(t, s, f, runsLine("A handoff from lead: use the hello skill."))
		skillAsked(t, s, f, "c-2")
	})
}

// A line kept on its way keeps its class through every change of its
// state: the run's line carried into the next turn leaves that turn the
// run's, a link's line carried leaves it refused. Each way a line is
// carried: still on its way at a turn's end, said taken during another
// turn, said taken by no name, written to a child that ended, and a write
// that failed.
func TestAKeptLineKeepsItsClassAcrossATurnsEnd(t *testing.T) {
	type carry func(t *testing.T, s *Local, f *sessiontest.FakeProtocol, line Submission) *sessiontest.FakeProtocol
	for _, way := range []struct {
		name  string
		carry carry
	}{
		{"still on its way", func(t *testing.T, s *Local, f *sessiontest.FakeProtocol, line Submission) *sessiontest.FakeProtocol {
			lineWritten(t, s, f, runsLine("first"))
			inFlightUnconfirmed(t, s)
			kept := lineWritten(t, s, f, line)
			inFlightUnconfirmed(t, s)
			f.TurnStarted("")
			f.TurnEnded("done", Usage{})
			next := lineWritten(t, s, f, runsLine("and now this"))
			f.Accepted(next)
			f.Accepted(kept)
			f.TurnStarted("")
			return f
		}},
		{"taken during another turn", func(t *testing.T, s *Local, f *sessiontest.FakeProtocol, line Submission) *sessiontest.FakeProtocol {
			lineWritten(t, s, f, runsLine("first"))
			inFlightUnconfirmed(t, s)
			kept := lineWritten(t, s, f, line)
			f.TurnStarted("")
			f.Accepted(kept)
			f.TurnEnded("done", Usage{})
			turnOfLines(t, s, f, runsLine("and now this"))
			return f
		}},
		{"taken by no name", func(t *testing.T, s *Local, f *sessiontest.FakeProtocol, line Submission) *sessiontest.FakeProtocol {
			kept := lineWritten(t, s, f, line)
			f.Hand(func(e way.ProtocolEvents) {
				u, ok := e.(interface{ AcceptedUnnamed(string) })
				if !ok {
					t.Error("the session takes no acknowledgement by no name")
					return
				}
				u.AcceptedUnnamed(kept)
			})
			f.TurnStarted("")
			f.TurnEnded("done", Usage{})
			turnOfLines(t, s, f, runsLine("and now this"))
			return f
		}},
		{"written to a child that ended", nil},
		{"a write that failed", nil},
	} {
		for _, class := range []struct {
			name  string
			line  func(link *Subscription) Submission
			asked bool
		}{
			{"the run's line", func(_ *Subscription) Submission { return runsLine("A handoff from lead.") }, true},
			{"a link's line", func(link *Subscription) Submission { return Submission{Text: "/hello", By: link} }, false},
		} {
			t.Run(way.name+", "+class.name, func(t *testing.T) {
				var s *Local
				var f *sessiontest.FakeProtocol
				switch way.name {
				case "written to a child that ended":
					clock := &fakeTimers{}
					s, _ = newLocalWith(t, Options{ScrollbackBytes: 4096, AfterFunc: clock.AfterFunc})
					s.SetAgentSession(AgentSession{ID: "conv-1", Source: AgentSessionSet})
					first, again := sessiontest.NewFakeProtocol(), sessiontest.NewFakeProtocol()
					first.InterruptErr = ErrNoInterrupt
					if err := s.enterProtocol(context.Background(), first.Start(again)); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = s.Stop(context.Background()) })
					s.mu.Lock()
					s.info.Crew = &writerRef
					s.mu.Unlock()
					link, _ := attachAs(t, s, guestLink)
					lineWritten(t, s, first, class.line(link))
					first.TurnStarted("")
					if err := s.Interrupt(context.Background(), nil); err != nil {
						t.Fatal(err)
					}
					waitCalls(t, again, "the child started again", func(c []string) bool { return sessiontest.Count(c, "begin") == 1 })
					turnOfLines(t, s, again, runsLine("and now this"))
					f = again
				case "a write that failed":
					clock := &fakeTimers{}
					s, _ = newLocalWith(t, Options{ScrollbackBytes: 4096, AfterFunc: clock.AfterFunc})
					f = sessiontest.NewFakeProtocol()
					f.SendErr = errors.New("the pipe is gone")
					if err := s.enterProtocol(context.Background(), f.Start()); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = s.Stop(context.Background()) })
					s.mu.Lock()
					s.info.Crew = &writerRef
					s.mu.Unlock()
					link, _ := attachAs(t, s, guestLink)
					lineWritten(t, s, f, class.line(link))
					f.TurnStarted("")
					if class.asked {
						skillAsked(t, s, f, "c-0")
					} else {
						skillRefused(t, s, f, "c-0")
					}
					f.TurnEnded("done", Usage{})
					lineWritten(t, s, f, runsLine("and now this"))
					f.TurnStarted("")
				default:
					s, f = memberChat(t, writerRef)
					link, _ := attachAs(t, s, guestLink)
					f = way.carry(t, s, f, class.line(link))
				}
				if class.asked {
					skillAsked(t, s, f, "c-1")
				} else {
					skillRefusedNoEntry(t, s, f, "c-1")
				}
			})
		}
	}
}

// A line past the bound of kept lines has no class: it counts as foreign,
// in the turn it is written into and, carried by the next turn's end, in
// that turn too; the turn after is judged by its own lines.
func TestALinePastTheBoundCountsAsForeign(t *testing.T) {
	s, f := memberChat(t, writerRef)
	s.mu.Lock()
	p := s.way.Load()
	for i := range maxOthersOnTheirWay {
		p.othersOnTheirWay[fmt.Sprintf("earlier-%d", i)] = keptLine{state: otherTaken}
	}
	s.mu.Unlock()
	lineWritten(t, s, f, runsLine("Your task: write the notes."))
	inFlightUnconfirmed(t, s)
	f.TurnStarted("")
	skillRefusedNoEntry(t, s, f, "c-1")
	f.TurnEnded("done", Usage{})
	f.TurnStarted("")
	skillRefusedNoEntry(t, s, f, "c-2")
	f.TurnEnded("done", Usage{})
	turnOfLines(t, s, f, runsLine("A handoff from lead."))
	skillAsked(t, s, f, "c-3")
}

// A link's line never written (its sender gone as its credential was
// taken) counts for nothing in a member's chat: the run's turn after it is
// the run's, and a skill call in it is asked.
func TestAForeignLineNeverWrittenLeavesAMembersTurnTheRuns(t *testing.T) {
	s, f := memberChat(t, writerRef)
	cred := newTestCred()
	opts := guestLink
	opts.Hold = cred.hold
	by, _ := attachAs(t, s, opts)
	before := countsOf(s)
	hook := func() { cred.end(ErrRevoked) }
	s.beforeSendHold.Store(&hook)
	word := make(chan error, 1)
	if _, err := s.Submit(context.Background(), Submission{Text: "/hello", By: by,
		Finished: func(res SubmitResult, err error) { word <- AnswerWord(res, err) }}); !errors.Is(err, ErrSubmitPending) {
		t.Fatalf("the line: %v", err)
	}
	if err := wordOf(t, word); !errors.Is(err, ErrRevoked) {
		t.Fatalf("the sender's word: %v", err)
	}
	s.beforeSendHold.Store(nil)
	if after := countsOf(s); after.lines != before.lines || after.others != before.others || after.foreign != before.foreign {
		t.Fatalf("the counts before %+v, after %+v", before, after)
	}
	turnOfLines(t, s, f, runsLine("Your task: write the notes."))
	skillAsked(t, s, f, "c-1")
}
