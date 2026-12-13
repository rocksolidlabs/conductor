package session

import (
	"context"
	"errors"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/proc"
	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/xterm"
)

// The move between ways (docs/plans/chat-or-terminal.md, design 9): a
// person's own server session that runs its agent in its terminal moves, in
// place, to the agent's own protocol (a chat), and back. Only when a turn
// has ended: pressed during one, the move is noted and made at its end. The
// session, its id, links, viewers, people's chat, record and listing stay;
// the old process and its group are proven gone before the new one starts
// (I1), and a new start that fails tries once to go back the way it came.
// Every session starts in its terminal (I21): a chat is entered only by a
// move from a terminal session that has had a turn end, or by a fresh move
// from a terminal that shows the agent's own prompt, nothing written to it
// but answers to its startup questions (a crew member of a Chat run, a
// person's launch as Chat, a person's press of Chat: opening.go).

// The move's words (the plan's, design 13).
const (
	MovesToChatWords     = "Moves to Chat when this turn ends."
	MovesToTerminalWords = "Moves to the terminal when this turn ends."
	RequestWaitsWords    = "A request is waiting for an answer."
	BackgroundWords      = "Background work is still running."
	CrewStaysWords       = "A crew member's way is its run's."
	CannotMoveWords      = "This agent cannot move its conversation yet."
	HostedStaysWords     = "Sessions on another machine stay in their terminal."
	MovingWords          = "The session is moving; try again in a moment."
	MovedToTerminalWords = "Moved to the terminal."
	MovedToChatWords     = "Moved to Chat. Earlier terminal messages are not shown here, and commands left running in the terminal were stopped."
	// ClearedWords is the notice of a chat whose agent took up a new
	// conversation (its /clear): what the transcript holds above it is no
	// longer the agent's.
	ClearedWords = "Cleared. The agent no longer remembers what is above."
	// AfterFirstReplyWords is a move to Chat noted at the launch (NoteWay)
	// while the agent's first reply has not ended: the plan has no sentence
	// for a move noted before a turn (issue 1174).
	AfterFirstReplyWords = "Moves to Chat after the agent's first reply."
	// AfterNextReplyWords is a move to Chat noted on a terminal that shows
	// no turn under way and no turn's end reported: it is made at the end
	// of the agent's next reply.
	AfterNextReplyWords = "Moves to Chat after the agent's next reply."

	// The move's own words where the plan gives none.
	OldNotGoneWords     = "The agent's earlier process did not end; the session ended."
	ChatNotStartedWords = "The chat did not start."
	TermNotStartedWords = "The terminal did not start."
	noticeMoved         = "moved"
	noticeCleared       = "cleared"
	noticeMoveFailed    = "move_failed"
	moveStopWait        = 5 * time.Second
	moveGroupWait       = ext.StopKillWait
	moveGroupPoll       = 10 * time.Millisecond
)

// ErrMoving refuses a submission, an answer or an interrupt while the
// session moves between ways.
var ErrMoving error = &wayWords{MovingWords}

// ErrMoveRefused is what every refused move is (errors.Is): its words say
// why (MoveRefusal).
var ErrMoveRefused = errors.New("session: the move was refused")

// MoveRefusal is a move refused, in one of the plan's sentences.
type MoveRefusal struct{ Words string }

func (e *MoveRefusal) Error() string        { return e.Words }
func (e *MoveRefusal) Is(target error) bool { return target == ErrMoveRefused }

func moveRefused(words string) error { return &MoveRefusal{Words: words} }

// MoveStarts is what a move starts the other way with, and the way back
// with when that start fails: the server's, built from the session's own
// launch (the same Runtime, folder, binding and environment).
type MoveStarts struct {
	// Terminal starts the agent's terminal resuming conversation, on a
	// terminal of cols by rows (the session's size).
	Terminal func(ctx context.Context, conversation string, cols, rows uint16) (Process, error)
	// Protocol starts a chat's child and its driver on the conversation.
	Protocol ProtocolStart
	// Gone proves that what is left of the process group group (a
	// process's ProcessGroup, as its Runtime reported it) has ended, within
	// ctx: nil once no process is in it. A move whose old process reports
	// a group refuses to begin without it.
	Gone func(ctx context.Context, group int) error
	// Words is a failed start's sentence for a person (the driver's own,
	// "Claude Code did not start a chat."); the session's when nil or "".
	Words func(err error) string
	// AfterOldExit, a test's seam, runs once the old process has exited and
	// its group's end is proven, before the new one starts.
	AfterOldExit func()
	// ReadyCap bounds a chat's start, its driver's Begin
	// (protocolReadyCap when 0): a test's seam.
	ReadyCap time.Duration
	// Fresh, when set, is what a person's press of Chat before the agent's
	// first reply starts with, admitted as an opening's move is (a chat on
	// a new conversation: OpenFresh's starts); nil, and such a press is
	// noted, made after the first reply.
	Fresh *MoveStarts
	// FreshTerminal, when set, starts the agent's terminal afresh on a new
	// conversation (the recipe's start): the way back from a chat a fresh
	// move began that never took a message, whose conversation there is
	// nothing of to resume (Local.freshUnused). Nil, and such a chat goes
	// back as any other does.
	FreshTerminal func(ctx context.Context, conversation string, cols, rows uint16) (Process, error)
	// FreshProtocol, when set, starts a chat's child afresh on a new
	// conversation (the recipe's start, every later start on it resuming
	// it): the way back to such a chat when its fresh terminal did not
	// start, the chat started as it was, never a resume of the conversation
	// that holds nothing. Nil, and that way back resumes it.
	FreshProtocol ProtocolStart
}

