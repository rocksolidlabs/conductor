package crew

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A person's opening in Chat (OpenInChat), over a session that opens in
// Chat in a fake terminal drawn as Claude Code draws its screens. Every
// look is a tick the test hands, and each is seen to end (Opening.Looked)
// before the test judges it.

// openSession is a person's server session that opens in Chat, Claude
// Code's prompt shape and trust question known, and a controlling viewer.
func openSession(t *testing.T) (*session.Local, *sessiontest.FakeProc, *session.Subscription) {
	t.Helper()
	p := sessiontest.NewFakeProc()
	t.Cleanup(func() { p.End(0) })
	l := session.NewLocal(session.Info{ID: session.NewID(), Kind: session.KindServer, Cwd: t.TempDir(), Cols: 80, Rows: 24,
		AgentSession: &session.AgentSession{ID: "11111111-2222-4333-8444-555555555555", Source: session.AgentSessionSet}},
		p, session.Options{Log: quietLog, PromptShape: claudeShape(t), TrustPattern: claudeTrust, TrustAnswers: trustChoices, Opens: true})
	t.Cleanup(func() { _ = l.Stop(context.Background()) })
	sub, err := l.Attach("", session.RoleControl, "", 80, 24, nopSink{})
	if err != nil {
		t.Fatal(err)
	}
	return l, p, sub
}

// opening is OpenInChat under way on a session, its looks the test's.
type opening struct {
	ticks  chan time.Time
	looked chan int
	done   chan struct{}
	notes  atomic.Int32
	asked  atomic.Int32
	chat   *sessiontest.FakeProtocol
	terms  atomic.Int32
}

// openIn starts OpenInChat on l; refuse, when set, is its starts'
// refusal, and chatErr what its chat's start answers.
func openIn(t *testing.T, l *session.Local, refuse error, chatErr error) *opening {
	t.Helper()
	return openInWith(t, l, refuse, chatErr, nil)
}

// openInWith is openIn with the opening's seam before an end on a prefix
// left unresolved (Opening.BeforeUnresolvedEnd).
func openInWith(t *testing.T, l *session.Local, refuse error, chatErr error, beforeUnresolvedEnd func()) *opening {
	t.Helper()
	o := &opening{ticks: make(chan time.Time), looked: make(chan int, 1), done: make(chan struct{}), chat: sessiontest.NewFakeProtocol()}
	o.chat.BeginErr = chatErr
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		<-o.done
	})
	go func() {
		defer close(o.done)
		OpenInChat(ctx, l, Opening{
			Ticks:               o.ticks,
			Looked:              func(n int) { o.looked <- n },
			BeforeUnresolvedEnd: beforeUnresolvedEnd,
			Note:                func() { o.notes.Add(1) },
			Starts: func(context.Context) (session.MoveStarts, error) {
				o.asked.Add(1)
				if refuse != nil {
					return session.MoveStarts{}, refuse
				}
				return session.MoveStarts{Protocol: o.chat.Start(), Gone: session.GroupGone, Terminal: func(context.Context, string, uint16, uint16) (session.Process, error) {
					o.terms.Add(1)
					p := sessiontest.NewFakeProc()
					t.Cleanup(func() { p.End(0) })
					return p, nil
				}}, nil
			},
		})
	}()
	return o
}

// look hands the opening one tick and waits for that look's end: false
// once the opening's operation has returned instead.
func (o *opening) look(t *testing.T) bool {
	t.Helper()
	select {
	case o.ticks <- time.Now():
	case <-o.done:
		return false
	}
	select {
	case <-o.looked:
		return true
	case <-time.After(30 * time.Second):
		t.Fatal("a look never ended")
		return false
	}
}

// over waits for the opening's operation to return; the bound bounds a
// hang.
func (o *opening) over(t *testing.T) {
	t.Helper()
	select {
	case <-o.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the opening's operation never returned")
	}
}

// drawnAs waits until the session's screen reads as want says.
func drawnAs(t *testing.T, l *session.Local, p *sessiontest.FakeProc, screen string, want func(session.Reading) bool) {
	t.Helper()
	_ = p.Print("\x1b[2J\x1b[H" + screen)
	deadline := time.Now().Add(10 * time.Second)
	for !want(l.ReadPrompt()) {
		if time.Now().After(deadline) {
			t.Fatalf("the screen never read so: %q", screen)
		}
		time.Sleep(time.Millisecond)
	}
}

