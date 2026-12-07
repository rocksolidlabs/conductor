package session

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/catalog"
)

// The barrier after an answer (startupKeyAnswered): once a key has
// answered a startup question, by its id or by its words before it was
// asked, or a reply's choice has, no raw key is exempt from the written
// fact until a startup question is asked as a newly established instance
// that is not answered already.

// toolsQuestion is Claude Code's question about a folder's tool servers as
// a session's startup question: the built-in catalog's pattern, answered in
// the terminal, and none of its forms.
func toolsQuestion(t *testing.T) StartupQuestion {
	t.Helper()
	claude, _ := catalog.Default().Get("claude")
	for _, q := range claude.Questions {
		if q.InTerminal {
			re, err := catalog.CompilePattern(q.Prompt)
			if err != nil {
				t.Fatal(err)
			}
			return StartupQuestion{Pattern: re, InTerminal: true}
		}
	}
	t.Fatal("no question about a folder's tool servers")
	return StartupQuestion{}
}

// toolsSession is openingSession with the tool servers' question among its
// startup questions too.
func toolsSession(t *testing.T, opens bool, q StartupQuestion) (*Local, *fakeProc) {
	t.Helper()
	p := newFakeProc()
	info := Info{ID: "opening", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
		AgentSession: &AgentSession{ID: "11111111-2222-4333-8444-555555555555", Source: AgentSessionSet}}
	s := NewLocal(info, p, quiet(Options{ScrollbackBytes: 4096, PromptShape: builtInShape(t, "claude"),
		TrustPattern: memberTrust, TrustAnswers: memberTrustAnswers, Opens: opens, Questions: []StartupQuestion{q}}))
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	return s, p
}

// holdTrustLooks holds the startup questions' watcher's looks of s after
// they took their text, before they ask anything, until the returned
// release (also called at the test's end, before s stops).
func holdTrustLooks(t *testing.T, s *Local) (release func()) {
	t.Helper()
	gate := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	s.trust.mu.Lock()
	s.trust.afterLook = func() { <-gate }
	s.trust.mu.Unlock()
	t.Cleanup(release)
	return release
}

// askedWith waits for a startup question with words beginning prefix asked
// on s, and returns it.
func askedWith(t *testing.T, s *Local, prefix string) Attention {
	t.Helper()
	moveWaitFor(t, "the question "+prefix+" asked", func() bool {
		att := s.Info().Attention
		return att.State == AttentionNeedsInput && att.Source == SourceTrust && att.ID != "" && strings.HasPrefix(att.Message, prefix)
	})
	return s.Info().Attention
}

// An Enter that answers the trust question before it is asked (held
// answered by its words) is exempt, as before; a digit or Down after it,
// the heading still drawn or drawn again, is a write, before the question
// is asked and after it is asked answered already (consumed).
func TestAKeyAfterAnEnterBeforeTheAskIsAWrite(t *testing.T) {
	for _, next := range []string{"1", "\x1b[B"} {
		for _, asked := range []bool{false, true} {
			name := strings.ReplaceAll(next, "\x1b", "ESC")
			if asked {
				name += ", after the ask"
			}
			t.Run(name, func(t *testing.T) {
				s, p := openingSession(t, true, false)
				release := holdTrustLooks(t, s)
				sub, _ := openController(t, s)
				draw(t, s, p, memberTrustFrame)
				if err := s.Input(sub, []byte("\r")); err != nil {
					t.Fatal(err)
				}
				untilIdle(t, s)
				if s.Written() || s.Exempted() != 1 {
					t.Fatalf("the Enter: written %v, exempted %d", s.Written(), s.Exempted())
				}
				draw(t, s, p, memberTrustFrame)
				if asked {
					release()
					att := askedWith(t, s, "Is this a project")
					moveWaitFor(t, "asked answered already", func() bool {
						s.mu.Lock()
						defer s.mu.Unlock()
						return s.consumed == att.ID
					})
				}
				if err := s.Input(sub, []byte(next)); err != nil {
					t.Fatal(err)
				}
				untilIdle(t, s)
				if !s.Written() {
					t.Fatalf("%q after the answer was taken as an answer", next)
				}
			})
		}
	}
}

// A reply's choice answers the trust question: a digit after it, the
// heading drawn again, is a write.
func TestAKeyAfterARepliedChoiceIsAWrite(t *testing.T) {
	s, p := openingSession(t, true, false)
	sub, _ := openController(t, s)
	draw(t, s, p, memberTrustFrame)
	att := trustShown(t, s)
	if err := s.AnswerInput(context.Background(), sub, att.ID, []byte("\x1b[B\r")); err != nil {
		t.Fatal(err)
	}
	untilIdle(t, s)
	if s.Written() {
		t.Fatal("the reply was a write")
	}
	draw(t, s, p, memberTrustFrame)
	if err := s.Input(sub, []byte("1")); err != nil {
		t.Fatal(err)
	}
	untilIdle(t, s)
	if !s.Written() {
		t.Fatal("a digit after the replied choice was taken as an answer")
	}
}

// The barrier is lifted by the next startup question asked as a newly
// established instance: the trust question answered by its Enter, the tool
// servers' question asked next, a digit there is exempt again.
func TestTheNextQuestionAskedLiftsTheBarrier(t *testing.T) {
	s, p := toolsSession(t, true, toolsQuestion(t))
	sub, _ := openController(t, s)
	draw(t, s, p, memberTrustFrame)
	trustShown(t, s)
	if err := s.Input(sub, []byte("\r")); err != nil {
		t.Fatal(err)
	}
	untilIdle(t, s)
	draw(t, s, p, toolsOneFrame)
	askedWith(t, s, "New MCP")
	if err := s.Input(sub, []byte("1")); err != nil {
		t.Fatal(err)
	}
	untilIdle(t, s)
	if s.Written() || s.Exempted() != 2 {
		t.Fatalf("written %v, exempted %d", s.Written(), s.Exempted())
	}
}