// Grouped is a process that knows its process group, as its Runtime
// reported it (ext.ProcessInfo.Group): a move proves it gone (MoveStarts.Gone).
type Grouped interface{ ProcessGroup() int }

// ProcessGroup is the terminal's group.
func (p runtimeProcess) ProcessGroup() int { return p.Terminal.Process().Group }

// ProcessGroup is the child's group.
func (c pipesChild) ProcessGroup() int { return c.p.Process().Group }

func groupOf(p any) int {
	if g, ok := p.(Grouped); ok {
		return g.ProcessGroup()
	}
	return 0
}

// MoveState is where a session stands with the move after SwapWay: the way
// it runs, the way a noted move goes to and why it waits, and whether a
// move is under way.
type MoveState struct {
	Way    string `json:"way"`
	Noted  string `json:"noted,omitempty"`
	Why    string `json:"why,omitempty"`
	Moving bool   `json:"moving,omitempty"`
}

// SwapWay moves the session to the way to (WayTerminal or WayProtocol) with
// m's starts: at once when the session is at rest (the move is then under
// way when SwapWay returns, and the way message tells every viewer as it
// ends), else noted and made once it is (at the turn's end, or when what
// held it ends), its sentence saying why it waits. A press to the way the
// session runs takes a noted move back. Refused (MoveRefusal) for a crew
// member, a hosted session, an agent the server cannot move and a
// conversation not known yet; ErrMoving while a move is under way;
// ErrSessionEnded. A press of Chat before the terminal's first turn has
// ended is a fresh move when m.Fresh is set and the one admission takes it
// (opening.go: under way when SwapWay returns), refused at a startup
// question (NotAtPromptYetWords), and otherwise noted, made after the first
// reply; while the session opens in Chat it notes nothing, the opening
// moving by itself. A press of Terminal ends an opening in Chat, and
// notes nothing. A chat a fresh move began that never took a message goes
// back to a fresh terminal (m.FreshTerminal).
func (s *Local) SwapWay(to string, m MoveStarts) (MoveState, error) {
	if to != WayTerminal && to != WayProtocol {
		return MoveState{}, errors.New("session: no such way")
	}
	for look := 1; ; look++ {
		// The press's reading, taken before the session's lock: the
		// admission compares its feed count under the screen's.
		var r Reading
		if to == WayProtocol && m.Fresh != nil {
			r = s.ReadPrompt()
		}
		st, err := s.swapWay(to, m, r, look == pressLooks)
		if !errors.Is(err, errLookAgain) {
			return st, err
		}
	}
}

// pressLooks is how many readings a press of Chat before the first reply
// takes while the screen changes under each before its move is noted.
const pressLooks = 3

// errLookAgain is a press's reading the screen moved on from (swapWay).
var errLookAgain = errors.New("session: the screen changed since its reading")

// swapWay is SwapWay on the reading r; last says a reading the screen moved
// on from notes the move rather than reading again (errLookAgain).
func (s *Local) swapWay(to string, m MoveStarts, r Reading, last bool) (MoveState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The answer replaces the line the pressing window showed: the gate's
	// words stand only where they are this answer (threadgate.go).
	s.gateNoted.Store(false)
	from := s.wayLocked()
	st := MoveState{Way: from, Noted: s.noted, Why: s.notedWhy}
	beforeFirst := false
	switch {
	case s.info.Status.Ended():
		return st, ErrSessionEnded
	case s.moveDone != nil:
		st.Moving = true
		return st, ErrMoving
	case to == from:
		// Pressed away: the noted move goes; a press of Terminal ends an
		// opening in Chat, and nothing is noted for it, nor for an opening
		// that ended just before it (its note withdrawn: NoteOpeningEnd).
		told := to == WayTerminal && s.endOpeningLocked()
		if to == WayTerminal {
			s.openNoteOwed = false
		}
		if s.noted != "" {
			s.clearNotedLocked()
			told = true
		}
		if told {
			s.broadcastWayLocked()
		}
		return MoveState{Way: from}, nil
	case s.adopting:
		// A crew is being formed around the session (ReserveAdoption): a
		// press gets what a press during a move gets.
		return st, ErrMoving
	case s.info.Crew != nil:
		return st, moveRefused(CrewStaysWords)
	case s.info.Kind != KindServer:
		return st, moveRefused(HostedStaysWords)
	case to == WayProtocol && m.Protocol == nil, to == WayTerminal && m.Terminal == nil:
		return st, moveRefused(CannotMoveWords)
	case to == WayProtocol && !s.info.FirstTurn:
		// Before the first reply: a fresh move, refused, or noted (below).
		beforeFirst = true
	case to == WayTerminal && s.freshUnused && m.FreshTerminal != nil:
		// A chat a fresh move began that never took a message: its
		// conversation holds nothing to resume, and it goes back to a
		// fresh terminal (move).
	case s.info.AgentSession == nil || s.info.AgentSession.ID == "" || !s.info.AgentSession.Resumable:
		return st, moveRefused(CannotMoveWords)
	}
	if to == WayProtocol && !beforeFirst {
		// A Codex terminal on another conversation than the kept one, or
		// on one its title does not name (threadgate.go). A press before
		// the first reply is noted as a launch's is (NoteWay), the gate
		// judged as the noted move is tried (restLocked).
		if words := s.threadRefusalLocked(); words != "" {
			if hook := s.afterGateJudged.Load(); hook != nil {
				(*hook)()
			}
			// Taken down once the title names the kept conversation again
			// (noteGateWordsLocked).
			s.noteGateWordsLocked()
			return st, moveRefused(words)
		}
	}
	if beforeFirst && m.Fresh != nil && m.Fresh.Protocol != nil && m.Fresh.Terminal != nil {
		switch s.admitFreshLocked(r) {
		case admitted:
			s.lastMoveWhy = ""
			// A fresh chat says nothing in its transcript: nothing was
			// written to the terminal it leaves (noteFreshMove).
			go s.moveFresh(*m.Fresh, MovedToChatWords, false)
			return MoveState{Way: from, Moving: true}, nil
		case admitQuestion:
			return st, moveRefused(NotAtPromptYetWords)
		case admitLookAgain:
			if !last && r.ok && s.shot.Fed() != r.fed {
				return st, errLookAgain
			}
		}
	}
	if s.opens && to == WayProtocol {
		// The opening moves by itself once it may: nothing is noted
		// beside it.
		return MoveState{Way: from}, nil
	}
	if why, ok := s.atRestLocked(); !ok {
		// Noted (one at a time: a second press replaces it), made at the
		// turn's end or once what holds it ends (tryNoted).
		s.noted, s.notedWhy, s.notedStarts = to, why, m
		s.hasNoted.Store(true)
		s.broadcastWayLocked()
		return MoveState{Way: from, Noted: to, Why: why}, nil
	}
	s.beginMoveLocked()
	go s.move(from, to, m, "")
	return MoveState{Way: from, Moving: true}, nil
}

