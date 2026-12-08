package api

import (
	"context"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// notSignedIn is a driver's Read error that sends a chat back to its
// terminal, as Claude Code's not-signed-in error does.
type notSignedIn struct{}

func (notSignedIn) Error() string        { return "The agent is not signed in; sign in from its terminal." }
func (notSignedIn) BackToTerminal() bool { return true }

// A chat that goes back to its terminal by itself finds a viewer's line
// written to the agent and not acknowledged, and another queued behind it:
// over the socket the written one's word is unconfirmed (the agent may
// have it), the queued one's moving (nothing of it was written).
func TestAMovesWordForAWrittenSubmitIsUnconfirmedOverTheSocket(t *testing.T) {
	e := newTestEnv(t, nil)
	p := sessiontest.NewFakeProc()
	l := session.NewLocal(session.Info{ID: session.NewID(), Name: "chat", Kind: session.KindServer, Cwd: t.TempDir(), Status: session.StatusRunning, Cols: 80, Rows: 24,
		AgentSession: &session.AgentSession{ID: "conv-move-word", Resumable: true}}, p, session.Options{ScrollbackBytes: 4096, Transport: proto.TransportWS})
	if err := e.srv.registry.Add(l); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = l.Stop(context.Background())
		e.srv.registry.Remove(l.Info().ID)
		p.End(0)
	})
	id := l.Info().ID
	f := sessiontest.NewFakeProtocol()
	f.ProtocolName, f.IsVerbatim = "claude-stream-json", true
	terminal := func(context.Context, string, uint16, uint16) (session.Process, error) {
		return sessiontest.NewFakeProc(), nil
	}
	// The session comes into its chat by a move, as a person's press does: its way back is there.
	l.SetAttention(session.AttentionDone, "a turn of its own", session.SourceAPI)
	if _, err := l.SwapWay(session.WayProtocol, session.MoveStarts{Protocol: f.Start(), Terminal: terminal, Gone: session.GroupGone}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for (l.Way() != session.WayProtocol || l.Moving()) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if l.Way() != session.WayProtocol {
		t.Fatalf("never in its chat: %s", l.Way())
	}
	op := dialViewer(t, e, id, adminToken)
	helloChat(op, ^uint64(0))
	op.until("ready", controlOf(proto.CtlReady), nil)
	op.send(proto.MustControl(proto.Submit{T: proto.CtlSubmit, Text: "first", ReqID: "w1"}))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !f.Await(ctx, func(c []string) bool { return sessiontest.Count(c, "send") >= 1 }) {
		t.Fatalf("no write: %v", f.Calls())
	}
	op.send(proto.MustControl(proto.Submit{T: proto.CtlSubmit, Text: "second", ReqID: "q1"}))
	op.until("the second entry", func(c chatFrame) bool { return promptSeqOf(c, "second") > 0 }, nil)
	// The agent says it is not signed in: the chat goes back to its terminal.
	f.Fail(notSignedIn{})
	words := map[string]any{}
	for len(words) < 2 {
		c := op.until("a word", func(c chatFrame) bool { return c.names("w1") || c.names("q1") }, nil)
		words[c.m["requestId"].(string)] = c.m["code"]
	}
	if words["w1"] != proto.ErrCodeUnconfirmed || words["q1"] != proto.ErrCodeMoving {
		t.Fatalf("the words %v", words)
	}
	if n := sessiontest.Count(f.Calls(), "send"); n != 1 {
		t.Fatalf("%d writes", n)
	}
}
