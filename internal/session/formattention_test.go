package session

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// The attention of a startup question with forms follows its form, in
// every session: once a frame shows everything drawn and none of its forms,
// the question is withdrawn as an answer withdraws it, its heading left on
// the screen or not, and it is not asked again while no form of it is
// drawn; while a form of it is drawn it stays. This is what is shown: it
// exempts nothing.

// startupAsked says s shows a startup question.
func startupAsked(s *Local) bool {
	a := s.Info().Attention
	return a.State == AttentionNeedsInput && a.Source == SourceTrust
}

func TestTheAttentionOfAQuestionWithFormsFollowsItsForm(t *testing.T) {
	heading := strings.SplitN(toolsOneFrame, "\r\n", 3)
	prompt := rule80 + "\r\n❯ \r\n" + rule80 + "\r\n  ? for shortcuts"
	for name, after := range map[string]string{
		"the prompt under the question's heading": heading[0] + "\r\n" + heading[1] + "\r\n\r\n" + prompt,
		"the prompt alone":                        claudePromptRow(""),
	} {
		for _, opens := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "", true: ", a session that opens in Chat"}[opens], func(t *testing.T) {
				s, p, sub := formsAsked(t, opens, toolsOneFrame)
				writeKeys(t, s, sub, "\x1b")
				draw(t, s, p, after)
				moveWaitFor(t, "the question withdrawn", func() bool { return !startupAsked(s) })
				// Drawn again, its heading in the output once more: not asked
				// again, not even for a moment.
				var asked atomic.Int32
				hook := func() { asked.Add(1) }
				s.afterAsked.Store(&hook)
				draw(t, s, p, after)
				quietWatchers(t, s)
				if startupAsked(s) || asked.Load() != 0 {
					t.Fatalf("asked again (%d times): %+v", asked.Load(), s.Info().Attention)
				}
			})
		}
	}
}

func TestTheAttentionStaysWhileTheFormIsDrawn(t *testing.T) {
	for _, opens := range []bool{false, true} {
		s, p, sub := formsAsked(t, opens, toolsSeveralFrame)
		att := s.Info().Attention
		writeKeys(t, s, sub, "\x1b[B")
		draw(t, s, p, toolsSeveralFrame)
		quietWatchers(t, s)
		if now := s.Info().Attention; now.ID != att.ID || !startupAsked(s) {
			t.Fatalf("opens %v: the attention %+v, was %+v", opens, now, att)
		}
	}
}

// The question an attention asks is kept with it as it is asked, never
// found again by its words: a question with forms whose words are one word
// of its heading (a Words capture) is withdrawn once its form goes, its
// heading left above the prompt; and its observation holds as the built-in
// question's does.
func TestTheQuestionAskedIsKeptWithItsAttention(t *testing.T) {
	q := toolsFormsQuestion(t)
	q.Words = regexp.MustCompile(`(?i)new\s*(MCP)`)
	heading := strings.SplitN(toolsOneFrame, "\r\n", 3)
	prompt := rule80 + "\r\n❯ \r\n" + rule80 + "\r\n  ? for shortcuts"
	t.Run("withdrawn once its form goes", func(t *testing.T) {
		s, p := toolsSession(t, false, q)
		sub, _ := openController(t, s)
		draw(t, s, p, toolsOneFrame)
		if att := askedWith(t, s, "MCP"); att.Message != "MCP" {
			t.Fatalf("the words %q", att.Message)
		}
		writeKeys(t, s, sub, "\x1b")
		draw(t, s, p, heading[0]+"\r\n"+heading[1]+"\r\n\r\n"+prompt)
		moveWaitFor(t, "the question withdrawn", func() bool { return !startupAsked(s) })
	})
	t.Run("its observation", func(t *testing.T) {
		s, p := toolsSession(t, true, q)
		sub, _ := openController(t, s)
		draw(t, s, p, toolsSeveralFrame)
		askedWith(t, s, "MCP")
		writeKeys(t, s, sub, " ", "\x1b[B")
		if s.Written() || s.Exempted() != 2 {
			t.Fatalf("written %v, exempted %d", s.Written(), s.Exempted())
		}
	})
}

