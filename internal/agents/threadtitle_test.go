package agents

import (
	"slices"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/catalog"
)

// A Codex launch whose chat may take its conversation up asks for the
// shown thread's id last in its window title, in place of the title
// Codex's Inject asks for and nowhere else; an argv without that title is
// left as it is.
func TestThreadTitleArgsAsksForTheShownThread(t *testing.T) {
	a, ok := Get("codex")
	if !ok {
		t.Fatal("no codex adapter")
	}
	argv, _ := a.Inject("/hooks", catalog.Signal{Kind: catalog.SignalHook})
	got, replaced := ThreadTitleArgs(argv)
	if !replaced {
		t.Fatalf("Codex's argv %q holds no title to replace", argv)
	}
	want := slices.Clone(argv)
	want[slices.Index(want, codexTerminalTitle)] = `tui.terminal_title=["activity","run-state","thread-id"]`
	if !slices.Equal(got, want) || !slices.Contains(argv, codexTerminalTitle) {
		t.Fatalf("argv\n%q\nwant\n%q (the launch's own left as it was)", got, want)
	}
	for _, other := range [][]string{nil, {"--settings", "/hooks/claude.json"}, {codexTerminalTitle}, {"-c", "tui.terminal_title=[]"}} {
		if got, replaced := ThreadTitleArgs(other); replaced || !slices.Equal(got, other) {
			t.Fatalf("%q became %q, %v", other, got, replaced)
		}
	}
}
