package crew

import (
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// TestAMembersPromptAfterTextInItsBoxIsTypedAndNotEntered: the member's box
// holds text the session never saw typed (a "/" its agent drew there), so
// its prompt is typed, and the box shows the prompt after that text: its
// Enter is left out (session.SubmitResult.TextBefore). The run's log says
// so once, as an error, the member is prompted and running, nothing is
// typed again, and a person's Enter in its terminal later reaches its
// agent, the turn the session held for a person given back and the
// member's reason for the Brakeman desk retired.
func TestAMembersPromptAfterTextInItsBoxIsTypedAndNotEntered(t *testing.T) {
	e, fl, _, subs := boxEngine(t, func(p *sessiontest.FakeProc, l *session.Local, sub *session.Subscription) {
		drawn(t, p, l, claudeBox("/", 4, false), "\u00a0/")
	})
	fl.echoWait = 30 * time.Second
	run, err := e.Launch(t.Context(), testCrew(immediate("lead", "Plan it.")))
	if err != nil {
		t.Fatal(err)
	}
	sub := <-subs
	l, p := fl.member("lead")
	text := readWrite(t, p)
	if !strings.Contains(text, "Plan it.") {
		t.Fatalf("the prompt's text: %q", text)
	}
	drawn(t, p, l, claudeBox("/"+text, 4+len([]rune(text)), false), "Plan it.")
	waitLogged(t, e, run.ID, TextBeforeWords("lead"), 1, 10*time.Second)
	if st := memberState(t, e, run.ID, "lead"); st.Status != MemberRunning || !st.TextBefore {
		t.Fatalf("the member: %+v", st)
	}
	if !l.TurnHeld() {
		t.Fatal("the session's turn is not held for a person")
	}
	select {
	case b := <-p.Input:
		t.Fatalf("written after the prompt's text: %q", b)
	default:
	}
	keys(t, l, sub, "\r")
	if got := readWrite(t, p); got != "\r" {
		t.Fatalf("the person's Enter: %q", got)
	}
	waitTrue(t, "the turn given back", func() bool { return !l.TurnHeld() })
	waitTrue(t, "the member's reason retired", func() bool { return !memberState(t, e, run.ID, "lead").TextBefore })
	if n := logCount(t, e, run.ID, TextBeforeWords("lead")); n != 1 {
		t.Fatalf("the run's log says it %d times", n)
	}
	if got := typed(p); len(got) != 0 {
		t.Fatalf("typed again: %q", got)
	}
}