// Two catalog questions with different patterns, the same words and the
// same foot line: B drawn in place of A, A unanswered, is a question of its
// own, asked with an id of its own and kept as B; B's Space and Down are
// exempt by its observation, its Enter consumes B, and the fresh move is
// admitted at the prompt.
func TestAnotherCatalogQuestionWithTheSameWordsIsANewInstance(t *testing.T) {
	foot := regexp.MustCompile(`(?m)^[ \t]*Space to select[ \t]*\S[ \t]*Esc to reject all[ \t]*$`)
	words := regexp.MustCompile(`(servers\s*found)`)
	a := StartupQuestion{Pattern: regexp.MustCompile(`Alpha\s*servers\s*found`), Words: words, InTerminal: true, ActiveForms: []ActiveForm{{Foot: foot, Space: true, Escape: true}}}
	b := StartupQuestion{Pattern: regexp.MustCompile(`Beta\s*servers\s*found`), Words: words, InTerminal: true, ActiveForms: []ActiveForm{{Foot: foot, Space: true, Escape: true}}}
	form := func(name string) string {
		return rule80 + "\r\n  " + name + " servers found\r\n\r\n  ❯ [✔] tools\r\n    [✔] search\r\n       Enable selected\r\n Space to select · Esc to reject all"
	}
	p := newFakeProc()
	info := Info{ID: "opening", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
		AgentSession: &AgentSession{ID: "11111111-2222-4333-8444-555555555555", Source: AgentSessionSet}}
	s := NewLocal(info, p, quiet(Options{ScrollbackBytes: 4096, PromptShape: builtInShape(t, "claude"), Opens: true, Questions: []StartupQuestion{a, b}}))
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	sub, _ := openController(t, s)
	draw(t, s, p, form("Alpha"))
	first := askedWith(t, s, "servers found")
	draw(t, s, p, form("Beta"))
	moveWaitFor(t, "B asked as an instance of its own", func() bool {
		a := s.Info().Attention
		return startupAsked(s) && a.ID != "" && a.ID != first.ID
	})
	second := s.Info().Attention
	s.mu.Lock()
	kept := s.startupQLocked(second)
	s.mu.Unlock()
	if kept == nil || kept.Pattern != b.Pattern {
		t.Fatalf("the question kept: %+v", kept)
	}
	writeKeys(t, s, sub, " ", "\x1b[B", "\r")
	s.mu.Lock()
	consumed := s.consumed == second.ID
	s.mu.Unlock()
	if s.Written() || s.Exempted() != 3 || !consumed {
		t.Fatalf("written %v, exempted %d, B consumed %v", s.Written(), s.Exempted(), consumed)
	}
	draw(t, s, p, claudePromptRow(""))
	moveWaitFor(t, "the question withdrawn", func() bool { return !startupAsked(s) })
	f, ts := sessiontest.NewFakeProtocol(), &terminals{}
	ts.cleanup(t)
	if err := s.OpenFresh(s.ReadPrompt(), freshStarts(f, ts, nil)); err != nil {
		t.Fatalf("the fresh move: %v", err)
	}
}

// twoQuestionsSession is a session asking two catalog questions with
// different patterns, the same words and a shared foot line, and a form of
// each drawn as the program would.
func twoQuestionsSession(t *testing.T, opens bool) (s *Local, p *fakeProc, a, b StartupQuestion, form func(name string) string) {
	t.Helper()
	foot := regexp.MustCompile(`(?m)^[ \t]*Space to select[ \t]*\S[ \t]*Esc to reject all[ \t]*$`)
	words := regexp.MustCompile(`(servers\s*found)`)
	a = StartupQuestion{Pattern: regexp.MustCompile(`Alpha\s*servers\s*found`), Words: words, InTerminal: true, ActiveForms: []ActiveForm{{Foot: foot, Space: true, Escape: true}}}
	b = StartupQuestion{Pattern: regexp.MustCompile(`Beta\s*servers\s*found`), Words: words, InTerminal: true, ActiveForms: []ActiveForm{{Foot: foot, Space: true, Escape: true}}}
	form = func(name string) string {
		return rule80 + "\r\n  " + name + " servers found\r\n\r\n  ❯ [✔] tools\r\n    [✔] search\r\n       Enable selected\r\n Space to select · Esc to reject all"
	}
	p = newFakeProc()
	info := Info{ID: "opening", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
		AgentSession: &AgentSession{ID: "11111111-2222-4333-8444-555555555555", Source: AgentSessionSet}}
	s = NewLocal(info, p, quiet(Options{ScrollbackBytes: 4096, PromptShape: builtInShape(t, "claude"), Opens: opens, Questions: []StartupQuestion{a, b}}))
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	return s, p, a, b, form
}

