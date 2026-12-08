package session

import (
	"errors"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// A standalone Escape the page names (InputKey): on a session that opens in
// Chat its written fact's account takes it as that whole key. Exempt only
// where the form of the startup question asked now offers it, nothing
// unresolved before it, and then it answers that question; a write
// anywhere else, never the start of a longer sequence.

// inputEscape writes a named Escape and waits until it is taken.
func inputEscape(t *testing.T, s *Local, sub *Subscription) {
	t.Helper()
	if err := s.InputKey(sub, proto.KeyEscape); err != nil {
		t.Fatal(err)
	}
	untilIdle(t, s)
}

// On either form a named Escape is an answer: no write, the question
// consumed; a digit after it, the form drawn again and not asked anew, is a
// write whatever the program read the two as.
func TestANamedEscapeAnswersTheForm(t *testing.T) {
	for name, screen := range map[string]string{"one server": toolsOneFrame, "several servers": toolsSeveralFrame} {
		t.Run(name, func(t *testing.T) {
			s, p, sub := formsAsked(t, true, screen)
			att := s.Info().Attention
			inputEscape(t, s, sub)
			if s.Written() || s.unresolved() || s.Exempted() != 1 {
				t.Fatalf("the Escape: written %v, unresolved %v, exempted %d", s.Written(), s.unresolved(), s.Exempted())
			}
			s.mu.Lock()
			consumed, barrier := s.consumed == att.ID, s.startupKeyAnswered
			s.mu.Unlock()
			if !consumed || !barrier {
				t.Fatalf("the question consumed %v, the barrier %v", consumed, barrier)
			}
			if got := string(<-p.input); got != "\x1b" {
				t.Fatalf("the program read %q", got)
			}
			draw(t, s, p, screen)
			writeKeys(t, s, sub, "2")
			if !s.Written() {
				t.Fatal("a digit after the Escape was taken as an answer")
			}
		})
	}
}

// Where no form offers it a named Escape is a write at once, never left
// unresolved: at the agent's prompt, at the trust question, at the form not
// yet asked, after a report's prefix left unresolved (which goes with it,
// nothing consumed); and a report's rest after it is a write too.
func TestANamedEscapeElsewhereIsAWrite(t *testing.T) {
	t.Run("at the prompt", func(t *testing.T) {
		s, p := openingSession(t, true, false)
		sub, _ := openController(t, s)
		draw(t, s, p, claudePromptRow(""))
		inputEscape(t, s, sub)
		if !s.Written() || s.unresolved() {
			t.Fatalf("written %v, unresolved %v", s.Written(), s.unresolved())
		}
	})
	t.Run("at the trust question", func(t *testing.T) {
		s, p := openingSession(t, true, false)
		sub, _ := openController(t, s)
		draw(t, s, p, memberTrustFrame)
		trustShown(t, s)
		inputEscape(t, s, sub)
		if !s.Written() || s.Exempted() != 0 {
			t.Fatalf("written %v, exempted %d", s.Written(), s.Exempted())
		}
	})
	t.Run("at the form not yet asked", func(t *testing.T) {
		s, p := toolsSession(t, true, toolsFormsQuestion(t))
		holdTrustLooks(t, s)
		sub, _ := openController(t, s)
		draw(t, s, p, toolsSeveralFrame)
		inputEscape(t, s, sub)
		if !s.Written() {
			t.Fatal("taken as an answer before the ask")
		}
	})
	t.Run("after a report's prefix", func(t *testing.T) {
		s, _, sub := formsAsked(t, true, toolsSeveralFrame)
		att := s.Info().Attention
		writeKeys(t, s, sub, "\x1b[12;4")
		if !s.unresolved() {
			t.Fatal("the prefix is not unresolved")
		}
		gen, _ := s.UnresolvedGen()
		inputEscape(t, s, sub)
		after, unresolved := s.UnresolvedGen()
		s.mu.Lock()
		consumed := s.consumed == att.ID
		s.mu.Unlock()
		if !s.Written() || unresolved || after == gen || consumed {
			t.Fatalf("written %v, unresolved %v, generation moved %v, consumed %v", s.Written(), unresolved, after != gen, consumed)
		}
	})
	t.Run("after a byte Escape left unresolved", func(t *testing.T) {
		s, _, sub := formsAsked(t, true, toolsOneFrame)
		att := s.Info().Attention
		writeKeys(t, s, sub, "\x1b")
		if !s.unresolved() || s.Written() {
			t.Fatalf("the byte Escape: unresolved %v, written %v", s.unresolved(), s.Written())
		}
		inputEscape(t, s, sub)
		s.mu.Lock()
		consumed := s.consumed == att.ID
		s.mu.Unlock()
		if !s.Written() || s.unresolved() || consumed || s.Exempted() != 0 {
			t.Fatalf("written %v, unresolved %v, consumed %v, exempted %d", s.Written(), s.unresolved(), consumed, s.Exempted())
		}
	})
	t.Run("at a form that offers no Escape", func(t *testing.T) {
		q := toolsFormsQuestion(t)
		q.ActiveForms[0].Escape = false
		s, p := toolsSession(t, true, q)
		sub, _ := openController(t, s)
		draw(t, s, p, toolsOneFrame)
		askedWith(t, s, "New MCP")
		inputEscape(t, s, sub)
		if !s.Written() || s.Exempted() != 0 {
			t.Fatalf("written %v, exempted %d", s.Written(), s.Exempted())
		}
	})
	t.Run("then a report's rest", func(t *testing.T) {
		s, p := openingSession(t, true, false)
		sub, _ := openController(t, s)
		draw(t, s, p, claudePromptRow(""))
		inputEscape(t, s, sub)
		writeKeys(t, s, sub, "[12;40R")
		if !s.Written() {
			t.Fatal("not a write")
		}
	})
}

// On a session that does not open in Chat a named Escape is the bytes it
// writes, as before: left unresolved until the next write says what it
// was; and a key the session does not take by its name is refused,
// nothing written.
func TestANamedEscapeElsewhereThanAnOpeningIsItsBytes(t *testing.T) {
	s, p := openingSession(t, false, false)
	sub, _ := openController(t, s)
	draw(t, s, p, claudePromptRow(""))
	inputEscape(t, s, sub)
	if s.Written() || !s.unresolved() {
		t.Fatalf("written %v, unresolved %v", s.Written(), s.unresolved())
	}
	if err := s.InputKey(sub, "tab"); !errors.Is(err, ErrNotAKey) {
		t.Fatalf("a key the session does not take: %v", err)
	}
}

// The welcome says escapeKey on a session that opens in Chat, to a client
// whose caller reads key messages (AttachOptions.NamedKeys), and to no
// other.
func TestTheWelcomeSaysEscapeKeyOnlyWhereItIsRead(t *testing.T) {
	for _, c := range []struct {
		opens, named, want bool
	}{{true, true, true}, {true, false, false}, {false, true, false}} {
		s, _ := openingSession(t, c.opens, false)
		sink := newChanSink(false)
		if _, err := s.AttachWith(AttachOptions{Role: RoleControl, Cols: 80, Rows: 24, NamedKeys: c.named}, sink); err != nil {
			t.Fatal(err)
		}
		w := waitControl(sink, func(m map[string]any) bool { return m["t"] == proto.CtlWelcome })
		if w == nil || (w["escapeKey"] == true) != c.want {
			t.Fatalf("opens %v, named keys %v: the welcome %v", c.opens, c.named, w)
		}
	}
}
