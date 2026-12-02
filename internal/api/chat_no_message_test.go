package api

import (
	"context"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// operatorOnlyChat is a chat session whose driver takes the operator's own
// chat connection's lines alone, as Codex's does.
func operatorOnlyChat(t *testing.T, e *testEnv) (string, *sessiontest.FakeProtocol) {
	t.Helper()
	p := sessiontest.NewFakeProc()
	l := session.NewLocal(session.Info{ID: session.NewID(), Name: "chat", Kind: session.KindServer, Cwd: t.TempDir(), Status: session.StatusRunning, Cols: 80, Rows: 24},
		p, session.Options{ScrollbackBytes: 4096, Transport: proto.TransportWS})
	if err := e.srv.registry.Add(l); err != nil {
		t.Fatal(err)
	}
	f := sessiontest.NewFakeProtocol()
	f.ProtocolName, f.IsOperatorOnly = "codex-app-server", true
	if err := sessiontest.EnterProtocol(l, f.Start()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = l.Stop(context.Background())
		e.srv.registry.Remove(l.Info().ID)
		p.End(0)
	})
	return l.Info().ID, f
}

// Over the server's own viewer socket, on a chat of the operator's lines
// alone: the workbench token's window (the desktop app, a browser at the
// server's own address) and an identity provider's principal holding admin
// are not told they cannot message it, and their line goes; a control
// link's viewer is told (the welcome's noMessage) and its line is refused
// in the refusal's words, nothing written.
func TestNoMessageOverTheSocket(t *testing.T) {
	e := providerEnv(t, nil, newTurningIdentity())
	id, f := operatorOnlyChat(t, e)
	_, control, err := e.srv.links.Create(id, session.RoleControl, "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for i, tok := range []string{adminToken, watchToken} {
		op := dialViewer(t, e, id, tok)
		helloChat(op, ^uint64(0))
		if w := op.until("the welcome", controlOf(proto.CtlWelcome), nil); w.m["noMessage"] != nil || w.m["permissionAnswer"] != true {
			t.Fatalf("the operator's welcome (%d): %v", i, w.m)
		}
		op.until("ready", controlOf(proto.CtlReady), nil)
		op.send(proto.MustControl(proto.Submit{T: proto.CtlSubmit, Text: "hello", ReqID: "o1"}))
		if !f.Await(ctx, func(c []string) bool { return sessiontest.Count(c, "send") >= i+1 }) {
			t.Fatalf("the operator's line (%d) was not written: %v", i, f.Calls())
		}
		f.Accepted(f.Sent()[i].Ref)
		f.TurnStarted("")
		f.TurnEnded("done", session.Usage{})
	}
	link := dialViewer(t, e, id, control)
	helloChat(link, ^uint64(0))
	if w := link.until("a control link's welcome", controlOf(proto.CtlWelcome), nil); w.m["noMessage"] != true {
		t.Fatalf("a control link's welcome %v", w.m)
	}
	link.until("ready", controlOf(proto.CtlReady), nil)
	link.send(proto.MustControl(proto.Submit{T: proto.CtlSubmit, Text: "hello", ReqID: "l1"}))
	if c := link.until("the refusal", func(c chatFrame) bool { return c.names("l1") }, nil); c.m["code"] != proto.ErrCodeNotSent || c.m["message"] != session.OperatorOnlyWords {
		t.Fatalf("a control link's line: %v", c.m)
	}
	if n := sessiontest.Count(f.Calls(), "send"); n != 2 {
		t.Fatalf("%d writes", n)
	}
}

// A post for the agent from a window whose lines cannot reach the chat: the
// post is kept in the people's chat, and its send to the agent is refused
// to its sender in the product's own sentence, naming the kept message,
// nothing written to the chat.
func TestAPostForTheAgentFromAWindowThatCannotMessageIsToldWhy(t *testing.T) {
	e := providerEnv(t, nil, newTurningIdentity())
	id, f := operatorOnlyChat(t, e)
	_, control, err := e.srv.links.Create(id, session.RoleControl, "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	link := dialViewer(t, e, id, control)
	helloChat(link, ^uint64(0))
	link.until("a control link's welcome", controlOf(proto.CtlWelcome), nil)
	link.until("ready", controlOf(proto.CtlReady), nil)
	link.send(proto.MustControl(proto.ChatPost{T: proto.CtlChat, Text: "Reply with the single word pelicane.", Nonce: "n1", To: proto.ChatToAgent}))
	kept := link.until("the post kept", func(c chatFrame) bool { return c.m["t"] == proto.CtlChat && c.m["nonce"] == "n1" }, nil)
	ref, _ := kept.m["id"].(string)
	if ref == "" {
		t.Fatalf("the kept post %v", kept.m)
	}
	if c := link.until("the refusal", func(c chatFrame) bool { return c.names(ref) }, nil); c.m["code"] != proto.ErrCodeNotSent || c.m["message"] != session.OperatorOnlyLine {
		t.Fatalf("the send's refusal: %v", c.m)
	}
	if n := sessiontest.Count(f.Calls(), "send"); n != 0 {
		t.Fatalf("%d writes", n)
	}
}
