package session

import "errors"

// A session that opens in Chat (docs/plans/chat-or-terminal.md, the
// terminal is the door): a person's launch as Chat that carried no first
// message, of an agent that starts a fresh chat (Options.Opens). It starts
// in its terminal, as every session does, where the agent's own program
// asks its own startup questions. Once the terminal shows the agent's
// prompt, nothing written to it but answers to those questions, the
// opening's operation (crew.OpenInChat) moves it to a fresh chat
// (OpenFresh): the one admission, which a person's press of Chat before
// the first reply shares (SwapWay). The session delivers no message to the
// chat: its first line is the page's. The opening ends (EndOpening, or the
// end of its move) at most once: by a press of Terminal, by its
// operation's look, or by its move, which way the move went.

// ErrNotAdmitted is a fresh move not admitted now (OpenFresh): the screen
// is not the agent's prompt by the admission's rule, it changed since the
// reading, a report's prefix waits for its rest, or something else holds
// it. The opening looks again at its next look.
var ErrNotAdmitted = errors.New("session: the fresh move is not admitted now")

// ErrOpeningOver is OpenFresh on a session whose opening is over (it never
// opened in Chat, a press of Terminal or a move ended it, or it ended).
var ErrOpeningOver = errors.New("session: the opening in Chat is over")

// Reading is one reading of the terminal's screen for a fresh move's
// admission (ReadPrompt): whether it is the agent's prompt by the
// admission's rule, whether a startup question's pattern shows, and how
// many feeds the screen had seen, which the admission compares under the
// screen's lock.
type Reading struct {
	ok       bool
	prompt   bool
	question bool
	fed      uint64
}

// Prompt says the reading is the agent's prompt by the admission's rule: a
// whole frame, the agent's prompt shape, no numbered choice and no startup
// question's pattern.
func (r Reading) Prompt() bool { return r.prompt }

// Question says a startup question's pattern shows on the reading.
func (r Reading) Question() bool { return r.question }

// ReadPrompt is one reading of the terminal's screen (the screen model's
// Seen) for a fresh move: the zero Reading for a session that runs as a
// chat or whose agent's prompt shape is not known.
func (s *Local) ReadPrompt() Reading {
	if s.way.Load() != nil || s.opts.PromptShape == nil || s.shot == nil {
		return Reading{}
	}
	s.promptReads.Add(1)
	v := s.shot.Seen()
	q := s.startupIn(v.Text)
	return Reading{ok: true, fed: v.Fed, question: q, prompt: v.Uncut && !q && s.promptRead(v.Text)}
}

// admitVerdict is what the one admission finds (admitFreshLocked).
type admitVerdict int

const (
	// admitted: the session is committed as moving.
	admitted admitVerdict = iota
	// admitLookAgain: not now (a changed feed count, a screen not the
	// prompt, a report's prefix unresolved, a submission under way).
	admitLookAgain
	// admitQuestion: a startup question shows.
	admitQuestion
	// admitAsks: an attention asks a person, from another source.
	admitAsks
	// admitWritten: something was written, or a turn has begun.
	admitWritten
	// admitNot: not a fresh move this session can make.
	admitNot
)

// admitFreshLocked is the one admission of a fresh move, the opening's and
// a person's press alike, on the reading r: the session can start a fresh
// chat (a person's own server session in its terminal, its launch no
// first message, no turn begun, not moving), nothing was written to its
// terminal and no report's prefix waits, no attention asks, and r is the
// agent's prompt. Then, holding the session's lock (the caller's) and the
// screen's, in that order, it compares the screen's feed count with r's
// and, the same, commits the session as moving: nothing is fed to the
// screen between the comparison and the commitment, and nothing but that
// state changes inside the screen's lock. The move is announced after the
// screen's lock is let go (announceMoveLocked), still under the session's.
// The caller holds s.mu.
func (s *Local) admitFreshLocked(r Reading) admitVerdict {
	if s.info.Status.Ended() || s.moveDone != nil || s.adopting || s.way.Load() != nil ||
		s.info.Crew != nil || s.info.Kind != KindServer || s.opts.LaunchMessage || !r.ok {
		return admitNot
	}
	// Every write registered at the gate is accounted before the fact is
	// read; one that comes after is refused while the gate is closed (until
	// the move this admits has ended: finishMove).
	s.writeGate.close()
	v := s.admitClosedLocked(r)
	if v != admitted {
		s.writeGate.open()
	}
	return v
}

// admitClosedLocked is admitFreshLocked's judgement, its write gate closed.
// The caller holds s.mu.
func (s *Local) admitClosedLocked(r Reading) admitVerdict {
	att := s.info.Attention
	switch {
	case s.written.Load() || s.turnBegunLocked():
		return admitWritten
	case att.State == AttentionNeedsInput && att.Source == SourceTrust, r.question:
		return admitQuestion
	case att.State == AttentionNeedsInput:
		return admitAsks
	case !r.prompt || s.unresolved() || s.held != nil || len(s.submitting) > 0:
		return admitLookAgain
	}
	fed, release := s.shot.holdFeeds()
	if fed != r.fed {
		release()
		return admitLookAgain
	}
	if hook := s.insideAdmit.Load(); hook != nil {
		(*hook)()
	}
	s.commitMoveLocked()
	release()
	s.announceMoveLocked()
	return admitted
}

