package session

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A move cut short by the session's end is still told over: every window
// attached through it is sent the way message without moving once, after
// the session's ended status, whichever way out the move took (a Stop
// during it, an old process not proven gone, both starts failing, and a
// crew member's fresh move whose starts both fail).
func TestAMoveThatEndsTheSessionIsToldOver(t *testing.T) {
	failed := errors.New("no chat")
	noChat := ProtocolStart(func(context.Context, string) (Child, Protocol, error) { return nil, nil, failed })
	t.Run("a Stop during the move", func(t *testing.T) {
		s, _ := movable(t, 0)
		sub, sink := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Ada", Owner: true, ViewerSocket: true})
		held, gate := make(chan struct{}), make(chan struct{})
		var open sync.Once
		release := func() { open.Do(func() { close(gate) }) }
		t.Cleanup(release)
		f := sessiontest.NewFakeProtocol()
		if _, err := s.SwapWay(WayProtocol, MoveStarts{Protocol: f.Start(), AfterOldExit: func() { close(held); <-gate }}); err != nil {
			t.Fatal(err)
		}
		<-held
		stopped := make(chan error, 1)
		go func() { stopped <- s.Stop(context.Background()) }()
		moveWaitFor(t, "the stop asked", func() bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.stopRequested
		})
		release()
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}
		toldOver(t, s, sub, sink, StatusStopped)
	})
	t.Run("an old process not proven gone", func(t *testing.T) {
		s, _ := movable(t, 4101)
		sub, sink := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Ada", Owner: true, ViewerSocket: true})
		f := sessiontest.NewFakeProtocol()
		gone := func(context.Context, int) error { return errors.New("still there") }
		if _, err := s.SwapWay(WayProtocol, MoveStarts{Protocol: f.Start(), Gone: gone}); err != nil {
			t.Fatal(err)
		}
		toldOver(t, s, sub, sink, StatusExited)
	})
	t.Run("both starts failing", func(t *testing.T) {
		s, _ := movable(t, 0)
		sub, sink := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Ada", Owner: true, ViewerSocket: true})
		ts := &terminals{fail: errors.New("no terminal")}
		if _, err := s.SwapWay(WayProtocol, MoveStarts{Protocol: noChat, Terminal: ts.start}); err != nil {
			t.Fatal(err)
		}
		toldOver(t, s, sub, sink, StatusExited)
	})
	t.Run("a crew member's fresh move whose starts both fail", func(t *testing.T) {
		s, p := memberSession(t, false)
		draw(t, s, p, claudePromptRow(""))
		sub, sink := attachAs(t, s, AttachOptions{Role: RoleView, Name: "Ada"})
		ts := &terminals{fail: errors.New("no terminal")}
		if err := s.MoveFresh(MoveStarts{Protocol: noChat, Terminal: ts.start, Gone: GroupGone}); !errors.Is(err, ErrMoveEnded) {
			t.Fatalf("MoveFresh = %v, want the session ended", err)
		}
		toldOver(t, s, sub, sink, StatusExited)
	})
}

// toldOver fails unless the move s made has ended the session with status
// and sink was told the move's beginning, then the session's end, then the
// move's end once: one way message without moving after the one with it.
func toldOver(t *testing.T, s *Local, sub *Subscription, sink *chanSink, status Status) {
	t.Helper()
	settled(t, s)
	if got := s.Info().Status; got != status {
		t.Fatalf("status %q, want %q", got, status)
	}
	drainedOf(t, sub)
	began, ended := -1, -1
	var after []map[string]any
	for i := range sink.count() {
		fr, err := proto.Decode(sink.frame(i))
		if err != nil || fr.Type != proto.TypeControl {
			continue
		}
		var m map[string]any
		if json.Unmarshal(fr.Payload, &m) != nil {
			continue
		}
		switch {
		case m["t"] == proto.CtlStatus && m["status"] == string(status):
			ended = i
		case m["t"] != proto.CtlWay:
		case began < 0 && m["moving"] == true:
			began = i
		case began >= 0:
			if m["moving"] != nil || m["noted"] != nil {
				t.Fatalf("a way message after the move began: %v", m)
			}
			if ended < 0 {
				t.Fatalf("the move's end was told before the session's end: %v", m)
			}
			after = append(after, m)
		}
	}
	if began < 0 || ended < began {
		t.Fatalf("the move's beginning at frame %d, the session's end at %d", began, ended)
	}
	if len(after) != 1 {
		t.Fatalf("%d way messages told the move over, want 1: %v", len(after), after)
	}
}