// NoteWay notes, at a launch, a move to the way to (the Launch agent
// dialog's Run as Chat, issue 1174), with m's starts. Nothing starts here:
// the session runs in its terminal (I21), and the noted move's own path
// (tryNoted) makes the move at the first moment all of design 9's conditions
// hold, judged then (atRestLocked): the agent's first reply ended, nothing
// open or held, the conversation known and resumable. Until then its
// sentence says why it waits; a press to the way the session runs takes it
// back (SwapWay). Refused (MoveRefusal) for a crew member, a hosted
// session and starts missing, as SwapWay refuses them; ErrMoving;
// ErrSessionEnded.
func (s *Local) NoteWay(to string, m MoveStarts) (MoveState, error) {
	return s.noteWay(to, m, false)
}

// ErrOpeningNoteWithdrawn is NoteOpeningEnd on a session whose opening's
// note is not owed: a press of Terminal withdrew it, or it was made.
var ErrOpeningNoteWithdrawn = errors.New("session: the opening's note was withdrawn")

// NoteOpeningEnd is NoteWay to Chat for an opening in Chat that ended
// without its chat (EndOpening, or its fresh move's fall back): the note
// the end left owed, under the lock that ends the opening and that a press
// of Terminal takes, so that a press made between the end and this call
// withdraws it (ErrOpeningNoteWithdrawn, nothing noted). Made once.
func (s *Local) NoteOpeningEnd(m MoveStarts) (MoveState, error) {
	return s.noteWay(WayProtocol, m, true)
}

// DropOpeningNote takes the note an opening's end left owed without
// making it (its starts were refused): true when one was owed.
func (s *Local) DropOpeningNote() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	owed := s.openNoteOwed
	s.openNoteOwed = false
	return owed
}

// noteWay is NoteWay; opening, NoteOpeningEnd's, made only while the note
// an opening's end left is owed, which it takes.
func (s *Local) noteWay(to string, m MoveStarts, opening bool) (MoveState, error) {
	if to != WayTerminal && to != WayProtocol {
		return MoveState{}, errors.New("session: no such way")
	}
	s.mu.Lock()
	if opening {
		if !s.openNoteOwed {
			s.mu.Unlock()
			return MoveState{Way: s.wayLocked()}, ErrOpeningNoteWithdrawn
		}
		s.openNoteOwed = false
	}
	from := s.wayLocked()
	st := MoveState{Way: from, Noted: s.noted, Why: s.notedWhy}
	var err error
	switch {
	case s.info.Status.Ended():
		err = ErrSessionEnded
	case s.moveDone != nil:
		st.Moving, err = true, ErrMoving
	case to == from:
		st = MoveState{Way: from}
	case s.info.Crew != nil:
		err = moveRefused(CrewStaysWords)
	case s.info.Kind != KindServer:
		err = moveRefused(HostedStaysWords)
	case to == WayProtocol && m.Protocol == nil, to == WayTerminal && m.Terminal == nil:
		err = moveRefused(CannotMoveWords)
	}
	if err != nil || to == from {
		s.mu.Unlock()
		return st, err
	}
	why, rest := s.atRestLocked()
	s.noted, s.notedWhy, s.notedStarts = to, why, m
	s.hasNoted.Store(true)
	s.broadcastWayLocked()
	s.mu.Unlock()
	if rest {
		s.tryNoted()
	}
	return MoveState{Way: from, Noted: to, Why: why}, nil
}

// wayLocked is Way under the lock.
func (s *Local) wayLocked() string {
	if s.way.Load() != nil {
		return WayProtocol
	}
	return WayTerminal
}

// Moving says a move between ways is under way.
func (s *Local) Moving() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.moveDone != nil
}

// Noted is the way a noted move goes to and why it waits ("" when none).
func (s *Local) Noted() (to, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.noted, s.notedWhy
}

