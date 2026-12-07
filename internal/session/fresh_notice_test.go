package session

import (
	"slices"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// notices are the transcript's notice entries' words.
func notices(t *testing.T, s *Local) []string {
	t.Helper()
	var out []string
	for _, e := range allEntries(t, s) {
		if e.Kind == EntryNotice {
			out = append(out, e.Words)
		}
	}
	return out
}

// statusLines are the activity's status lines.
func statusLines(s *Local) []string {
	var out []string
	for _, e := range s.Activity() {
		if e.Type == ActivityStatus {
			out = append(out, e.Message)
		}
	}
	return out
}

// A move that starts fresh says nothing in the chat: a session that opens
// in Chat moves to its fresh chat with no notice; that chat, never having
// taken a message, goes back to a terminal started afresh with no notice;
// and a press of Chat on that untouched terminal moves to a fresh chat
// again with no notice. The activity still says each press's move.
func TestAFreshMoveLeavesNoNotice(t *testing.T) {
	s, p := openingSession(t, true, false)
	f, ts, fresh := sessiontest.NewFakeProtocol(), &terminals{}, &terminals{}
	ts.cleanup(t)
	fresh.cleanup(t)
	draw(t, s, p, claudePromptRow(""))
	if err := s.OpenFresh(s.ReadPrompt(), freshStarts(f, ts, fresh)); err != nil {
		t.Fatalf("OpenFresh = %v", err)
	}
	if got := notices(t, s); len(got) != 0 {
		t.Fatalf("after the opening's move: %q", got)
	}
	// (b) Terminal: the unused chat goes back to a terminal started afresh.
	if st, err := s.SwapWay(WayTerminal, freshStarts(f, ts, fresh)); err != nil || !st.Moving {
		t.Fatalf("Terminal: %+v %v", st, err)
	}
	settled(t, s)
	if s.Way() != WayTerminal || len(fresh.started()) != 1 {
		t.Fatalf("way %s, fresh terminals %v", s.Way(), fresh.started())
	}
	if got := notices(t, s); len(got) != 0 {
		t.Fatalf("after the way back to a fresh terminal: %q", got)
	}
	// (a) Chat on that untouched terminal: a fresh move again.
	fresh.mu.Lock()
	tp := fresh.procs[0]
	fresh.mu.Unlock()
	draw(t, s, tp, claudePromptRow(""))
	again := sessiontest.NewFakeProtocol()
	m := freshStarts(again, ts, fresh)
	st, err := s.SwapWay(WayProtocol, MoveStarts{Protocol: sessiontest.NewFakeProtocol().Start(), Terminal: ts.start, Gone: GroupGone, Fresh: &m})
	if err != nil || !st.Moving {
		t.Fatalf("Chat: %+v %v", st, err)
	}
	settled(t, s)
	if s.Way() != WayProtocol || again.StartedOn() == "" {
		t.Fatalf("way %s, the fresh chat on %q", s.Way(), again.StartedOn())
	}
	if got := notices(t, s); len(got) != 0 {
		t.Fatalf("after the press's fresh move: %q", got)
	}
	if lines := statusLines(s); !slices.Contains(lines, MovedToTerminalWords) || !slices.Contains(lines, MovedToChatWords) {
		t.Fatalf("the activity: %q", lines)
	}
}
