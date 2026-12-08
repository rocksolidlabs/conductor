package crew

import (
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// Claude Code's question about a folder's tool servers, held as the
// catalog's startup question for Claude Code: a member waits at it, and a
// person's opening in Chat holds at it.

// claudeWatch is Claude Code's recipe compiled as the server starts its
// sessions with it.
func claudeWatch(t *testing.T) agents.Watch {
	t.Helper()
	claude, _ := catalog.Default().Get("claude")
	w, err := agents.CompileRecipe(agents.Recipe(claude))
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// toolsHeldLine is the run's log line of member lead held at the question,
// and toolsMoveHeldLine that of a member of a Chat run, whose move waits.
const (
	toolsHeldLine     = `lead asks "New MCP server found in this project": answer it in lead's terminal; its prompt waits`
	toolsMoveHeldLine = `lead asks "New MCP server found in this project": answer it in lead's terminal; once answered, it moves to a chat at its prompt`
)

// A member whose agent opens on Claude Code's question about a folder's
// tool servers waits at it as at any startup question: the session asks
// it, with no choices; the run's log says, once, that the member asks it
// and to answer it in its terminal; nothing is typed into it. A member of
// a Chat run is not moved to its chat while it shows, the run's log saying
// once that it asks it and moves once it is answered, and nothing is typed
// into it either.
func TestAMemberWaitsAtTheToolServersQuestion(t *testing.T) {
	t.Run("in its terminal", func(t *testing.T) {
		e, fl := newEngine(t)
		fl.questions = claudeWatch(t).Questions
		fl.onLaunch = func(_ string, p *sessiontest.FakeProc, _ *session.Local) { _ = p.Print(toolsScreen) }
		run, err := e.Launch(t.Context(), testCrew(immediate("lead", "Plan it.")))
		if err != nil {
			t.Fatal(err)
		}
		waitLogged(t, e, run.ID, "lead asks", 1, 10*time.Second)
		if got := asksLines(t, e, run.ID); len(got) != 1 || got[0] != toolsHeldLine {
			t.Fatalf("the run's log says %q, want %q", got, toolsHeldLine)
		}
		l, p := fl.member("lead")
		att := l.Info().Attention
		if att.State != session.AttentionNeedsInput || att.Source != session.SourceTrust || len(att.Options) != 0 || !l.StartupInTerminal() {
			t.Fatalf("the member's attention %+v", att)
		}
		if got, _ := e.Get(run.ID); len(got.Members) != 1 || !got.Members[0].NeedsInput {
			t.Fatalf("the member %+v", got.Members)
		}
		if w := typed(p); len(w) != 0 {
			t.Fatalf("typed into the question: %q", w)
		}
	})
	t.Run("of a Chat run", func(t *testing.T) {
		dir := newRepo(t)
		sc := newScreens()
		name := attemptName("lead", "build", 1)
		sc.first[name] = toolsScreen
		e, fl, _ := chatEngine(t, sc)
		fl.questions = claudeWatch(t).Questions
		run := launchManaged(t, e, chatCrew(dir, work("build", "lead")))
		local := sessionOf(t, fl, name)
		waitTrue(t, "the question asked", func() bool {
			att := local.Info().Attention
			return att.State == session.AttentionNeedsInput && att.Source == session.SourceTrust && local.StartupInTerminal()
		})
		waitLogged(t, e, run.ID, "lead asks", 1, 10*time.Second)
		if got := asksLines(t, e, run.ID); len(got) != 1 || got[0] != toolsMoveHeldLine {
			t.Fatalf("the run's log says %q, want %q", got, toolsMoveHeldLine)
		}
		p := fl.procOf(name)
		if local.Way() != session.WayTerminal || len(fl.movesAsked()) != 0 || fl.chatsStarted() != 0 {
			t.Fatalf("moved at the question: way %s, %d moves", local.Way(), len(fl.movesAsked()))
		}
		if got := typed(p); len(got) != 0 {
			t.Fatalf("typed into the question: %q", got)
		}
		stopRun(t, e, run.ID)
	})
}

// openSessionWith is openSession whose session watches Claude Code's
// recipe, its startup questions among it.
func openSessionWith(t *testing.T, w agents.Watch) (*session.Local, *sessiontest.FakeProc, *session.Subscription) {
	t.Helper()
	p := sessiontest.NewFakeProc()
	t.Cleanup(func() { p.End(0) })
	o := session.Options{Log: quietLog, Opens: true}
	w.Apply(&o)
	l := session.NewLocal(session.Info{ID: session.NewID(), Kind: session.KindServer, Cwd: t.TempDir(), Cols: 80, Rows: 24,
		AgentSession: &session.AgentSession{ID: "11111111-2222-4333-8444-555555555555", Source: session.AgentSessionSet}}, p, o)
	t.Cleanup(func() { _ = l.Stop(t.Context()) })
	sub, err := l.Attach("", session.RoleControl, "", 80, 24, nopSink{})
	if err != nil {
		t.Fatal(err)
	}
	return l, p, sub
}

// A person's opening in Chat holds at Claude Code's question about a
// folder's tool servers: read from the screen as a startup question, the
// terminal is shown at the first look; nothing is sent to a chat while it
// shows. Answered by single dialog keys in the terminal (an arrow, then
// Enter), which are no write, and the prompt then drawn, the opening
// moves to a fresh chat. A write of more than one key at it is a write:
// the opening ends at its next look, the move noted, nothing started.
func TestAnOpeningHoldsAtTheToolServersQuestion(t *testing.T) {
	screen := toolsScreen[len("\x1b[2J\x1b[H"):]
	t.Run("answered by single keys", func(t *testing.T) {
		l, p, sub := openSessionWith(t, claudeWatch(t))
		o := openIn(t, l, nil, nil)
		drawnAs(t, l, p, screen, isQuestion)
		o.look(t)
		if opens, shown := l.Opening(); !opens || !shown {
			t.Fatalf("at the question: opens %v shown %v", opens, shown)
		}
		waitTrue(t, "the question asked", func() bool { return l.StartupInTerminal() })
		for range 3 {
			o.look(t)
		}
		if l.Way() != session.WayTerminal || o.asked.Load() != 0 || o.notes.Load() != 0 {
			t.Fatalf("at the question: way %s, starts asked %d, notes %d", l.Way(), o.asked.Load(), o.notes.Load())
		}
		for _, key := range []string{"\x1b[B", "\r"} {
			if err := l.Input(sub, []byte(key)); err != nil {
				t.Fatal(err)
			}
		}
		if l.Written() {
			t.Fatal("the dialog's keys were taken for a write")
		}
		drawnAs(t, l, p, claudePrompt, isPrompt)
		for o.look(t) {
		}
		o.over(t)
		if l.Way() != session.WayProtocol || o.notes.Load() != 0 {
			t.Fatalf("way %s, notes %d", l.Way(), o.notes.Load())
		}
	})
	t.Run("a write of more than one key", func(t *testing.T) {
		l, p, sub := openSessionWith(t, claudeWatch(t))
		o := openIn(t, l, nil, nil)
		drawnAs(t, l, p, screen, isQuestion)
		o.look(t)
		if err := l.Input(sub, []byte("\x1b[B\r")); err != nil {
			t.Fatal(err)
		}
		if !l.Written() {
			t.Fatal("two keys were not taken for a write")
		}
		for o.look(t) {
		}
		o.over(t)
		if opens, _ := l.Opening(); opens || l.Way() != session.WayTerminal || o.notes.Load() != 1 || o.asked.Load() != 0 {
			t.Fatalf("opens %v, way %s, notes %d, starts asked %d", opens, l.Way(), o.notes.Load(), o.asked.Load())
		}
	})
}