// claudePrompt is Claude Code's prompt at rest, as drawClaudePrompt draws
// it.
var claudePrompt = claudePromptFrame + claudeRule + "\r\n❯ \r\n" + claudeRule + "\r\n  ? for shortcuts"

var (
	isPrompt   = func(r session.Reading) bool { return r.Prompt() }
	isQuestion = func(r session.Reading) bool { return r.Question() }
	isOther    = func(r session.Reading) bool { return !r.Prompt() && !r.Question() }
)

// An untouched opening: the prompt read at a look, the fresh move made,
// a chat on a new conversation with nothing sent to it, the opening over
// and nothing noted. One reading of the screen per look, and no look after
// the end.
func TestOpeningMovesAtThePrompt(t *testing.T) {
	l, p, _ := openSession(t)
	drawnAs(t, l, p, claudePrompt, isPrompt)
	o := openIn(t, l, nil, nil)
	before := l.PromptReadsForTest()
	if !o.look(t) {
		t.Fatal("the operation ended before its first look")
	}
	o.over(t)
	if got := l.PromptReadsForTest() - before; got != 1 {
		t.Fatalf("%d readings in the look", got)
	}
	if l.Way() != session.WayProtocol || o.chat.StartedOn() == "" || o.chat.StartedOn() != l.Info().AgentSession.ID || len(o.chat.Sent()) != 0 {
		t.Fatalf("way %s, chat on %q, sent %v", l.Way(), o.chat.StartedOn(), o.chat.Sent())
	}
	if opens, _ := l.Opening(); opens || o.notes.Load() != 0 {
		t.Fatalf("opens %v, notes %d", opens, o.notes.Load())
	}
	if o.look(t) {
		t.Fatal("a look after the end")
	}
}

// The terminal is shown once a screen that is neither the prompt nor a
// question has held for notPromptLooks looks in a row: at the eighth look,
// the eighth tick handed, not the seventh. Nothing ends.
func TestCountRevealsAtItsLook(t *testing.T) {
	l, p, _ := openSession(t)
	drawnAs(t, l, p, " ▐▛███▜▌   Claude Code\r\n\r\n   Loading…", isOther)
	o := openIn(t, l, nil, nil)
	for n := 1; n <= notPromptLooks; n++ {
		if !o.look(t) {
			t.Fatalf("the operation ended at look %d", n)
		}
		opens, shown := l.Opening()
		if !opens || shown != (n == notPromptLooks) {
			t.Fatalf("look %d: opens %v shown %v", n, opens, shown)
		}
	}
}

// What ends an opening: a write, a press of Terminal, an attention that
// asks a person from any source but a recognised startup question (the
// agent's own, the screen's pattern, the status's, a question's), its
// starts refused, its chat's failed start, the session's end. Each but a
// press of Terminal and the session's end notes the move once; none moves.
func TestOpeningEndsOn(t *testing.T) {
	for _, c := range []struct {
		name   string
		refuse error
		chat   error
		act    func(t *testing.T, l *session.Local, p *sessiontest.FakeProc, sub *session.Subscription)
		noted  bool
		source string
	}{
		{name: "a write", noted: true, act: func(t *testing.T, l *session.Local, _ *sessiontest.FakeProc, sub *session.Subscription) {
			if err := l.Input(sub, []byte("x")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a press of Terminal", act: func(t *testing.T, l *session.Local, _ *sessiontest.FakeProc, _ *session.Subscription) {
			if _, err := l.SwapWay(session.WayTerminal, session.MoveStarts{}); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "the agent's own asking", noted: true, act: asks(session.SourceAPI), source: session.SourceAPI},
		{name: "the screen's pattern", noted: true, act: asks(session.SourcePattern), source: session.SourcePattern},
		{name: "the status's wait", noted: true, act: asks(session.SourceStatus), source: session.SourceStatus},
		{name: "a question's", noted: true, act: asks(session.SourceQuestion), source: session.SourceQuestion},
		{name: "its starts refused", noted: true, refuse: errors.New("no chat"), act: prompted},
		{name: "its chat's failed start", noted: true, chat: errors.New("did not start"), act: prompted},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, p, sub := openSession(t)
			drawnAs(t, l, p, " ▐▛███▜▌   Claude Code\r\n\r\n   Loading…", isOther)
			o := openIn(t, l, c.refuse, c.chat)
			o.look(t)
			c.act(t, l, p, sub)
			o.look(t)
			if att := l.AgentAttention(); c.source != "" && att.State == session.AttentionNeedsInput && att.Source == c.source {
				// The attention still stands after the look: that look
				// ended the opening.
				if opens, _ := l.Opening(); opens {
					t.Fatalf("the opening lives at a look that saw the attention of %s", c.source)
				}
			}
			for o.look(t) {
			}
			o.over(t)
			if opens, _ := l.Opening(); opens || l.Way() != session.WayTerminal {
				t.Fatalf("opens %v way %s", opens, l.Way())
			}
			if want := map[bool]int32{true: 1, false: 0}[c.noted]; o.notes.Load() != want {
				t.Fatalf("noted %d times, want %d", o.notes.Load(), want)
			}
		})
	}
	t.Run("the session's end", func(t *testing.T) {
		l, p, _ := openSession(t)
		o := openIn(t, l, nil, nil)
		p.End(0)
		o.over(t)
		if o.notes.Load() != 0 {
			t.Fatal("noted at the session's end")
		}
	})
}