// atRestLocked says whether the session is at rest for a move now, and if
// not, the sentence that says why the move waits. The caller holds s.mu.
// A chat: no turn under way, no message waiting to be written or for its
// acknowledgement, no permission request open, no work the agent reported
// still running. A terminal: the attention a done from a source that
// reports turns, no question open, nothing typed held, no submission under
// way. A terminal that shows neither a turn under way nor such a done says
// the move waits for the agent's next reply (AfterNextReplyWords).
func (s *Local) atRestLocked() (string, bool) {
	why, ok := s.restLocked()
	if !ok && why == MovesToChatWords && s.way.Load() == nil {
		// No turn shows under way, and no turn's end reported shows: the
		// move waits for the end of the agent's next reply.
		if att := s.info.Attention; att.State != AttentionWorking && !(att.State == AttentionDone && ReportsTurn(att.State, att.Source)) {
			why = AfterNextReplyWords
		}
	}
	if ok && s.adopting {
		// A crew being formed around the session holds every move: a noted
		// one waits for the hold to be let go (ReserveAdoption).
		if s.way.Load() != nil {
			return MovesToTerminalWords, false
		}
		return MovesToChatWords, false
	}
	return why, ok
}

// restLocked is atRestLocked but for a crew's hold. The caller holds s.mu.
func (s *Local) restLocked() (string, bool) {
	if p := s.way.Load(); p != nil {
		switch {
		case len(p.perms) > 0 || p.requests > 0:
			// A request open, waiting for its call or on its way back: no
			// move while any is (design 9).
			return RequestWaitsWords, false
		case !p.isReady || p.restarting || p.stopping || p.restartAtEnd || p.busyLocked() || len(p.queue) > 0:
			return MovesToTerminalWords, false
		case p.background:
			return BackgroundWords, false
		}
		return "", true
	}
	// A move to Chat, judged again at the moment of the move (design 9):
	// one noted at the launch (NoteWay) waits for the first reply's end
	// and for the launch's first message to be typed, and every noted one
	// for a session that became a crew member meanwhile or whose
	// conversation is not known and resumable yet.
	att := s.info.Attention
	as := s.info.AgentSession
	switch {
	case s.info.Crew != nil:
		return CrewStaysWords, false
	case !s.info.FirstTurn || s.info.FirstMessage == "waiting":
		return AfterFirstReplyWords, false
	case att.State == AttentionNeedsInput:
		return RequestWaitsWords, false
	case att.State != AttentionDone || !ReportsTurn(att.State, att.Source) || s.held != nil || len(s.submitting) > 0:
		return MovesToChatWords, false
	case as == nil || as.ID == "" || !as.Resumable:
		return CannotMoveWords, false
	}
	// A Codex terminal waits while its title names another conversation
	// than the kept one, or none (threadgate.go).
	if words := s.threadRefusalLocked(); words != "" {
		return words, false
	}
	return "", true
}

// clearNotedLocked forgets the noted move. The caller holds s.mu.
func (s *Local) clearNotedLocked() {
	s.noted, s.notedWhy, s.notedStarts = "", "", MoveStarts{}
	s.hasNoted.Store(false)
}

// beginMoveLocked marks the session moving and tells every viewer so
// (Way.Moving), whatever began the move: a press, a noted move made at
// last, a crew member's move, a chat going back by itself. The noted move
// goes as the move begins: a noted move is never beside one under way, and
// only the move's end puts a note back (finishMove). Until the way message
// at the move's end, a window sends the session no size and no keys. The
// caller holds s.mu.
func (s *Local) beginMoveLocked() {
	s.commitMoveLocked()
	s.announceMoveLocked()
}

// commitMoveLocked marks the session moving, the commitment alone: the
// state checked under the locks of a fresh move's admission
// (admitFreshLocked), nothing called out. The caller holds s.mu.
func (s *Local) commitMoveLocked() {
	s.moveDone = make(chan struct{})
	s.moveNote = nil
}

// announceMoveLocked is the rest of a move's beginning, after the
// commitment (outside the screen's lock in an admission): the noted move
// gone, the program's word back to rest let go, every viewer told. The
// caller holds s.mu.
func (s *Local) announceMoveLocked() {
	s.clearNotedLocked()
	s.dropRestLocked()
	s.broadcastWayLocked()
}

// moveStandingLocked is what the welcome and every way message say of the
// moves: the noted move and whether one is under way, never both
// (docs/protocol.md). No path makes both hold (beginMoveLocked clears the
// note, finishMove puts one back as it marks the move over); were both
// ever to, the move under way is said alone, and the fault logged. The
// caller holds s.mu.
func (s *Local) moveStandingLocked() (noted string, moving bool) {
	noted, moving = s.noted, s.moveDone != nil
	if moving && noted != "" {
		s.log.Error("a noted move beside a move under way; the move under way is told", "noted", noted)
		noted = ""
	}
	return noted, moving
}

// wayFrameLocked is the way message as the session stands, expands its
// word to the operator's own chat connection (Way.Expands). The caller
// holds s.mu.
func (s *Local) wayFrameLocked(why string, expands, noMessage bool) []byte {
	noted, moving := s.moveStandingLocked()
	m := proto.Way{Way: s.wayLocked(), Noted: noted, Expands: expands, NoMessage: noMessage, Moving: moving}
	m.Opens, m.OpensShown = s.openingLocked()
	m.Fresh = s.freshLocked()
	if p := s.way.Load(); p != nil {
		m.Protocol = p.name
	}
	if noted != "" {
		why = s.notedWhy
	}
	m.Why = cutAt(CleanMessage(why), proto.MaxWayWhy)
	f, err := proto.EncodeWay(m)
	if err != nil {
		m.Protocol, m.Why = "", ""
		f, _ = proto.EncodeWay(m)
	}
	return f
}

// broadcastWayLocked tells every viewer the way and the noted move. The
// caller holds s.mu.
func (s *Local) broadcastWayLocked() { s.sendWayLocked("") }

