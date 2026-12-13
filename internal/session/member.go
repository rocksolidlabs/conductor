package session

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
)

// A crew member's move to its chat (docs/plans/chat-or-terminal.md, design
// 14): a member of a Chat run starts in its terminal, as every session
// does, and a person answers its folder's trust there. Once its terminal
// shows the agent's own prompt with nothing typed into it, the engine moves
// it: a fresh launch to a chat that starts a new conversation (MoveFresh),
// a launch that resumed a conversation to a chat on that conversation
// (MoveResumed, design 9's move). Both are the engine's alone: no route
// reaches them. Both are refused unless nothing was typed, and the session
// stays in its running terminal then.

// The member's move's words where the plan gives the run's log its own.
const (
	// TypedFirstWords refuses a member's move once a line was submitted to
	// the session, a person's keys reached its prompt, or a turn was
	// reported.
	TypedFirstWords = "A person typed in it first."
	// NotAtPromptYetWords refuses a member's move while its screen is not the
	// agent's prompt by its shape, or a question shows.
	NotAtPromptYetWords = "Its terminal does not show the agent's prompt."
	// MemberMovedWords is the notice of a member's move to its chat.
	MemberMovedWords = "Runs as a chat for its run."
)

// ErrMoveFellBack is a member's move whose chat did not start, or was not
// ready within its bound: the session runs in a terminal again (a fresh
// one for MoveFresh, the conversation's for MoveResumed), its words in
// MoveFellBack.
var ErrMoveFellBack = errors.New("session: the chat did not start; the session runs in its terminal")

// ErrMoveEnded is a member's move neither way of which could start: the
// session ended, both failures' words in MoveEnded.
var ErrMoveEnded = errors.New("session: neither the chat nor the terminal started; the session ended")

// MoveFellBack is ErrMoveFellBack with the failure's words.
type MoveFellBack struct{ Words string }

func (e *MoveFellBack) Error() string        { return e.Words }
func (e *MoveFellBack) Is(target error) bool { return target == ErrMoveFellBack }

// MoveEnded is ErrMoveEnded with both failures' words.
type MoveEnded struct{ Words string }

func (e *MoveEnded) Error() string        { return e.Words }
func (e *MoveEnded) Is(target error) bool { return target == ErrMoveEnded }

// AtPrompt says the terminal's screen, read whole and uncut, is the agent's
// prompt by its shape (Options.PromptShape) with no dialog's numbered
// choice on it: atPrompt, the reading every line Conductor types is judged
// by. It is false for an agent with no prompt shape, and for a session that
// runs as a chat: the sign is positive, never a dialog's words absent.
func (s *Local) AtPrompt() bool {
	if s.way.Load() != nil || s.opts.PromptShape == nil {
		return false
	}
	return s.atPrompt()
}

// MoveFresh moves a crew member's session launched to run as a chat
// (Options.MemberWay WayProtocol) that resumed no conversation from its
// terminal to a chat that starts a new one, and returns once the move has
// ended: nil once it runs as a chat. It is refused (MoveRefusal, nothing
// stopped) unless the session is such a member's, not ended and not
// moving, its screen is the agent's prompt (AtPrompt) with no question
// showing, and nothing was typed: no line submitted to it, no text of a
// person's written into its terminal since its start, whatever the screen
// showed, no turn reported, and its box showing no tracked input on the
// reading the move is judged by (boxShowsTracked). A startup question's answer, through its
// choices or by keys while it shows, and keys that only answer or move
// within a dialog (digits, arrows, Enter, Escape, Space, Tab), leave it
// allowed. A person's key that comes once the move has begun is refused
// (ErrMoving), never written into the terminal it stops. The terminal is stopped and its group proven
// gone; the chat's child is started on a new conversation id (m.Protocol,
// given that id: the recipe's start, never --resume), which becomes
// Info.AgentSession; the terminal's own id is never resumed. A chat that
// does not start, or is not ready within m.ReadyCap (protocolReadyCap),
// has its child proven gone and a terminal started afresh on another new
// id (m.Terminal, given it), its startup watch watching again
// (ErrMoveFellBack); both failing end the session with both failures'
// words (ErrMoveEnded). The engine's alone: no route calls it.
func (s *Local) MoveFresh(m MoveStarts) error { return s.moveMember(m, true) }

