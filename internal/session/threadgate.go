package session

import "strings"

// The gate of a Codex terminal's move to Chat (docs/plans/chat-or-terminal.md,
// row 10). Codex's chat takes up the conversation the session keeps, which
// its turns' reports set; after a new conversation is begun in the terminal
// (its /clear, /new, /fork, a /resume of a newer one) that is not the one
// on screen. Codex's launch asks the program to end its window title with
// the id of the thread it shows (Options.ThreadTitle), cut to its first 29
// characters and "..."; the session reads that part from every title
// (readThread), and a move to Chat does not begin unless the last title
// read names a part that begins the id the session keeps
// (threadRefusalLocked): looked at where a move may begin (a press, a noted
// move, a launch as a chat) and once more before the terminal's process is
// stopped. The gate refuses or lets pass. It writes nothing and selects
// nothing: the kept id, every report's handling and the id a move resumes
// are the session's as they are without it.

// The gate's words (the plan's row 10).
const (
	// OtherConversationWords: the title names another thread than the one
	// the session keeps.
	OtherConversationWords = "Chat is off while this terminal is on another conversation."
	// CannotTellWords: the title names none (another program wrote it, an
	// item put after the id's, a title cut short, a launch that did not ask
	// for the id) after the agent's first reply.
	CannotTellWords = "Conductor cannot tell which conversation this terminal is on, so it stays in its terminal."
)

// threadPartLen is how much of a thread's id Codex's title holds (0.172.0:
// the id cut to 32 characters, the last three of them "...").
const threadPartLen = 29

// keptNote is a noted move's note, kept while the move it began is under
// way (Local.moveNote).
type keptNote struct {
	to, why string
	m       MoveStarts
}

// gateRefusal is the gate's refusal at its look before the terminal's stop
// (stopForMove), in its words.
type gateRefusal struct{ words string }

func (e *gateRefusal) Error() string { return e.words }

// splitThreadTitle takes the id's part off a window title: the title's
// last part, after its last " | ", when it is 29 characters in a UUID's
// shape (8-4-4-4-5, hex digits and dashes, any version) followed by "...".
// rest is the title before that delimiter; a title without such a part is
// rest whole, ok false.
func splitThreadTitle(title string) (rest, part string, ok bool) {
	i := strings.LastIndex(title, " | ")
	if i < 0 {
		return title, "", false
	}
	last := title[i+len(" | "):]
	if len(last) != threadPartLen+len("...") || !strings.HasSuffix(last, "...") || !threadShaped(last[:threadPartLen]) {
		return title, "", false
	}
	return title[:i], last[:threadPartLen], true
}

// threadShaped reports whether p is the first 29 characters of a UUID as
// text: 8-4-4-4-5 hex digits.
func threadShaped(p string) bool {
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
				return false
			}
		}
	}
	return true
}

// workingPart is the window title the working state reads (readTitle): the
// title less the id's part and its delimiter on a terminal whose launch
// asked for it, the title whole otherwise.
func (s *Local) workingPart(title string) string {
	if !s.opts.ThreadTitle {
		return title
	}
	rest, _, _ := splitThreadTitle(title)
	return rest
}

// readThread reads the id's part from every window title in chunk, before
// any viewer has the chunk, so that the gate never judges by a title older
// than a screen a window was sent: the part of the last one, or none for a
// title without it. A change tries a noted move again. The pump's alone,
// with no lock held.
func (s *Local) readThread(chunk []byte) {
	if !s.opts.ThreadTitle {
		return
	}
	changed := false
	for _, ev := range s.threadScan.Scan(chunk) {
		if ev.Source != SourceTitle {
			continue
		}
		var next *string
		if _, part, ok := splitThreadTitle(ev.Message); ok {
			next = &part
		}
		if prev := s.threadPrefix.Swap(next); partOf(prev) != partOf(next) {
			changed = true
		}
	}
	if changed {
		if s.gateNoted.Load() {
			s.withdrawGateNote()
		}
		s.tryNoted()
	}
}

// withdrawGateNote takes the gate's words down once the last title read
// names the conversation the session keeps: every viewer is told the way
// as it stands, a way message, which replaces the line a window shows (a
// press's refusal, a refused move's why), as any change of it is. Only a
// press puts the gate's words up (gateNoted); a title read never does, and
// words that are not the gate's are left as they are.
func (s *Local) withdrawGateNote() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.gateNoted.Load() || s.info.Status.Ended() || s.threadRefusalLocked() != "" {
		return
	}
	s.broadcastWayLocked()
}

// noteGateWordsLocked notes that the gate's words are the last a window
// was given (gateNoted), then looks at the gate once more: a title read
// between the gate's judgement and this note found nothing noted and took
// nothing down, so words that are no longer true go at once, by the way
// message a title read sends (withdrawGateNote). The judgement stands: the
// press, or the move, stays refused. The note is made before the look, and
// a title read swaps the part before it looks at the note, so one of the
// two sees the other. The caller holds s.mu.
func (s *Local) noteGateWordsLocked() {
	s.gateNoted.Store(true)
	if s.threadRefusalLocked() == "" {
		s.broadcastWayLocked()
	}
}

func partOf(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// threadRefusalLocked is the gate's refusal of a move to Chat now, in its
// words ("" when it lets the move pass): on a gated terminal, when the last
// title read names no id's part, or one that does not begin the id the
// session keeps. The caller holds s.mu.
func (s *Local) threadRefusalLocked() string {
	if !s.opts.ThreadGate || s.way.Load() != nil {
		return ""
	}
	part := s.threadPrefix.Load()
	if part == nil {
		return CannotTellWords
	}
	if as := s.info.AgentSession; as == nil || !strings.HasPrefix(as.ID, *part) {
		return OtherConversationWords
	}
	return ""
}

// keepNoteLocked puts back the note of a noted move the gate refused before
// the terminal's stop, why its words, and reports whether it did: the move
// is tried again once it has unwound. A move no note began, or one of a
// session ended or being stopped, keeps none. The caller holds s.mu, in the
// hold that marks the move over (finishMove): the note is never beside a
// move under way.
func (s *Local) keepNoteLocked(words string) bool {
	n := s.moveNote
	s.moveNote = nil
	if n == nil || s.info.Status.Ended() || s.stopRequested {
		return false
	}
	s.noted, s.notedWhy, s.notedStarts = n.to, words, n.m
	s.hasNoted.Store(true)
	return true
}