// standingChangedLocked tells every viewer of a chat its way again after
// the session's standing changed (a crew formed around it): the way
// message's expand as it now is, to each connection. The caller holds s.mu.
func (s *Local) standingChangedLocked() { s.sendWayLocked("") }

// sendWayLocked tells every viewer the way, the noted move and why, and,
// on a chat whose driver has a mark, the operator's own chat connection
// alone that its typed line goes for the agent to expand (Way.Expands,
// I19): said again after a move, so its page never stands in with a word
// of its own; on a chat, that connection is sent the agent's commands
// after it. On a chat whose driver takes the operator's own lines alone,
// every other connection is told its lines cannot reach it (Way.NoMessage,
// by refusesAsNotOwnLocked). The caller holds s.mu.
func (s *Local) sendWayLocked(why string) {
	// A way message replaces the line every window shows: the gate's words
	// stand no longer, unless this one says them (finishMove).
	s.gateNoted.Store(false)
	// What every viewer now holds of the fresh fact (retellFreshLocked).
	s.freshTold.Store(s.freshLocked())
	plain := s.wayFrameLocked(why, false, false)
	p := s.way.Load()
	if p == nil {
		s.hub.Broadcast(plain)
		return
	}
	own := s.wayFrameLocked(why, p.verbatim, false)
	var refused []byte
	if p.operatorOnly {
		refused = s.wayFrameLocked(why, false, true)
	}
	// The agent's own commands follow the way to a chat, to the operator's
	// own chat connection alone (commands.go); not while a move is under
	// way, whose end says the way again (a chat being left keeps nothing
	// for a page to show).
	var commands []byte
	if s.moveDone == nil && !s.info.Status.Ended() {
		commands = s.commandsFrameLocked(p)
	}
	s.hub.Each(func(sub *Subscription) {
		switch {
		case s.operatorChatLocked(sub):
			sub.send(own)
			if commands != nil {
				sub.send(commands)
			}
		case s.refusesAsNotOwnLocked(p, sub, false):
			sub.send(refused)
		default:
			sub.send(plain)
		}
	})
}

// tryNoted makes the noted move once the session is at rest, or tells
// viewers the new reason it waits: called after the events that may end
// what holds it (a turn's end, a done, a request closed, work ended).
func (s *Local) tryNoted() {
	if !s.hasNoted.Load() {
		return
	}
	s.mu.Lock()
	if s.noted == "" || s.moveDone != nil || s.info.Status.Ended() {
		s.mu.Unlock()
		return
	}
	why, ok := s.atRestLocked()
	if !ok {
		if why != s.notedWhy {
			s.notedWhy = why
			s.broadcastWayLocked()
		}
		s.mu.Unlock()
		return
	}
	from, to, m := s.wayLocked(), s.noted, s.notedStarts
	note := &keptNote{to: to, why: s.notedWhy, m: m}
	s.beginMoveLocked()
	// Put back if the gate refuses the move before the terminal's stop
	// (keepNoteLocked).
	s.moveNote = note
	s.mu.Unlock()
	go s.move(from, to, m, "")
}

// move is the move itself, on a goroutine of its own, the session marked
// moving: the old process stopped and proven gone with its group, the
// conversation read as it stands, the other way started on it; a start
// that fails has its child's group proven gone too and goes back the way
// it came, once; both failing end the session with both failures' words.
// cause, when set, is why the move was made (a chat whose agent is not
// signed in going back to its terminal): the way message's sentence. A
// Stop cancels what the move waits on (moveCancel) and nothing is started
// after it: the session ends stopped.
func (s *Local) move(from, to string, m MoveStarts, cause string) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.moveCancel = cancel
	if s.stopRequested {
		cancel()
	}
	// A chat a fresh move began that never took a message goes back to a
	// fresh terminal: its conversation holds nothing to resume. Judged as
	// the move begins, nothing accepted meanwhile (the session moves); a
	// chat left is no longer unused, whatever comes after.
	freshBack := from == WayProtocol && to == WayTerminal && s.freshUnused && m.FreshTerminal != nil
	if from == WayProtocol {
		s.freshUnused = false
	}
	s.mu.Unlock()
	why := cause
	// refused: the gate's words when it refused the move before the
	// terminal's stop; a noted move's note is put back as the move ends.
	refused := ""
	defer func() {
		cancel()
		s.finishMove(why, refused)
	}()
	stopped := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.stopRequested
	}
	// endStopped ends a move a Stop cut short: nothing more starts.
	endStopped := func() { s.markEnded(StatusStopped) }
	if hook := s.beforeGateLook.Load(); hook != nil && from == WayTerminal {
		(*hook)()
	}
	group, err := s.stopForMove(ctx, from)
	var gate *gateRefusal
	if errors.As(err, &gate) {
		// The gate's look before the stop refused it: the terminal is as it
		// was, and a noted move keeps its note (finishMove).
		why, refused = gate.words, gate.words
		if hook := s.afterGateRefused.Load(); hook != nil {
			(*hook)()
		}
		return
	}
	if err == nil {
		err = s.proveGone(ctx, m, group)
	}
	if s.isEnded() {
		// The process ended by itself meanwhile, or the session was
		// stopped: nothing starts.
		return
	}
	if stopped() {
		endStopped()
		return
	}
	if err != nil {
		s.log.Warn("a move's old process was not proven gone", "err", err)
		s.endMove(OldNotGoneWords, "")
		return
	}
	if m.AfterOldExit != nil {
		m.AfterOldExit()
	}
	if stopped() {
		endStopped()
		return
	}
	tm, kept := m, (*AgentSession)(nil)
	if freshBack {
		kept = s.conversation()
		s.freshConversation()
		tm.Terminal = m.FreshTerminal
	}
	left, err := s.startWay(ctx, to, tm, freshBack, cause)
	if err == nil {
		if to == WayProtocol {
			// Kept for the way back the chat may take by itself (a
			// signed-out agent, readProtocol).
			s.mu.Lock()
			s.movedWith = m
			s.mu.Unlock()
		}
		if freshBack {
			// A chat that never took a message, gone back to a terminal
			// started afresh: nothing of the chat is left to tell of, so the
			// transcript says nothing; the activity says the move.
			s.Record(ActivityEntry{Type: ActivityStatus, Message: MovedToTerminalWords})
			return
		}
		s.moved(to, cause)
		return
	}
	if stopped() {
		endStopped()
		return
	}
	first := moveWords(m, to, err)
	s.log.Warn("a move's start failed; going back", "to", to, "err", err)
	// The child of the start that failed is proven gone as the old one was
	// (I1): the way back starts on the same conversation.
	if gerr := s.proveGone(ctx, m, left); gerr != nil {
		s.log.Warn("a failed start's child was not proven gone", "err", gerr)
		if stopped() {
			endStopped()
			return
		}
		s.endMove(first, OldNotGoneWords)
		return
	}
	if stopped() {
		endStopped()
		return
	}
	back, backFresh := m, false
	switch {
	case freshBack && m.FreshProtocol != nil:
		// The chat's conversation holds nothing: the way back starts the
		// chat afresh, as it was started, on a new conversation, never a
		// resume of the one that holds nothing; and it is unused still.
		s.freshConversation()
		back.Protocol, backFresh = m.FreshProtocol, true
	case freshBack:
		// The way back is the chat's own conversation.
		s.setConversation(kept)
	}
	if _, err := s.startWay(ctx, from, back, false, first); err != nil {
		s.log.Warn("the way back did not start either", "to", from, "err", err)
		if stopped() {
			endStopped()
			return
		}
		s.endMove(first, moveWords(m, from, err))
		return
	}
	if backFresh {
		// Back in a chat no message has reached: the next press of
		// Terminal takes the fresh way again (before the move's end, while
		// nothing can be appended). The starts it was made again with are
		// the chat's from now on, for every later way back of it (the one
		// it takes by itself among them): its terminal resumes it, by the
		// conversation it was made on.
		s.mu.Lock()
		s.freshUnused = true
		s.movedWith = back
		s.mu.Unlock()
	}
	why = first
	s.moved(from, first)
}

