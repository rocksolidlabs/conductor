package session

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// evictedSession is a session that opens in Chat, Claude Code's prompt shape
// and two startup questions known: the folder's tool servers (it offers
// Space) and its trust question (it does not).
func evictedSession(t *testing.T) (*Local, *fakeProc, *Subscription) {
	t.Helper()
	tools := StartupQuestion{Pattern: regexp.MustCompile(`New\s*MCP\s*servers?\s*found\s*in`), InTerminal: true, Space: true}
	s, p := newLocalWith(t, quiet(Options{ScrollbackBytes: 4096, PromptShape: builtInShape(t, "claude"),
		TrustPattern: memberTrust, TrustAnswers: memberTrustAnswers, Questions: []StartupQuestion{tools}, Opens: true}))
	sub, _ := openController(t, s)
	return s, p, sub
}

// drawEvicted draws screen, then redraws its foot line in place until the
// question's heading has left the output's tail (its last 1,024 bytes)
// while the screen still shows it.
func drawEvicted(t *testing.T, s *Local, p *fakeProc, screen, heading, foot string) {
	t.Helper()
	p.outW.Write([]byte("\x1b[2J\x1b[H" + screen + strings.Repeat("\r\x1b[2K"+foot, 60)))
	if !waitFor(5*time.Second, func() bool {
		whole, _, _, _ := s.asked.Whole()
		return strings.Contains(whole, heading) && !strings.Contains(s.trust.Text(), heading)
	}) {
		whole, _, _, _ := s.asked.Whole()
		t.Fatalf("screen %q, tail %q", whole, s.trust.Text())
	}
}

const toolsSeveralForm = " New MCP servers found in .mcp.json\r\n\r\n Select any you wish to enable.\r\n\r\n ❯ [ ] tools\r\n   [ ] search\r\n   [ ] files\r\n\r\n Space to select · Enter to confirm · Esc to reject"

// Which startup question is drawn is read off the screen, never off the
// output's tail alone: the tool servers' form, its heading pushed out of
// the tail by its foot line redrawn in place and still on the screen,
// takes Space, an arrow and Enter as the exemption's, one key a write,
// nothing written.
func TestAQuestionWhoseHeadingLeftTheTailIsStillDrawn(t *testing.T) {
	for _, keys := range []string{" ", "\x1b[B", "\r"} {
		t.Run(strings.NewReplacer("\x1b", "ESC", "\r", "CR", " ", "SPACE").Replace(keys), func(t *testing.T) {
			s, p, sub := evictedSession(t)
			drawEvicted(t, s, p, toolsSeveralForm, "New MCP servers found in", " Space to select · Enter to confirm · Esc to reject")
			if err := s.Input(sub, []byte(keys)); err != nil {
				t.Fatal(err)
			}
			untilIdle(t, s)
			if s.Written() || s.Exempted() != 1 {
				t.Fatalf("written %v, exempted %d", s.Written(), s.Exempted())
			}
		})
	}
	t.Run("Space, Space, Enter", func(t *testing.T) {
		s, p, sub := evictedSession(t)
		drawEvicted(t, s, p, toolsSeveralForm, "New MCP servers found in", " Space to select · Enter to confirm · Esc to reject")
		for _, k := range []string{" ", " ", "\r"} {
			if err := s.Input(sub, []byte(k)); err != nil {
				t.Fatal(err)
			}
			untilIdle(t, s)
		}
		if s.Written() || s.Exempted() != 3 {
			t.Fatalf("written %v, exempted %d", s.Written(), s.Exempted())
		}
	})
}

// Space where no question that offers it is drawn stays a write: on the
// trust question, its heading pushed out of the tail the same way, and at
// the prompt.
func TestSpaceElsewhereIsStillAWrite(t *testing.T) {
	t.Run("the trust question, its heading out of the tail", func(t *testing.T) {
		s, p, sub := evictedSession(t)
		drawEvicted(t, s, p, memberTrustFrame, "Is this a project you created or one you trust?", " Enter to confirm · Esc to exit")
		if err := s.Input(sub, []byte(" ")); err != nil {
			t.Fatal(err)
		}
		untilIdle(t, s)
		if !s.Written() {
			t.Fatal("a Space on the trust question was no write")
		}
	})
	t.Run("the prompt", func(t *testing.T) {
		s, p, sub := evictedSession(t)
		draw(t, s, p, claudePromptRow(""))
		if err := s.Input(sub, []byte(" ")); err != nil {
			t.Fatal(err)
		}
		untilIdle(t, s)
		if !s.Written() {
			t.Fatal("a Space at the prompt was no write")
		}
	})
}