// OpenFresh is the opening's fresh move (Options.Opens), on r, the
// opening's one reading of this look: admitted (admitFreshLocked), the
// terminal is stopped and its group proven gone, and a chat's child is
// started on a new conversation (m.Protocol, given that id), which becomes
// Info.AgentSession; nothing is sent to it. It returns once the move has
// ended: nil once the session runs as a chat. Not admitted, nothing
// stopped: ErrNotAdmitted (look again), ErrOpeningOver, ErrSessionEnded,
// MoveRefusal for starts missing. A chat that does not start, or is not
// ready within m.ReadyCap, has its child proven gone and a terminal started
// afresh on another new id (ErrMoveFellBack); both failing end the session
// (ErrMoveEnded). The move's end ends the opening, whichever way it went.
func (s *Local) OpenFresh(r Reading, m MoveStarts) error {
	if hook := s.beforeAdmit.Load(); hook != nil {
		(*hook)()
	}
	s.mu.Lock()
	var refused error
	switch {
	case s.info.Status.Ended():
		refused = ErrSessionEnded
	case !s.opens:
		refused = ErrOpeningOver
	case m.Protocol == nil || m.Terminal == nil:
		refused = moveRefused(CannotMoveWords)
	default:
		if s.admitFreshLocked(r) != admitted {
			refused = ErrNotAdmitted
		}
	}
	if refused != nil {
		s.mu.Unlock()
		return refused
	}
	s.lastMoveWhy = ""
	done := s.moveDone
	s.mu.Unlock()
	go s.moveFresh(m, "", false)
	<-done
	return s.freshMoveResult()
}

// freshMoveResult is how a fresh move that has ended went: nil in a chat,
// MoveEnded for a session it ended, MoveFellBack otherwise.
func (s *Local) freshMoveResult() error {
	s.mu.Lock()
	way, why, ended := s.wayLocked(), s.lastMoveWhy, s.info.Status.Ended()
	s.mu.Unlock()
	switch {
	case way == WayProtocol && !ended:
		return nil
	case ended:
		return &MoveEnded{Words: why}
	}
	return &MoveFellBack{Words: why}
}

// openingLocked is what the welcome and every way message say of the
// opening: whether it lives, and whether its terminal is shown meanwhile;
// neither on a chat or a session that ended. The caller holds s.mu.
func (s *Local) openingLocked() (opens, shown bool) {
	if !s.opens || s.way.Load() != nil || s.info.Status.Ended() {
		return false, false
	}
	return true, s.opensShown
}

// Opening says whether the session's opening in Chat lives, and whether
// its terminal is shown meanwhile.
func (s *Local) Opening() (opens, shown bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.openingLocked()
}

// ShowOpening shows the terminal while the session still opens (its own
// program asks its own question, or shows a screen that is neither its
// prompt nor a question): said to every viewer once, never taken back
// while the opening lives. It ends nothing.
func (s *Local) ShowOpening() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.opens || s.opensShown || s.moveDone != nil || s.info.Status.Ended() {
		return
	}
	s.opensShown = true
	s.broadcastWayLocked()
}

// EndOpening ends the opening by its operation's look (something was
// written, an attention asks, its question went with nothing to answer
// it, its starts were refused), under the lock the admission and a press
// of Terminal take, so that one of them alone ends it: true when this call
// ended it (the caller then notes the move as a launch as Chat of the older
// shape does), false when it was over already or its move is under way
// (whose end ends it).
func (s *Local) EndOpening() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.endOpeningByLookLocked()
}

// EndOpeningUnresolved ends the opening, as EndOpening does, because the
// report's prefix gen (UnresolvedGen) has waited unresolved for too long:
// only if, under the lock the writes of an opening session are accounted
// under, that same prefix still waits, the opening lives and no move has
// begun. Otherwise it ends nothing (a rest that came meanwhile may have
// made the prompt admissible) and says false. The written fact and the
// prefix are left as they are.
func (s *Local) EndOpeningUnresolved(gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.carryGen.Load() != gen || !s.unresolved() {
		return false
	}
	return s.endOpeningByLookLocked()
}

// endOpeningByLookLocked is EndOpening's end, under s.mu.
func (s *Local) endOpeningByLookLocked() bool {
	if !s.opens || s.moveDone != nil || s.info.Status.Ended() {
		return false
	}
	s.opens, s.opensShown = false, false
	// The note of a launch as Chat is owed from this moment, in the same
	// hold: a press of Terminal after it withdraws it (NoteOpeningEnd).
	s.openNoteOwed = true
	s.broadcastWayLocked()
	return true
}

// StartupInTerminal says the question the session shows is a startup
// question answered in its terminal by the program's own keys
// (StartupQuestion.InTerminal): one Conductor offers no answer for.
func (s *Local) StartupInTerminal() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	att := s.info.Attention
	return att.State == AttentionNeedsInput && att.Source == SourceTrust && att.ID != "" && att.ID == s.inTerminalAsked
}

// endOpeningLocked ends the opening as a move ends (finishMove) or a press
// of Terminal does (SwapWay): reports whether it lived. The caller holds
// s.mu and tells every viewer.
func (s *Local) endOpeningLocked() bool {
	was := s.opens
	s.opens, s.opensShown = false, false
	return was
}