// finishMove ends the move under way, on every path out of it, a move
// that ended the session (a Stop, an old process not proven gone, both
// starts failing) and a crew member's fresh move among them: the session
// is marked moving no more and every viewer is told so once, by the way
// message without moving (after the session's ended status when the move
// ended it), before what waits for the move's end is let go; a terminal
// the move started told every viewer its way already, moving, before its
// first output (startWay). why is the
// way message's sentence for a session still running (a move that went
// back, the gate's refusal), kept for the member's move (lastMoveWhy).
// refused, when set, is the gate's words for a move it refused before the
// terminal's stop: a noted move's note is put back in the same hold that
// marks the move over (keepNoteLocked), so that no welcome and no way
// message says it beside moving, and the move is tried again once it has
// unwound, whatever the title said meanwhile.
func (s *Local) finishMove(why, refused string) {
	if seam := s.beforeMoveEnd.Load(); seam != nil {
		(*seam)()
	}
	s.mu.Lock()
	done := s.moveDone
	retry := refused != "" && s.keepNoteLocked(refused)
	s.moveDone, s.moveCancel, s.moveNote = nil, nil, nil
	// A fresh move's write gate opens again with its end (admitFreshLocked).
	s.writeGate.open()
	// A move's end ends an opening in Chat, whichever way it went: a chat,
	// or a terminal again (its fresh start failed), which owes the note of
	// a launch as Chat (NoteOpeningEnd) from this moment.
	if s.endOpeningLocked() && s.way.Load() == nil && !s.info.Status.Ended() {
		s.openNoteOwed = true
	}
	if s.info.Status.Ended() {
		// The session's end says why (its activity and transcript).
		why = ""
	} else {
		s.lastMoveWhy = why
	}
	s.sendWayLocked(why)
	if refused != "" && !retry && !s.info.Status.Ended() {
		// A pressed move the gate refused says its words as the way
		// message's why: taken down once the title names the kept
		// conversation again, also where it did before this hold
		// (noteGateWordsLocked).
		s.noteGateWordsLocked()
	}
	p := s.way.Load()
	s.mu.Unlock()
	if done != nil {
		close(done)
	}
	if p != nil {
		// What the chat refused while it moved is sent again by its
		// senders; the sender looks once more.
		p.wake()
	}
	s.notifyChange()
	if retry {
		s.tryNoted()
	}
}

// MoveEndWords is the words of a move neither way of which started, which
// ended the session (endMove): both failures'; "" for any other session.
func (s *Local) MoveEndWords() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.endedByMove
}

// noteMoveWhy keeps why for the member's move (lastMoveWhy).
func (s *Local) noteMoveWhy(why string) {
	s.mu.Lock()
	s.lastMoveWhy = why
	s.mu.Unlock()
}

// proveGone proves a stopped process's group gone (MoveStarts.Gone), within
// the move's bound; a group of 0 is none to prove.
func (s *Local) proveGone(ctx context.Context, m MoveStarts, group int) error {
	if group <= 0 {
		return nil
	}
	if m.Gone == nil {
		return errors.New("session: nothing proves the old process's group gone")
	}
	gctx, cancel := context.WithTimeout(ctx, moveGroupWait)
	defer cancel()
	return m.Gone(gctx, group)
}

