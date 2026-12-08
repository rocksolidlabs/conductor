package crew

import (
	"context"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// An opening in Chat through Claude Code's question about a folder's tool
// servers, the built-in catalog's question and its forms as a session of
// the agent is started with them: answered in its terminal with the keys
// each form offers, the chat opens by itself; answered with a named Escape
// and another key at once, it falls back.

// openFormsSession is openSession whose agent asks the built-in catalog's
// startup questions, the tool servers' question and its forms among them.
func openFormsSession(t *testing.T) (*session.Local, *sessiontest.FakeProc, *session.Subscription) {
	t.Helper()
	claude, _ := catalog.Default().Get("claude")
	w, err := agents.CompileRecipe(agents.Recipe(claude))
	if err != nil {
		t.Fatal(err)
	}
	p := sessiontest.NewFakeProc()
	t.Cleanup(func() { p.End(0) })
	l := session.NewLocal(session.Info{ID: session.NewID(), Kind: session.KindServer, Cwd: t.TempDir(), Cols: 80, Rows: 24,
		AgentSession: &session.AgentSession{ID: "11111111-2222-4333-8444-555555555555", Source: session.AgentSessionSet}},
		p, session.Options{Log: quietLog, PromptShape: claudeShape(t), TrustPattern: claudeTrust, TrustAnswers: trustChoices, Questions: w.Questions, Opens: true})
	t.Cleanup(func() { _ = l.Stop(context.Background()) })
	sub, err := l.Attach("", session.RoleControl, "", 80, 24, nopSink{})
	if err != nil {
		t.Fatal(err)
	}
	return l, p, sub
}

// toolsAsked draws screen and waits for the question it asks.
func toolsAsked(t *testing.T, l *session.Local, p *sessiontest.FakeProc, screen string) {
	t.Helper()
	drawnAs(t, l, p, screen, isQuestion)
	waitTrue(t, "the question asked", func() bool {
		a := l.Info().Attention
		return a.State == session.AttentionNeedsInput && a.Source == session.SourceTrust && a.ID != ""
	})
}

// keyed writes each of keys, a named Escape for "named escape", each one
// written before the next.
func keyed(t *testing.T, l *session.Local, sub *session.Subscription, keys ...string) {
	t.Helper()
	for _, k := range keys {
		var err error
		if k == "named escape" {
			err = l.InputKey(sub, proto.KeyEscape)
		} else {
			err = l.Input(sub, []byte(k))
		}
		if err != nil {
			t.Fatalf("%q: %v", k, err)
		}
	}
}

func TestOpeningThroughTheToolServersQuestion(t *testing.T) {
	for _, c := range []struct {
		name    string
		screens []string // drawn in turn, the keys between them
		keys    [][]string
	}{
		{"one server, Enter", []string{toolsScreen}, [][]string{{"\r"}}},
		{"one server, Up, Up, Enter", []string{toolsScreen}, [][]string{{"\x1b[A", "\x1b[A", "\r"}}},
		{"one server, Escape", []string{toolsScreen}, [][]string{{"named escape"}}},
		{"several, Space, Down, Space, Down, Enter", []string{toolsSeveral, toolsSeveralConfirm}, [][]string{{" ", "\x1b[B", " ", "\x1b[B"}, {"\r"}}},
		{"several, Escape", []string{toolsSeveral}, [][]string{{"named escape"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, p, sub := openFormsSession(t)
			o := openIn(t, l, nil, nil)
			for i, screen := range c.screens {
				toolsAsked(t, l, p, screen[len("\x1b[2J\x1b[H"):])
				o.look(t)
				keyed(t, l, sub, c.keys[i]...)
			}
			if l.Written() {
				t.Fatal("an answer was taken for a write")
			}
			drawnAs(t, l, p, claudePrompt, isPrompt)
			for o.look(t) {
			}
			o.over(t)
			if l.Way() != session.WayProtocol || o.notes.Load() != 0 {
				t.Fatalf("way %s, notes %d", l.Way(), o.notes.Load())
			}
		})
	}
	t.Run("several, Enter on a server's row, then Down, Down, Enter", func(t *testing.T) {
		l, p, sub := openFormsSession(t)
		o := openIn(t, l, nil, nil)
		toolsAsked(t, l, p, toolsSeveral[len("\x1b[2J\x1b[H"):])
		o.look(t)
		// The Enter is taken as the answer; the program took it as a toggle
		// and its form stays: the keys after it are writes.
		keyed(t, l, sub, "\r")
		_ = p.Print(toolsSeveral)
		keyed(t, l, sub, "\x1b[B", "\x1b[B", "\r")
		if !l.Written() {
			t.Fatal("the keys after the Enter were taken as answers")
		}
		drawnAs(t, l, p, claudePrompt, isPrompt)
		for o.look(t) {
		}
		o.over(t)
		if l.Way() != session.WayTerminal || o.notes.Load() != 1 || o.asked.Load() != 0 {
			t.Fatalf("way %s, notes %d, starts asked %d", l.Way(), o.notes.Load(), o.asked.Load())
		}
	})
	t.Run("a named Escape and a key at once", func(t *testing.T) {
		l, p, sub := openFormsSession(t)
		o := openIn(t, l, nil, nil)
		toolsAsked(t, l, p, toolsScreen[len("\x1b[2J\x1b[H"):])
		o.look(t)
		keyed(t, l, sub, "named escape", "x")
		if !l.Written() {
			t.Fatal("the key after the Escape was taken as an answer")
		}
		// The program read the two as one key it ignores: its form stays.
		_ = p.Print(toolsScreen)
		deadline := time.Now().Add(30 * time.Second)
		for o.look(t) {
			if time.Now().After(deadline) {
				t.Fatal("the opening never ended")
			}
		}
		o.over(t)
		if l.Way() != session.WayTerminal || o.notes.Load() != 1 || o.asked.Load() != 0 {
			t.Fatalf("way %s, notes %d, starts asked %d", l.Way(), o.notes.Load(), o.asked.Load())
		}
	})
}

// The window made shorter while the question shows, before its answer or
// after it (a page's panel opening under the terminal as the question is
// asked): the program lays out its next frame at the new height, the
// question answered and gone from it, and the chat opens by itself. The
// answer's question is judged gone on that frame, laid out after the
// answer at the question's width (heldReadable): never an attention left
// asking a question no screen shows, which holds the opening for good.
func TestOpeningThroughTheToolServersQuestionInAShorterWindow(t *testing.T) {
	for _, c := range []struct {
		name        string
		beforeEnter bool
		redraw      bool
	}{
		{"made shorter before the Enter", true, false},
		{"made shorter before the Enter, the form drawn again as it ends", true, true},
		{"made shorter after the Enter, the form drawn again as it ends", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, p, sub := openFormsSession(t)
			o := openIn(t, l, nil, nil)
			screen := toolsScreen[len("\x1b[2J\x1b[H"):]
			toolsAsked(t, l, p, screen)
			o.look(t)
			if c.beforeEnter {
				if err := l.Resize(sub, 80, 20); err != nil {
					t.Fatal(err)
				}
			}
			keyed(t, l, sub, "\r")
			if !c.beforeEnter {
				if err := l.Resize(sub, 80, 20); err != nil {
					t.Fatal(err)
				}
			}
			if c.redraw {
				// A resize noted while the form was up draws it once more as
				// the form ends, in one synchronized update.
				_ = p.Print("\x1b[?2026h\x1b[1;1H\x1b[J" + screen + "\x1b[?2026l")
			}
			if l.Written() {
				t.Fatal("an answer was taken for a write")
			}
			// Erased from its first cell, then its prompt: laid out at the new height.
			_ = p.Print("\x1b[1;1H\x1b[J")
			drawnAs(t, l, p, claudePrompt, isPrompt)
			waitTrue(t, "the answered question withdrawn", func() bool { return l.Info().Attention.State != session.AttentionNeedsInput })
			for o.look(t) {
			}
			o.over(t)
			if l.Way() != session.WayProtocol || o.notes.Load() != 0 {
				t.Fatalf("way %s, notes %d", l.Way(), o.notes.Load())
			}
		})
	}
}

// The window made shorter once the program has erased its form and drawn
// its prompt, which draws nothing for a resize: the frame it laid out
// after the answer, at the question's width, shows no question, and the
// chat opens by itself.
func TestOpeningThroughTheToolServersQuestionMadeShorterAtThePrompt(t *testing.T) {
	l, p, sub := openFormsSession(t)
	o := openIn(t, l, nil, nil)
	toolsAsked(t, l, p, toolsScreen[len("\x1b[2J\x1b[H"):])
	o.look(t)
	keyed(t, l, sub, "\r")
	// Erased from its first cell and its prompt drawn, then the resize at
	// once, before the screen's quiet look judges the question gone.
	_ = p.Print("\x1b[1;1H\x1b[J" + claudePrompt)
	if err := l.Resize(sub, 80, 20); err != nil {
		t.Fatal(err)
	}
	waitTrue(t, "the answered question withdrawn", func() bool { return l.Info().Attention.State != session.AttentionNeedsInput })
	for o.look(t) {
	}
	o.over(t)
	if l.Way() != session.WayProtocol || o.notes.Load() != 0 {
		t.Fatalf("way %s, notes %d", l.Way(), o.notes.Load())
	}
}
