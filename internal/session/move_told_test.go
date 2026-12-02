package session

import (
	"bytes"
	"sync"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// Every move is told to every window as it begins, whatever began it: a
// noted move the session makes at its first turn's end, and a move another
// window pressed. With the move held after the terminal's process ended
// and before the chat's start, the window's last way message says the
// terminal with moving and nothing noted or waiting; a window that joins
// then is welcomed moving; the way message at the move's end says the chat
// and moving no more.
func TestEveryMoveIsToldAsItBegins(t *testing.T) {
	for _, noted := range []bool{true, false} {
		name := "a move another window pressed"
		if noted {
			name = "a move noted until the first turn's end"
		}
		t.Run(name, func(t *testing.T) {
			s := launched(t, Info{})
			sub, sink := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Ada", Owner: true, ViewerSocket: true})
			held, gate := make(chan struct{}), make(chan struct{})
			var open sync.Once
			release := func() { open.Do(func() { close(gate) }) }
			// A failure before the release lets the move go before the
			// session's own cleanup stops it.
			t.Cleanup(release)
			f := sessiontest.NewFakeProtocol()
			m := MoveStarts{Protocol: f.Start(), AfterOldExit: func() { close(held); <-gate }}
			if noted {
				if _, err := s.NoteWay(WayProtocol, m); err != nil {
					t.Fatal(err)
				}
				s.SetAttention(AttentionWorking, "", SourceAPI)
				s.SetAttention(AttentionDone, "a turn of its own", SourceAPI)
			} else {
				s.SetAttention(AttentionDone, "a turn of its own", SourceAPI)
				if _, err := s.SwapWay(WayProtocol, m); err != nil {
					t.Fatal(err)
				}
			}
			<-held
			drainedOf(t, sub)
			ways := wayMessages(sink)
			if len(ways) == 0 {
				t.Fatal("no way message as the move began")
			}
			if noted && (len(ways) < 2 || ways[0]["noted"] != proto.WayProtocol) {
				t.Fatalf("the noted move was not told first: %v", ways)
			}
			last := ways[len(ways)-1]
			if last["way"] != proto.WayTerminal || last["moving"] != true || last["noted"] != nil || last["why"] != nil {
				t.Fatalf("the way message as the move is under way: %v (all %v)", last, ways)
			}
			_, late := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Bo", Owner: true, ViewerSocket: true})
			if w := welcomeOf(t, late); !bytes.Contains(w, []byte(`"moving":true`)) || bytes.Contains(w, []byte(`"noted"`)) {
				t.Fatalf("a window welcomed during the move: %s", w)
			}
			release()
			settled(t, s)
			drainedOf(t, sub)
			ways = wayMessages(sink)
			if end := ways[len(ways)-1]; end["way"] != proto.WayProtocol || end["moving"] != nil {
				t.Fatalf("the way message at the move's end: %v", end)
			}
		})
	}
}

// A way message never says a move under way beside a noted one.
func TestAWayMessageIsNeverMovingAndNoted(t *testing.T) {
	if _, err := proto.EncodeWay(proto.Way{Way: proto.WayTerminal, Noted: proto.WayProtocol, Moving: true}); err == nil {
		t.Fatal("moving beside noted was encoded")
	}
	if _, err := proto.EncodeWay(proto.Way{Way: proto.WayTerminal, Moving: true}); err != nil {
		t.Fatal(err)
	}
}