// moveWords is a failed start's sentence.
func moveWords(m MoveStarts, to string, err error) string {
	if m.Words != nil {
		if w := m.Words(err); w != "" {
			return w
		}
	}
	if to == WayProtocol {
		return ChatNotStartedWords
	}
	return TermNotStartedWords
}

// stopForMove stops the way the session runs for a move and waits for its
// process's exit and its output's end; it returns the process's group, to
// be proven gone. Called with no lock held: a stop that hangs holds no
// request and no lock.
func (s *Local) stopForMove(mctx context.Context, from string) (int, error) {
	ctx, cancel := context.WithTimeout(mctx, s.opts.StopGrace+ext.StopKillWait)
	defer cancel()
	if from == WayProtocol {
		return s.leaveProtocol(ctx)
	}
	s.mu.Lock()
	// The gate's second look (threadgate.go): a title read since the move
	// began that names another conversation, or none, leaves the terminal
	// untouched.
	if words := s.threadRefusalLocked(); words != "" {
		s.mu.Unlock()
		return 0, &gateRefusal{words: words}
	}
	// The pump of the terminal stopped here finds a later terminal and
	// does not end the session.
	s.termGen.Add(1)
	old := s.term.get()
	done := s.pumpDone.Load()
	s.mu.Unlock()
	for _, w := range []*PatternWatcher{s.pattern, s.trust, s.asked, s.shot} {
		if w != nil {
			w.Stop()
		}
	}
	err := old.Stop(ctx, s.opts.StopGrace)
	select {
	case <-old.Done():
	case <-ctx.Done():
		return 0, errors.New("session: the terminal's process did not exit")
	}
	if done != nil {
		select {
		case <-*done:
		case <-time.After(moveStopWait):
			return 0, errors.New("session: the terminal's output did not end")
		}
	}
	_ = err
	// The terminal's process has ended: its title names nothing now.
	s.threadPrefix.Store(nil)
	return groupOf(old), nil
}

// leaveProtocol stops a chat's child for a move: its input closed, then
// Stop; its read waited for to its end. Nothing it sends from then on is
// applied, and its end is not the session's.
func (s *Local) leaveProtocol(ctx context.Context) (int, error) {
	s.mu.Lock()
	p := s.way.Load()
	if p == nil {
		s.mu.Unlock()
		return 0, nil
	}
	p.gen++
	p.stopping = true
	child, d, readDone := p.child, p.driver, p.readDone
	for _, t := range p.texts {
		if t.timer != nil {
			t.timer.Stop()
		}
	}
	// Nothing waits on the way that is left: a message queued or written
	// and not yet acknowledged (one that came as the move began) is told
	// the session is moving, its claim on a question let go, and none of
	// it is written to the child that ends. One already written says so in
	// its result (Written): the agent may have it, and a viewer's submit
	// word tells its sender so (SubmitWord).
	var out applied
	out.event = "left"
	pending := append([]*queuedMessage(nil), p.queue...)
	if p.inflight != nil {
		pending = append(pending, p.inflight)
	}
	p.queue, p.inflight = nil, nil
	for _, q := range pending {
		if q.timer != nil {
			q.timer.Stop()
		}
		written := q.state == PromptWritten
		state := PromptWithdrawn
		if written {
			state = PromptUnconfirmed
		}
		q.state = state
		s.reviseLocked(q.seq, func(e *TranscriptEntry) { e.State = state }, &out)
		if q.claim != 0 {
			out.release = append(out.release, questionClaim{id: q.sub.Question, token: q.claim})
		}
		out.finish(q, SubmitResult{Written: written}, ErrMoving)
	}
	s.mu.Unlock()
	s.sendApplied(out)
	_ = d.CloseInput()
	_ = child.Stop(ctx, s.opts.StopGrace)
	select {
	case <-child.Done():
	case <-ctx.Done():
		return 0, errors.New("session: the chat's child did not exit")
	}
	select {
	case <-readDone:
	case <-time.After(moveStopWait):
		return 0, errors.New("session: the chat's output did not end")
	}
	p.cancel()
	return groupOf(child), nil
}