// An Enter that reaches another catalog question with the words of the one
// shown, drawn and held before it is asked, is that question's answer: once
// it is asked, and drawn again after, it is consumed as answered already
// and the barrier after an answer is still set, so a Space and a Down are
// writes. The same question drawn again after its answer stays consumed.
func TestAnEnterReachesTheCatalogQuestionDrawn(t *testing.T) {
	for _, opens := range []bool{true, false} {
		t.Run(map[bool]string{true: "a session that opens in Chat", false: "a session in its terminal"}[opens], func(t *testing.T) {
			s, p, _, b, form := twoQuestionsSession(t, opens)
			sub, _ := openController(t, s)
			draw(t, s, p, form("Alpha"))
			first := askedWith(t, s, "servers found")
			// B drawn, its ask held until after the Enter.
			release := holdTrustLooks(t, s)
			draw(t, s, p, form("Beta"))
			writeKeys(t, s, sub, "\r")
			s.mu.Lock()
			aConsumed := s.consumed == first.ID
			s.mu.Unlock()
			if aConsumed {
				t.Fatal("the Enter that reached B consumed A")
			}
			release()
			moveWaitFor(t, "B asked", func() bool {
				a := s.Info().Attention
				return startupAsked(s) && a.ID != first.ID
			})
			draw(t, s, p, form("Beta"))
			quietWatchers(t, s)
			att := s.Info().Attention
			s.mu.Lock()
			consumed, barrier, kept := s.consumed == att.ID, s.startupKeyAnswered, s.startupQLocked(att)
			s.mu.Unlock()
			if !consumed || !barrier || kept == nil || kept.Pattern != b.Pattern {
				t.Fatalf("B: consumed %v, barrier %v, kept %v", consumed, barrier, kept)
			}
			if !opens && s.Written() {
				t.Fatal("the Enter was a write")
			}
			writeKeys(t, s, sub, "\x1b[B")
			if !s.Written() {
				t.Fatal("Down after the answer was taken as an answer")
			}
			writeKeys(t, s, sub, " ")
			if !s.Written() {
				t.Fatal("a Space after the answer was taken as an answer")
			}
		})
	}
	t.Run("the same question drawn again after its answer", func(t *testing.T) {
		s, p, _, _, form := twoQuestionsSession(t, false)
		sub, _ := openController(t, s)
		draw(t, s, p, form("Alpha"))
		first := askedWith(t, s, "servers found")
		writeKeys(t, s, sub, "\r")
		draw(t, s, p, form("Alpha"))
		quietWatchers(t, s)
		att := s.Info().Attention
		s.mu.Lock()
		consumed, barrier := s.consumed == att.ID, s.startupKeyAnswered
		s.mu.Unlock()
		if !consumed || !barrier || !startupAsked(s) {
			t.Fatalf("A drawn again (first %s, now %s): consumed %v, barrier %v", first.ID, att.ID, consumed, barrier)
		}
		writeKeys(t, s, sub, "\x1b[B")
		if !s.Written() {
			t.Fatal("Down after the answer was taken as an answer")
		}
	})
}

// An answer held for one catalog question is never overwritten by another
// question's ask still under way: A asked and its ask paused before it
// holds itself (afterAsked); B, another catalog question with the same
// words, drawn and an Enter held against it; A's ask resumes; B, asked and
// drawn again, is consumed as answered already, the barrier still set, and
// a Down after it is a write.
func TestAnAnswerHeldForAQuestionOutlivesAnotherQuestionsAsk(t *testing.T) {
	for _, opens := range []bool{true, false} {
		t.Run(map[bool]string{true: "a session that opens in Chat", false: "a session in its terminal"}[opens], func(t *testing.T) {
			s, p, _, b, form := twoQuestionsSession(t, opens)
			sub, _ := openController(t, s)
			reached, gate := make(chan struct{}), make(chan struct{})
			var once, release sync.Once
			hook := func() { once.Do(func() { close(reached); <-gate }) }
			s.afterAsked.Store(&hook)
			t.Cleanup(func() { release.Do(func() { close(gate) }) })
			draw(t, s, p, form("Alpha"))
			<-reached
			first := s.Info().Attention
			// A asked, its ask paused before it holds itself: B drawn, Enter.
			draw(t, s, p, form("Beta"))
			writeKeys(t, s, sub, "\r")
			release.Do(func() { close(gate) })
			moveWaitFor(t, "B asked", func() bool {
				a := s.Info().Attention
				return startupAsked(s) && a.ID != first.ID
			})
			draw(t, s, p, form("Beta"))
			quietWatchers(t, s)
			att := s.Info().Attention
			s.mu.Lock()
			consumed, barrier, kept := s.consumed == att.ID, s.startupKeyAnswered, s.startupQLocked(att)
			s.mu.Unlock()
			if !consumed || !barrier || kept == nil || kept.Pattern != b.Pattern {
				t.Fatalf("B: consumed %v, barrier %v, kept %v", consumed, barrier, kept)
			}
			writeKeys(t, s, sub, "\x1b[B")
			if !s.Written() {
				t.Fatal("Down after the answer was taken as an answer")
			}
		})
	}
}
