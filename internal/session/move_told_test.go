package session

import (
	"bytes"
	"sync"
	"sync/atomic"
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

// Neither a way message nor a welcome ever says a move under way beside a
// noted one: the wire refuses such a way message, and where the session
// builds either, a state that holds both (forced here, as no path makes
// it) is told as the move under way alone.
func TestAWayMessageIsNeverMovingAndNoted(t *testing.T) {
	if _, err := proto.EncodeWay(proto.Way{Way: proto.WayTerminal, Noted: proto.WayProtocol, Moving: true}); err == nil {
		t.Fatal("moving beside noted was encoded")
	}
	if _, err := proto.EncodeWay(proto.Way{Way: proto.WayTerminal, Moving: true}); err != nil {
		t.Fatal(err)
	}
	s := launched(t, Info{})
	s.mu.Lock()
	s.moveDone, s.noted, s.notedWhy = make(chan struct{}), WayProtocol, MovesToChatWords
	way := s.wayFrameLocked("", false, false)
	s.mu.Unlock()
	_, sink := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Ada", Owner: true, ViewerSocket: true})
	welcome := welcomeOf(t, sink)
	s.mu.Lock()
	s.moveDone, s.noted, s.notedWhy = nil, "", ""
	s.mu.Unlock()
	if !bytes.Contains(welcome, []byte(`"moving":true`)) || bytes.Contains(welcome, []byte(`"noted"`)) {
		t.Fatalf("the welcome: %s", welcome)
	}
	m := decodeControl(t, way)
	if m["t"] != proto.CtlWay || m["moving"] != true || m["noted"] != nil || m["why"] != nil {
		t.Fatalf("the way message: %v", m)
	}
}

// A noted move the gate refuses at its last look, before the terminal's
// stop, has its note put back as the move is marked over, in one hold: a
// window that attaches while the move unwinds (held at the seam after the
// refusal) is welcomed moving and not noted, and is then told the note,
// moving no more; no way message either window is sent says both.
func TestANotedMoveRefusedAtItsLastLookIsNeverToldMovingAndNoted(t *testing.T) {
	s, p := gatedMovable(t)
	m, f, ts := gateStarts(t)
	out(p, threadTitle(convA))
	sub, sink := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Ada", Owner: true, ViewerSocket: true})
	s.SetAttention(AttentionWorking, "", SourceAPI)
	if st, err := s.SwapWay(WayProtocol, m); err != nil || st.Noted != WayProtocol {
		t.Fatalf("the press during the turn: %+v %v", st, err)
	}
	var looks atomic.Int32
	look := func() {
		if looks.Add(1) == 1 {
			out(p, otherProgram)
		}
	}
	s.beforeGateLook.Store(&look)
	var late *Subscription
	lateSink := newChanSink(false)
	var lateErr error
	refused := make(chan struct{})
	after := func() {
		defer close(refused)
		late, lateErr = s.AttachWith(AttachOptions{Role: RoleControl, Name: "Bo", Owner: true, ViewerSocket: true}, lateSink)
	}
	s.afterGateRefused.Store(&after)
	s.SetAttention(AttentionDone, "the turn's end", SourceAPI)
	gateWait(t, refused, "the gate's refusal before the stop")
	s.afterGateRefused.Store(nil)
	if lateErr != nil {
		t.Fatal(lateErr)
	}
	t.Cleanup(func() { s.Detach(late) })
	settled(t, s)
	if to, why := s.Noted(); to != WayProtocol || why != CannotTellWords {
		t.Fatalf("after the refusal: noted %q %q", to, why)
	}
	if w := welcomeOf(t, lateSink); !bytes.Contains(w, []byte(`"moving":true`)) || bytes.Contains(w, []byte(`"noted"`)) {
		t.Fatalf("a window welcomed while the move unwound: %s", w)
	}
	drainedOf(t, sub)
	drainedOf(t, late)
	for name, k := range map[string]*chanSink{"the window attached before": sink, "the window attached during the unwinding": lateSink} {
		ways := wayMessages(k)
		for _, w := range ways {
			if w["moving"] != nil && w["noted"] != nil {
				t.Fatalf("%s was told moving beside noted: %v", name, w)
			}
		}
		if len(ways) == 0 {
			t.Fatalf("%s was told no way message", name)
		}
		if end := ways[len(ways)-1]; end["noted"] != proto.WayProtocol || end["moving"] != nil || end["why"] != CannotTellWords {
			t.Fatalf("%s was told last: %v", name, end)
		}
	}
	untouched(t, s, p, f, ts)
}
