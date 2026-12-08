package crew

import (
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// signedOut is a driver's Read error that sends a chat back to its
// terminal, as Claude Code's not-signed-in error does.
type signedOut struct{}

func (signedOut) Error() string        { return "The agent is not signed in; sign in from its terminal." }
func (signedOut) BackToTerminal() bool { return true }

// A member's prompt written to its chat, not yet acknowledged, when the
// chat goes back to its terminal by itself: the move finishes it as it
// finishes any message it finds (moving), so the prompt's send ends and
// the attempt fails with it; the member never waits for a turn of a chat
// that is gone.
func TestAPromptWrittenWhenItsChatGoesBackIsNotWaitedOn(t *testing.T) {
	dir := newRepo(t)
	e, fl, l := managedEngine(t)
	run := launchManaged(t, e, chatCrew(dir, work("build", "lead")))
	fp, local := chatOf(t, fl, attemptName("lead", "build", 1))
	sent(t, fp, 1)
	fp.Fail(signedOut{})
	row := l.attemptRowIn(t, run.ID, "build", 1, ledger.AttemptFailed)
	if !strings.Contains(row.Error, "sending its prompt") || !strings.Contains(row.Error, session.ErrMoving.Error()) {
		t.Fatalf("the attempt failed with %q", row.Error)
	}
	if local.Way() != session.WayTerminal {
		t.Fatalf("way %s", local.Way())
	}
	stopRun(t, e, run.ID)
}
