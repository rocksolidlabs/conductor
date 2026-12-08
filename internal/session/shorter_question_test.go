package session

import (
	"fmt"
	"testing"
	"time"
)

// A startup question held answered by an Escape that may have answered it
// (one that ends a terminal's read), the window made shorter (80 by 4):
// the program erases its screen and draws the same question again, its
// heading scrolled off the top of the short window while a choice and its
// footer stay. That frame, laid out after the answer at the question's
// width, shows no catalog pattern, and still proves nothing gone: the
// attention stays, with a prompt shape known or not. Only the agent's
// prompt on a frame laid out after the answer lets it go on a smaller
// screen, and with no prompt shape known a smaller screen keeps it.
// (Codex's review of the rule for a shorter window, 2026-12-08.)
func TestAShorterRedrawOfAHeldQuestionKeepsIt(t *testing.T) {
	for _, shape := range []bool{true, false} {
		t.Run(fmt.Sprintf("prompt shape %v", shape), func(t *testing.T) {
			opts := Options{Questions: startupQuestions()}
			if shape {
				opts.PromptShape = builtInShape(t, "codex")
			}
			s, p := newLocalWith(t, quiet(opts))
			nater, _ := s.AttachWith(AttachOptions{Role: RoleControl, Name: "nater", Cols: 80, Rows: 24}, newChanSink(false))
			p.outW.Write([]byte(codexUpdateScreen))
			update := waitAttention(t, s, func(a Attention) bool { return a.Source == SourceTrust })
			if err := s.InputWaiting(t.Context(), nater, []byte("\x1b")); err != nil {
				t.Fatal(err)
			}
			nextWrite(t, p)
			if err := s.Resize(nater, 80, 4); err != nil {
				t.Fatal(err)
			}
			// The same question drawn again on the short window: its heading
			// scrolls off the top, its last choice and its footer stay.
			a := drawnAndLooked(t, s, p, "\x1b[2J\x1b[H  \x1b[1mUpdate available\x1b[22m · 0.161.0 → 0.162.1\r\n\r\n› 1. Update now (runs `npm install -g @openai/codex`)\r\n  2. Skip\r\n  3. Skip until next version\r\n\r\n  enter continue · esc skip")
			if a.ID != update.ID || a.State != AttentionNeedsInput {
				t.Fatalf("a shorter redraw of the question let it go: %+v", a)
			}
			// The program moves on: its composer, laid out on the short window.
			a = drawnAndLooked(t, s, p, "\x1b[2J\x1b[H› Ask Codex to do anything\r\n\r\n  GPT-6 xhigh · /tmp/c2 · Context 0% used\r\n  ? for shortcuts")
			if shape {
				if a.State != AttentionNone {
					t.Fatalf("the prompt on the shorter window did not let the question go: %+v", a)
				}
				return
			}
			if a.ID != update.ID || a.State != AttentionNeedsInput {
				t.Fatalf("with no prompt shape, a shorter screen let the question go: %+v", a)
			}
		})
	}
}

// drawnAndLooked writes out as the program's output, waits until the
// screen the questions asked during the work are read from has been looked
// at with it, and returns the attention once that look's fire or miss has
// ended.
func drawnAndLooked(t *testing.T, s *Local, p *fakeProc, out string) Attention {
	t.Helper()
	fed := s.asked.Fed()
	if _, err := p.outW.Write([]byte(out)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for s.asked.Fed() <= fed || s.asked.LookedAt() < s.asked.Fed() {
		if time.Now().After(deadline) {
			t.Fatal("the screen was never looked at with the output")
		}
		time.Sleep(time.Millisecond)
	}
	// Read once the look's fire or miss has ended, and the trust watcher's
	// look, which may fire too: each runs under its watcher's fireMu.
	s.asked.fireMu.Lock()
	s.trust.fireMu.Lock()
	a := s.Info().Attention
	s.trust.fireMu.Unlock()
	s.asked.fireMu.Unlock()
	return a
}
