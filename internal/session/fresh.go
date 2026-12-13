package session

import "github.com/rocksolidlabs/conductor/internal/proto"

// The fresh fact (issue 1282): whether the session can still take a fresh
// move to Chat, as its viewers are told it (the welcome's and every way
// message's `fresh`, and between them a fresh message of its own,
// docs/protocol.md). While it holds, a page keeps a
// pointer's moves with no button held from the program: an agent that asks
// for every move (Claude Code at its prompt) would be sent one whenever the
// pointer crosses its pane, and the server takes every mouse report for
// something written (written.go), which ends the opening in Chat and turns
// a press of Chat before the first reply into a move noted until it.
//
// The fact is the standing conditions of a fresh move's admission
// (admitFreshLocked) that are not about the moment's screen: the session
// has not ended, no move is under way, it runs in its terminal, it has no
// crew, it runs on this server, its launch carried no first message and
// could ever start a fresh chat (Options.FreshChat), nothing was written to
// its terminal, and no turn has begun in this terminal (turnLatched). It
// never reads the screen, the prompt, a startup question or the attention.
// The admission is unchanged, and judges a press by its own conditions.
//
// It changes at most twice for a terminal: true from its start (or never),
// false at the first of those to end, and true again only for a terminal
// started anew, whose way message says it (startWay, finishMove). A
// change no way message says (a first write, a turn begun, a crew, the
// end) is told by a fresh message alone (retellFreshLocked). No
// program output turns it back and forth: a turn begun is latched for the
// terminal (noteTurnBegunLocked), even where the conversation the agent
// reports later is one no turn has begun in. Accepted: should a program
// take up another conversation before its first turn, so that the
// admission would take a fresh move again, the fact stays false, hover is
// reported, and a press of Chat can be noted until the first reply, as
// before; that fails safe.

// freshLocked is the fresh fact as the session stands. The caller holds
// s.mu.
func (s *Local) freshLocked() bool {
	return s.opts.FreshChat && !s.info.Status.Ended() && s.moveDone == nil && s.way.Load() == nil &&
		s.info.Crew == nil && s.info.Kind == KindServer && !s.opts.LaunchMessage &&
		!s.written.Load() && !s.turnLatched
}

// retellFreshLocked tells every viewer the fresh fact when it is no
// longer what they were last told, by a fresh message (proto.FreshMsg):
// it says the fact alone, so nothing else a window shows or holds
// changes (a way message would say the way's line, its noted move and a
// refusal anew). The caller holds s.mu.
func (s *Local) retellFreshLocked() {
	f := s.freshLocked()
	if f == s.freshTold.Load() {
		return
	}
	s.freshTold.Store(f)
	s.hub.Broadcast(proto.MustControlRaw(proto.FreshMsg{T: proto.CtlFresh, Fresh: f}))
}

// noteTurnBegunLocked latches a turn begun in this terminal (turnBegunLocked:
// its first turn ended, or its conversation is one a turn has begun in, a
// resumed one among them) and tells the viewers. Called wherever either
// changes; the latch goes only as a terminal starts anew
// (renewTerminalLocked). The caller holds s.mu.
func (s *Local) noteTurnBegunLocked() {
	if s.turnLatched || !s.turnBegunLocked() {
		return
	}
	s.turnLatched = true
	s.retellFreshLocked()
}

// markWritten notes the written fact (account's one first-write
// transition): the write that sets it, on the writer's goroutine and
// perhaps under s.mu (a session that opens in Chat accounts there), takes
// no lock and waits for nothing; while the viewers hold the fact true, it
// has them told on a goroutine of its own (tellWritten).
func (s *Local) markWritten() {
	if s.written.CompareAndSwap(false, true) && s.freshTold.Load() {
		go s.tellWritten(s.freshGen.Load())
	}
}

// tellWritten tells the viewers the fact a first write ended, as the
// session stands when it holds s.mu: nothing when they already hold it
// (another message said it first), and nothing for a terminal started anew
// since (gen), whose own way message said its fact.
func (s *Local) tellWritten(gen uint64) {
	defer s.freshTells.Add(1)
	if seam := s.beforeFreshTell.Load(); seam != nil {
		(*seam)()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.freshGen.Load() != gen {
		return
	}
	s.retellFreshLocked()
}

// Fresh says whether the session can still take a fresh move to Chat, as
// its viewers are told it (freshLocked).
func (s *Local) Fresh() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.freshLocked()
}