// startWay starts the way to on the conversation as it stands now, within
// the move's ctx (a Stop cancels it). A chat's start that failed answers its
// child's group, to be proven gone before the way back. fresh, for a
// terminal, starts its startup watch again (a crew member's terminal
// started afresh: MoveFresh). A terminal's start tells every viewer the way
// with why (the way message's sentence) before the terminal's first output.
func (s *Local) startWay(mctx context.Context, to string, m MoveStarts, fresh bool, why string) (int, error) {
	s.mu.Lock()
	conv := ""
	if s.info.AgentSession != nil {
		conv = s.info.AgentSession.ID
	}
	s.mu.Unlock()
	readyCap := protocolReadyCap
	if m.ReadyCap > 0 {
		readyCap = m.ReadyCap
	}
	ctx, cancel := context.WithTimeout(mctx, readyCap)
	defer cancel()
	if to == WayProtocol {
		s.mu.Lock()
		if p := s.way.Load(); p != nil {
			// The chat's child the session came from is gone: its way is
			// left behind before another is entered.
			s.way.Store(nil)
		}
		s.mu.Unlock()
		return s.enterProtocolGroup(ctx, m.Protocol)
	}
	// A terminal still running (one a test left quiet as it entered the
	// protocol way) is stopped first: one pump, one writer.
	if done := s.pumpDone.Load(); done != nil {
		select {
		case <-*done:
		default:
			s.termGen.Add(1)
			_ = s.term.get().Stop(ctx, s.opts.StopGrace)
			select {
			case <-*done:
			case <-ctx.Done():
				return 0, errors.New("session: the terminal before did not end")
			}
		}
	}
	s.mu.Lock()
	cols, rows := s.info.Cols, s.info.Rows
	s.mu.Unlock()
	term, err := m.Terminal(ctx, conv, cols, rows)
	if err != nil {
		return 0, err
	}
	// The new terminal's model, made off the locks (vt.go), takes the old
	// one's place under both.
	var vt *xterm.Terminal
	if s.hasModel {
		vt = s.newModel(cols, rows)
	}
	s.lockVT()
	s.mu.Lock()
	if s.info.Status.Ended() || s.stopRequested {
		// Stopped while it started: the session never runs it.
		s.mu.Unlock()
		s.unlockVT()
		_ = term.Stop(context.Background(), s.opts.StopGrace)
		return groupOf(term), ErrSessionEnded
	}
	s.renewTerminalLocked()
	s.renewModelLocked(vt)
	if fresh {
		// A terminal started afresh asks its startup questions again: the
		// watch of them starts over, with no memory of what the terminal
		// before answered, so that a question asked afresh is held afresh.
		if s.trust != nil {
			s.trust.Renew(int(s.info.Cols), int(s.info.Rows))
		}
		s.startupAnswered, s.startupAnsweredAt = false, 0
		s.startupAnsweredWords, s.startupAnsweredFed, s.startupAnsweredQ = "", 0, nil
		s.heldAnswer = heldStartup{}
	}
	s.way.Store(nil)
	// Every viewer is told the way before the new terminal's first output,
	// in the hold that renews the model: a window draws that output on a
	// terminal begun anew.
	s.sendWayLocked(why)
	s.startTerminal(term)
	s.mu.Unlock()
	s.unlockVT()
	return 0, nil
}

// renewTerminalLocked gives a terminal started again its ring and screens
// empty, its watchers watching again, and its prompt box's model empty
// (inputBox). The caller holds s.mu; the old
// terminal's pump has returned.
func (s *Local) renewTerminalLocked() {
	s.ring.Reset()
	// Nothing has been written to the new terminal, and no turn has begun
	// in it unless its conversation's had (fresh.go): a first write's
	// telling made for the terminal before is dropped.
	s.renewWritten()
	s.turnLatched = s.turnBegunLocked()
	s.freshGen.Add(1)
	// The program's word back to rest was the old terminal's.
	s.dropRestLocked()
	cols, rows := int(s.info.Cols), int(s.info.Rows)
	for _, w := range []*PatternWatcher{s.pattern, s.asked, s.shot} {
		if w != nil {
			w.Renew(cols, rows)
		}
	}
	s.scanner = Scanner{}
	s.threadScan = Scanner{}
	s.scanBegun = 0
	s.paste.state.Store(0)
	s.paste.tail = nil
	s.lastOutput = time.Time{}
	// The new terminal's agent begins with its prompt box empty, and a line
	// typed after text in the old one's box holds the turn no longer.
	s.box.renew()
	if s.holdEdit {
		if s.holdPending {
			s.holdPending = false
			s.releaseStrandedLocked()
		}
		s.holdEdit = false
		if s.held != nil {
			close(s.held)
			s.held = nil
		}
	}
}

// moved says the move to to is made: the boundary's notice in the
// transcript, the activity's line, and (from defer in move) the way
// message; why, when set, is the sentence of a move that went back.
func (s *Local) moved(to, why string) {
	var out applied
	out.event = "moved"
	// Sent to every viewer as it is made, after a move to the terminal too:
	// a page that stays attached has it live, as a read of the transcript.
	out.anyWay = true
	s.mu.Lock()
	words := MovedToTerminalWords
	if to == WayProtocol {
		words = MovedToChatWords
	}
	turns := uint32(0)
	if p := s.way.Load(); p != nil {
		turns = p.turns
	}
	s.addEntryLocked(TranscriptEntry{Kind: EntryNotice, Turn: turns, Code: noticeMoved, Words: words}, &out)
	if why != "" {
		s.addEntryLocked(TranscriptEntry{Kind: EntryNotice, Turn: turns, Code: noticeMoveFailed, Words: cutAt(CleanMessage(why), MaxNoticeWords)}, &out)
	}
	s.mu.Unlock()
	s.sendApplied(out)
	line := words
	if why != "" {
		line = why + " " + words
	}
	s.Record(ActivityEntry{Type: ActivityStatus, Message: line})
}

// endMove ends the session after a move neither way could start: both
// failures' words in its activity and its transcript. The conversation
// stays resumable with Resume.
func (s *Local) endMove(first, second string) {
	words := first
	if second != "" {
		words = first + " " + second
	}
	s.noteMoveWhy(words)
	s.mu.Lock()
	s.endedByMove = words
	s.mu.Unlock()
	var out applied
	out.event = "move_failed"
	s.mu.Lock()
	s.addEntryLocked(TranscriptEntry{Kind: EntryNotice, Code: noticeMoveFailed, Words: cutAt(CleanMessage(words), MaxNoticeWords)}, &out)
	s.mu.Unlock()
	s.sendApplied(out)
	s.Record(ActivityEntry{Type: ActivityStatus, Message: words})
	s.markEnded(StatusExited)
}

// GroupGone proves the native process group group ended: nothing left in
// it that can run, what the old process left there sent SIGKILL once
// (proc.GroupGone, the runner's: the session signals no process itself).
func GroupGone(ctx context.Context, group int) error { return proc.GroupGone(ctx, group) }
