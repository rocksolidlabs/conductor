package session

import (
	"context"
	"regexp"
	"slices"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// Conversations a Codex terminal may show, each named apart in its first
// 29 characters (the part a title holds), in the order the lowest-id policy
// ranks them: y < x < l < a < h.
const (
	convY = "01970000-0000-7000-8000-0000000000f1"
	convX = "01980000-0000-7000-8000-0000000000e1"
	convL = "01990000-0000-7000-8000-0000000000d1"
	convA = "019a0000-0000-7000-8000-0000000000a1"
	convH = "019b0000-0000-7000-8000-0000000000b1"
)

// threadTitle is Codex's window title at rest naming conv, as 0.172.0
// writes it with tui.terminal_title=["activity","run-state","thread-id"]:
// the id cut to 29 characters and "...".
func threadTitle(conv string) string { return "\x1b]0;Ready | " + conv[:29] + "...\x07" }

// codexTerminal is a Codex terminal's Options under test: its working title
// (the built-in's), and, gated, its moves to Chat held to the conversation
// its title names.
func codexTerminal(gated bool) Options {
	o := quiet(Options{ScrollbackBytes: 4096})
	o.WorkingTitle = regexp.MustCompile(catalog.CodexWorkingTitle)
	o.ThreadGate, o.ThreadTitle = gated, gated
	return o
}

// baseStep is one step of the stream the kept conversation is judged over:
// a window title written by the terminal, or a turn's report of a
// conversation, as the server hands it to the session.
type baseStep struct {
	title  string
	report string
}

// keptOver feeds steps to a Codex terminal session made with opts and
// answers the kept conversation after each step, then the conversation a
// move to Chat at rest starts on when a report of convY lands between the
// terminal's stop and the chat's start.
func keptOver(t *testing.T, opts Options, steps []baseStep) ([]string, string) {
	t.Helper()
	p := newFakeProc()
	s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24}, p, opts)
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	var kept []string
	for _, st := range steps {
		if st.title != "" {
			out(p, st.title)
		}
		if st.report != "" {
			s.ReportAgentSession(st.report, PolicyLowest, true)
		}
		id := ""
		if as := s.Info().AgentSession; as != nil {
			id = as.ID
		}
		kept = append(kept, id)
	}
	s.SetAttention(AttentionDone, "a turn of its own", SourceAPI)
	out(p, threadTitle(s.Info().AgentSession.ID))
	f := sessiontest.NewFakeProtocol()
	ts := &terminals{}
	ts.cleanup(t)
	m := MoveStarts{Protocol: f.Start(), Terminal: ts.start, Gone: GroupGone,
		AfterOldExit: func() { s.ReportAgentSession(convY, PolicyLowest, true) }}
	if _, err := s.SwapWay(WayProtocol, m); err != nil {
		t.Fatalf("the move to Chat: %v", err)
	}
	settled(t, s)
	return kept, f.StartedOn()
}

// THE BASE IS UNCHANGED (the gate's design, test 2): a fixed stream of
// window titles and turns' reports (lower ids, larger ids, a late one, while
// the title names another thread, with no title, with another program's
// title) leaves the same kept conversation after each step whether the
// session holds its moves to the conversation its title names or not; and a
// move that passes resumes the conversation read where it always is, after
// the terminal's stop (a report landing between the stop and the start is
// the one resumed).
func TestTheKeptConversationIsTheReportsAlone(t *testing.T) {
	steps := []baseStep{
		{title: threadTitle(convA)},
		{report: convA},
		{title: threadTitle(convH)},
		{report: convH},
		{report: convL},
		{title: "\x1b]0;notes.txt - vim\x07"},
		{report: convA},
		{title: "\x1b]0;Ready\x07"},
		{title: threadTitle(convL)},
		{report: convX},
		{title: threadTitle(convH)},
		{report: convH},
	}
	want := []string{"", convA, convA, convA, convL, convL, convL, convL, convL, convX, convX, convX}
	for _, gated := range []bool{false, true} {
		kept, resumed := keptOver(t, codexTerminal(gated), steps)
		if !slices.Equal(kept, want) {
			t.Errorf("gate %v: kept\n%q\nwant\n%q", gated, kept, want)
		}
		if resumed != convY {
			t.Errorf("gate %v: the move resumed %q, want %q, the conversation as it stands after the stop", gated, resumed, convY)
		}
	}
}
