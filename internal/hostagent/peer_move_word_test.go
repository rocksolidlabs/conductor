package hostagent

import (
	"context"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// The host link makes a peer's submit word with session.SubmitWord, as the
// server's socket does, so a line a move found written would be told
// unconfirmed there too (TestASubmitAMoveFoundWrittenIsToldUnconfirmed).
// But no move ends a host's chat: a session on another machine stays in
// its terminal, every press refused, and a chat that did not come by a
// move has no way back either. So on the host link no submit is ever
// finished by a move, and its peers hear what they always heard.
func TestAHostsChatIsNeverEndedByAMove(t *testing.T) {
	a, _, _, viewer := relayCredHost(t)
	a.opts.ServerIsOwners = true
	a.transcript.Store(true)
	f := sessiontest.NewFakeProtocol()
	f.ProtocolName, f.IsVerbatim = "claude-stream-json", true
	if err := sessiontest.EnterProtocol(a.local, f.Start()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.local.Stop(context.Background()) })
	viewer("0123456789abcdef", "")
	terminal := func(context.Context, string, uint16, uint16) (session.Process, error) {
		return sessiontest.NewFakeProc(), nil
	}
	_, err := a.local.SwapWay(session.WayTerminal, session.MoveStarts{Terminal: terminal})
	if err == nil || err.Error() != session.HostedStaysWords {
		t.Fatalf("a host's chat moved: %v", err)
	}
	if a.local.Way() != session.WayProtocol {
		t.Fatalf("way %s", a.local.Way())
	}
}