// MoveResumed is design 9's move for a crew member's session launched to
// run as a chat that resumed a conversation (Options.MemberResumes): at
// its prompt with nothing typed, the conversation it resumed standing for
// a first turn that ended, to a chat on that conversation; a chat that
// does not start goes back to its terminal on the same conversation
// (ErrMoveFellBack). Refused as MoveFresh is, and for a conversation not
// known. The engine's alone.
func (s *Local) MoveResumed(m MoveStarts) error { return s.moveMember(m, false) }

// moveMember is MoveFresh (fresh) and MoveResumed.
func (s *Local) moveMember(m MoveStarts, fresh bool) error {
	// One reading of the screen judges the move: the agent's prompt, and
	// whether its box shows tracked input on that same frame, which refuses
	// the move as text typed first does (boxShowsTracked).
	at, occupied := s.promptReading()
	s.mu.Lock()
	var refused error
	switch {
	case s.info.Status.Ended():
		refused = ErrSessionEnded
	case s.moveDone != nil, s.adopting:
		refused = ErrMoving
	case s.info.Crew == nil || s.info.Kind != KindServer || s.opts.MemberWay != WayProtocol || s.opts.MemberResumes == fresh || s.way.Load() != nil:
		refused = moveRefused(CannotMoveWords)
	case m.Protocol == nil || m.Terminal == nil:
		refused = moveRefused(CannotMoveWords)
	case s.submitted.Load() || s.typedText.Load() || occupied || s.held != nil || len(s.submitting) > 0 || fresh && s.turnBegunLocked():
		refused = moveRefused(TypedFirstWords)
	case !at || s.info.Attention.State == AttentionNeedsInput:
		refused = moveRefused(NotAtPromptYetWords)
	case !fresh && (s.info.AgentSession == nil || s.info.AgentSession.ID == ""):
		refused = moveRefused(CannotMoveWords)
	}
	if refused != nil {
		s.mu.Unlock()
		return refused
	}
	s.beginMoveLocked()
	s.lastMoveWhy = ""
	done := s.moveDone
	s.mu.Unlock()
	if fresh {
		go s.moveFresh(m, MemberMovedWords, true)
	} else {
		go s.move(WayTerminal, WayProtocol, m, "")
	}
	<-done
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

// moveFresh is a fresh move (a member's MoveFresh, an opening's OpenFresh,
// a person's press of Chat before the first reply), on a goroutine of its
// own, the session marked moving: the terminal stopped and proven gone with
// its group, the chat's child started on a new conversation, unused until a
// message is appended to its queue (freshUnused), the move's words for the
// activity (none for "") and, with notice, as the chat's notice too
// (noteFreshMove); a start that fails has its child's group
// proven gone too and a terminal started afresh on another new
// conversation; both failing end the session with both failures' words. A
// Stop cancels what it waits on, and nothing starts after it.
func (s *Local) moveFresh(m MoveStarts, words string, notice bool) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.moveCancel = cancel
	if s.stopRequested {
		cancel()
	}
	s.mu.Unlock()
	why := ""
	defer func() {
		cancel()
		s.finishMove(why, "")
	}()
	stopped := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.stopRequested
	}
	endStopped := func() { s.markEnded(StatusStopped) }
	group, err := s.stopForMove(ctx, WayTerminal)
	if err == nil {
		err = s.proveGone(ctx, m, group)
	}
	if s.isEnded() {
		return
	}
	if stopped() {
		endStopped()
		return
	}
	if err != nil {
		s.log.Warn("a member's terminal was not proven gone", "err", err)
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
	s.freshConversation()
	left, err := s.startWay(ctx, WayProtocol, m, false, "")
	if err == nil {
		s.mu.Lock()
		s.movedWith = m
		s.freshUnused = true
		s.mu.Unlock()
		s.noteFreshMove(words, notice)
		return
	}
	if stopped() {
		endStopped()
		return
	}
	first := moveWords(m, WayProtocol, err)
	s.log.Warn("a member's chat did not start; its terminal is started afresh", "err", err)
	if gerr := s.proveGone(ctx, m, left); gerr != nil {
		s.log.Warn("a failed chat's child was not proven gone", "err", gerr)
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
	// No conversation exists to resume: a terminal started afresh on a new
	// one, its startup watch watching again.
	s.freshConversation()
	if _, err := s.startWay(ctx, WayTerminal, m, true, first); err != nil {
		s.log.Warn("a member's terminal did not start afresh either", "err", err)
		if stopped() {
			endStopped()
			return
		}
		s.endMove(first, moveWords(m, WayTerminal, err))
		return
	}
	why = first
	s.moved(WayTerminal, first)
}

// turnBegunLocked says a fresh member's terminal's conversation has had a
// turn: one that ended (Info.FirstTurn, a done from a source that reports
// turns), or one begun (its agent's hook reporting the prompt submitted,
// which marks its conversation resumable; a fresh member's starts
// unresumable, set by Conductor). Keys that are only a dialog's (a digit
// and Enter typed while the agent loads) mark nothing as typed, yet may
// become its first message: the move would end that turn and drop the
// line. The caller holds s.mu.
func (s *Local) turnBegunLocked() bool {
	return s.info.FirstTurn || s.info.AgentSession != nil && s.info.AgentSession.Resumable
}

// dialogKeys reports whether keys, as keysWritten read them, are only keys
// that answer or move within a dialog: digits, the arrows, Shift+Tab,
// Enter, Escape, Space and Tab. Anything else, a paste among it, is text a
// person typed. None at all is no dialog's key.
func dialogKeys(keys [][]byte) bool {
	if len(keys) == 0 {
		return false
	}
	for _, k := range keys {
		switch string(k) {
		case "\r", "\x1b", " ", "\t",
			"\x1b[A", "\x1b[B", "\x1b[C", "\x1b[D", "\x1bOA", "\x1bOB", "\x1bOC", "\x1bOD", "\x1b[Z":
			continue
		}
		if len(k) == 1 && k[0] >= '0' && k[0] <= '9' {
			continue
		}
		return false
	}
	return true
}

// freshConversation gives the session a new conversation id, which the
// next start takes (startWay reads Info.AgentSession): chosen by Conductor,
// not yet resumable.
func (s *Local) freshConversation() {
	id := newConversationID()
	s.mu.Lock()
	s.info.AgentSession = &AgentSession{ID: id, Source: AgentSessionSet}
	s.mu.Unlock()
}

// noteFreshMove says a fresh move is made, in words: the activity's line
// ("Runs as a chat for its run." for a member, MovedToChatWords for a
// person's press) and, with notice, the boundary's notice in the transcript
// (a member's: its run's). A person's fresh chat begins empty: nothing was
// written to the terminal it left, so it holds no earlier messages and
// nothing was running there (a press, notice false); nothing at all for ""
// (an opening in Chat).
func (s *Local) noteFreshMove(words string, notice bool) {
	if words == "" {
		return
	}
	if notice {
		var out applied
		out.event = "moved"
		s.mu.Lock()
		s.addEntryLocked(TranscriptEntry{Kind: EntryNotice, Code: noticeMoved, Words: words}, &out)
		s.mu.Unlock()
		s.sendApplied(out)
	}
	s.Record(ActivityEntry{Type: ActivityStatus, Message: words})
}

// conversation is the session's conversation as it stands (a copy), nil
// for none.
func (s *Local) conversation() *AgentSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.info.AgentSession == nil {
		return nil
	}
	as := *s.info.AgentSession
	return &as
}

// setConversation puts back a conversation conversation took.
func (s *Local) setConversation(as *AgentSession) {
	s.mu.Lock()
	s.info.AgentSession = as
	s.noteTurnBegunLocked()
	s.mu.Unlock()
}

// newConversationID is a new agent conversation id: a random UUID, the
// shape Claude Code's --session-id takes.
func newConversationID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("session: crypto/rand unavailable: " + err.Error())
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
