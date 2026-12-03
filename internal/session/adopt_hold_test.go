package session

import (
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A crew's hold (ReserveAdoption) on the moves the session makes itself: a
// noted move waits for it to be let go, and so does a chat's own way back
// to its terminal; both are made once it is.

func TestANotedMoveWaitsForACrewsHold(t *testing.T) {
	s := launched(t, Info{})
	release, err := s.ReserveAdoption()
	if err != nil {
		t.Fatal(err)
	}
	f := sessiontest.NewFakeProtocol()
	if _, err := s.NoteWay(WayProtocol, MoveStarts{Protocol: f.Start()}); err != nil {
		t.Fatal(err)
	}
	s.SetAttention(AttentionWorking, "", SourceAPI)
	s.SetAttention(AttentionDone, "a turn of its own", SourceAPI)
	if to, why := s.Noted(); s.Moving() || to != WayProtocol || why != MovesToChatWords {
		t.Fatalf("during the hold: moving %v, noted %q %q", s.Moving(), to, why)
	}
	if _, err := s.ReserveAdoption(); err != ErrAdopting {
		t.Fatalf("a second hold: %v", err)
	}
	release()
	release()
	settled(t, s)
	if s.Way() != WayProtocol {
		t.Fatalf("after the hold: way %q", s.Way())
	}
}

func TestAChatsWayBackWaitsForACrewsHold(t *testing.T) {
	s, _ := movable(t, 0)
	ts := &terminals{}
	ts.cleanup(t)
	f := sessiontest.NewFakeProtocol()
	toChat(t, s, f, ts)
	release, err := s.ReserveAdoption()
	if err != nil {
		t.Fatal(err)
	}
	f.Fail(notSignedIn{})
	moveWaitFor(t, "the way back held", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.backAfter != nil
	})
	if s.Moving() || s.Way() != WayProtocol || s.Info().Status.Ended() {
		t.Fatalf("during the hold: moving %v, way %q, status %q", s.Moving(), s.Way(), s.Info().Status)
	}
	release()
	moveWaitFor(t, "the way back", func() bool { return !s.Moving() && s.Way() == WayTerminal })
	if got := ts.started(); len(got) != 1 || got[0] != "conv-1" || s.Info().Status.Ended() {
		t.Fatalf("the terminal back on %v, status %q", got, s.Info().Status)
	}
}
