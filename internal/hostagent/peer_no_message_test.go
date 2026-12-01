package hostagent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// Through the host link, on a chat of the operator's own lines alone (a
// Codex chat's): the owner's own window from the owner's own server, and a
// window through a switchyard, are told their lines cannot reach the chat
// (the welcome's noMessage), and their line is refused in the refusal's
// words, nothing written. Only the server's own
// viewer socket's operator connection may message it.
func TestAPeerIsToldItCannotMessageAChatOfTheOperatorsLinesAlone(t *testing.T) {
	t.Run("the owner's window from the owner's own server", func(t *testing.T) { peerToldNoMessage(t, false) })
	t.Run("a window through a switchyard", func(t *testing.T) { peerToldNoMessage(t, true) })
}

func peerToldNoMessage(t *testing.T, switchyard bool) {
	a, s, _, viewer := relayCredHost(t)
	a.opts.ServerIsOwners, a.opts.Switchyard = true, switchyard
	a.transcript.Store(true)
	f := sessiontest.NewFakeProtocol()
	f.ProtocolName, f.IsOperatorOnly = "codex-app-server", true
	if err := sessiontest.EnterProtocol(a.local, f.Start()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.local.Stop(context.Background()) })
	const id = "0123456789abcdef"
	p := viewer(id, "")
	if p.owner == switchyard {
		t.Fatalf("the viewer with no link is the owner's window: %v, through a switchyard: %v", p.owner, switchyard)
	}
	welcome := relayedTo(t, s, id, func(f proto.Frame) bool {
		var m map[string]any
		return f.Type == proto.TypeControl && json.Unmarshal(f.Payload, &m) == nil && m["t"] == proto.CtlWelcome
	})
	var w map[string]any
	if err := json.Unmarshal(welcome.Payload, &w); err != nil || w["way"] != session.WayProtocol || w["noMessage"] != true {
		t.Fatalf("the peer's welcome %v (%v)", w, err)
	}
	p.handleFrame(proto.Frame{Type: proto.TypeControl, Payload: []byte(`{"t":"submit","text":"hello","reqId":"p1"}`)})
	refusal := relayedTo(t, s, id, func(f proto.Frame) bool {
		var m map[string]any
		return f.Type == proto.TypeControl && json.Unmarshal(f.Payload, &m) == nil && m["requestId"] == "p1"
	})
	var r map[string]any
	_ = json.Unmarshal(refusal.Payload, &r)
	if r["t"] != proto.CtlError || r["code"] != proto.ErrCodeNotSent || r["message"] != session.OperatorOnlyWords {
		t.Fatalf("the peer's line: %v", r)
	}
	if n := len(f.Sent()); n != 0 {
		t.Fatalf("written %+v", f.Sent())
	}
}
