package hostagent

import (
	"encoding/json"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// relayedControl is the next control message of type typ s gets relayed
// to viewer id.
func relayedControl(t *testing.T, s *heldServer, id, typ string, into any) {
	t.Helper()
	relayedTo(t, s, id, func(f proto.Frame) bool {
		if f.Type != proto.TypeControl {
			return false
		}
		var m struct {
			T string `json:"t"`
		}
		if json.Unmarshal(f.Payload, &m) != nil || m.T != typ {
			return false
		}
		if err := json.Unmarshal(f.Payload, into); err != nil {
			t.Fatal(err)
		}
		return true
	})
}

// A published server session's viewers through the host link hold the
// owner's fresh fact (issue 1282): each is welcomed with it, and when one
// of them writes first, the other is told by a fresh message, relayed as
// it was sent, that it ended.
func TestTheFreshFactReachesAViewerThroughTheHostLink(t *testing.T) {
	s, c, pc := dialHeld(t, 0)
	close(s.read)
	proc := sessiontest.NewFakeProc()
	opts := editOpts()
	opts.FreshChat = true
	local := session.NewLocal(session.Info{ID: "s", Kind: session.KindServer, Cwd: t.TempDir(), Cols: 80, Rows: 24}, proc, opts)
	t.Cleanup(func() { proc.End(0) })
	a := &agent{opts: Options{RelayOnly: true}, local: local, peers: map[string]*peer{}, log: discardLog}
	a.sessID = "s"
	w := a.useConn(c, pc)
	t.Cleanup(w.stop)
	heardFromServer(t, a)
	t.Cleanup(a.closeAllPeers)
	attach := func(id, linkID string) *peer {
		t.Helper()
		a.addPeer(id, session.RoleControl, linkID, "guest")
		p := a.peer(id)
		p.startRelay()
		p.attach(proto.Hello{T: proto.CtlHello, Proto: proto.ProtoVersion, Cols: 80, Rows: 24}, nil)
		var welcome proto.Welcome
		relayedControl(t, s, id, proto.CtlWelcome, &welcome)
		if !welcome.Fresh {
			t.Fatalf("%s's welcome: %+v", id, welcome)
		}
		return p
	}
	guest := attach("guest01234567890", "l1")
	owner := attach("owner01234567890", "")
	guest.handleFrame(proto.Frame{Type: proto.TypeInput, Payload: []byte("b")})
	var told proto.FreshMsg
	relayedControl(t, s, owner.id, proto.CtlFresh, &told)
	if told.Fresh || !told.Valid() {
		t.Fatalf("the fresh message the owner's viewer was relayed: %+v", told)
	}
}
