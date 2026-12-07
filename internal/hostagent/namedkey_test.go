package hostagent

import (
	"fmt"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A key message (proto.Key) from a viewer goes on its keys queue with its
// keystrokes: written in the order sent, while the frames after it go on
// being handled; one past its bounds is refused, nothing queued.
func TestAViewersNamedKeyIsWrittenInItsTurn(t *testing.T) {
	v := newSubmitViewer(t, 10*time.Millisecond)
	v.hold()
	v.key("a")
	v.send(proto.Key{T: proto.CtlKey, Key: proto.KeyEscape})
	v.key("b")
	for _, m := range v.sync() {
		if m["t"] == proto.CtlError {
			t.Fatalf("error %v", m)
		}
	}
	want := []string{"a", "\x1b", "b"}
	if typed := v.typed(v.release(), len(want)); fmt.Sprint(typed) != fmt.Sprint(want) {
		t.Fatalf("typed %q, want %q", typed, want)
	}
	v.send(proto.Key{T: proto.CtlKey, Key: "tab"})
	bad := false
	for _, m := range v.sync() {
		bad = bad || m["t"] == proto.CtlError && m["code"] == proto.ErrCodeBadFrame
	}
	if !bad {
		t.Fatal("a key past its bounds was not refused")
	}
}

// A view-only viewer's key message is refused on the frame loop and never
// queued.
func TestAViewOnlyViewersNamedKeyIsRefused(t *testing.T) {
	proc := sessiontest.NewFakeProc()
	local := session.NewLocal(session.Info{ID: "s", Cwd: t.TempDir(), Cols: 80, Rows: 24}, proc, session.Options{Log: discardLog})
	t.Cleanup(func() { proc.End(0) })
	a := &agent{opts: Options{}, local: local, peers: map[string]*peer{}, log: discardLog}
	p := newPeer(a, "0123456789abcdef", session.RoleView, "", "", false)
	frames := make(chan []byte, 64)
	sub, err := local.AttachWith(session.AttachOptions{ID: p.id, Role: session.RoleView, Name: "guest"}, sinkFunc(func(f []byte) { frames <- f }))
	if err != nil {
		t.Fatal(err)
	}
	p.sub = sub
	t.Cleanup(p.close)
	p.handleFrame(proto.Frame{Type: proto.TypeControl, Payload: proto.MustControl(proto.Key{T: proto.CtlKey, Key: proto.KeyEscape})[1:]})
	untilControl(t, frames, func(m map[string]any) bool { return m["t"] == proto.CtlError && m["code"] == proto.ErrCodeReadOnly })
	p.keys.mu.Lock()
	running := p.keys.running
	p.keys.mu.Unlock()
	if running {
		t.Fatal("a view-only viewer's key was queued")
	}
	select {
	case b := <-proc.Input:
		t.Fatalf("written %q", b)
	case <-time.After(100 * time.Millisecond):
	}
}