// asks raises an attention that asks a person, from source.
func asks(source string) func(*testing.T, *session.Local, *sessiontest.FakeProc, *session.Subscription) {
	return func(_ *testing.T, l *session.Local, _ *sessiontest.FakeProc, _ *session.Subscription) {
		l.SetAttention(session.AttentionNeedsInput, "waits for a person", source)
	}
}

// prompted draws the prompt.
func prompted(t *testing.T, l *session.Local, p *sessiontest.FakeProc, _ *session.Subscription) {
	drawnAs(t, l, p, claudePrompt, isPrompt)
}

// The supported histories with a startup question: drawn, the terminal
// is shown from the reading (before any attention is raised); answered by
// its own choice or one dialog key and the prompt then read, the opening
// moves; gone with nothing the exemption took, it ends and notes the move.
// A report's prefix left unresolved holds the move a look, one reading,
// no second look in it.
func TestOpeningThroughItsQuestion(t *testing.T) {
	for _, how := range []string{"its choice", "one key"} {
		t.Run("answered by "+how, func(t *testing.T) {
			l, p, sub := openSession(t)
			o := openIn(t, l, nil, nil)
			drawnAs(t, l, p, claudeTrustScreen[len("\x1b[2J\x1b[H"):], isQuestion)
			o.look(t)
			if opens, shown := l.Opening(); !opens || !shown {
				t.Fatalf("at the question: opens %v shown %v", opens, shown)
			}
			if how == "its choice" {
				deadline := time.Now().Add(10 * time.Second)
				for l.Info().Attention.Source != session.SourceTrust {
					if time.Now().After(deadline) {
						t.Fatal("the question never asked")
					}
					time.Sleep(time.Millisecond)
				}
				if err := l.AnswerInput(context.Background(), sub, l.Info().Attention.ID, []byte(trustAnswerKeys)); err != nil {
					t.Fatal(err)
				}
			} else if err := l.Input(sub, []byte("\r")); err != nil {
				t.Fatal(err)
			}
			if l.Written() {
				t.Fatal("the answer was taken for a write")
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
	t.Run("gone with nothing written to it", func(t *testing.T) {
		l, p, _ := openSession(t)
		o := openIn(t, l, nil, nil)
		drawnAs(t, l, p, claudeTrustScreen[len("\x1b[2J\x1b[H"):], isQuestion)
		o.look(t)
		drawnAs(t, l, p, claudePrompt, isPrompt)
		for o.look(t) {
		}
		o.over(t)
		if l.Way() != session.WayTerminal || o.notes.Load() != 1 || o.asked.Load() != 0 {
			t.Fatalf("way %s, notes %d, starts asked %d", l.Way(), o.notes.Load(), o.asked.Load())
		}
	})
	t.Run("a report's prefix unresolved", func(t *testing.T) {
		l, p, sub := openSession(t)
		drawnAs(t, l, p, claudePrompt, isPrompt)
		o := openIn(t, l, nil, nil)
		if err := l.Input(sub, []byte("\x1b[12;4")); err != nil {
			t.Fatal(err)
		}
		before := l.PromptReadsForTest()
		o.look(t)
		if got := l.PromptReadsForTest() - before; got != 1 || l.Way() != session.WayTerminal || o.asked.Load() != 1 {
			t.Fatalf("readings %d, way %s, starts asked %d", got, l.Way(), o.asked.Load())
		}
		if err := l.Input(sub, []byte("0R")); err != nil {
			t.Fatal(err)
		}
		for o.look(t) {
		}
		o.over(t)
		if l.Way() != session.WayProtocol {
			t.Fatalf("way %s", l.Way())
		}
	})
}
