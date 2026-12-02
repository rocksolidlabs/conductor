package hostagent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A viewer's ask for the terminal's state reaches the session over every
// way a hello comes to a host: its data channel and the switchyard's relay.
// A hello that asks is written the state; one that does not is sent what it
// was before, its welcome saying nothing of a replay. The host's own
// terminal does not ask.

func stateAsk(lines int) *proto.StateAsk {
	return &proto.StateAsk{Format: proto.StateFormat, Lines: &lines}
}

// modelLocal is a session that keeps a model, as a host's does, on a fake
// terminal that has printed words, ended at the test's end.
func modelLocal(t *testing.T, id string) *session.Local {
	t.Helper()
	p := sessiontest.NewFakeProc()
	l := session.NewLocal(session.Info{ID: id, Name: "t", Kind: session.KindServer, Cwd: t.TempDir(), Status: session.StatusRunning, Cols: 80, Rows: 24},
		p, session.Options{Transport: proto.TransportWS, Log: discardLog, Model: true})
	t.Cleanup(func() {
		_ = l.Stop(context.Background())
		p.End(0)
	})
	if err := p.Print("\x1b[1;32mwords the program printed\x1b[0m\r\n"); err != nil {
		t.Fatal(err)
	}
	// The ring and the model hold the words once the pump has marked the
	// output's time, which it does after both took the chunk.
	deadline := time.Now().Add(10 * time.Second)
	for l.LastOutputAt().IsZero() {
		if time.Now().After(deadline) {
			t.Fatal("the session never took the words")
		}
		time.Sleep(time.Millisecond)
	}
	return l
}

func TestAHelloThatAsksOverTheDataChannelIsWrittenTheState(t *testing.T) {
	local := modelLocal(t, "s")
	out := make(chan any, 64)
	a := &agent{opts: Options{}, local: local, peers: map[string]*peer{}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	a.sendHook = func(v any) { out <- v }
	p := newPeer(a, "0123456789abcdef", session.RoleControl, "", "", true)
	if err := p.startWebRTC(nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	dc, frames := loopbackViewer(t, p, out)
	if err := dc.Send(proto.MustControl(proto.Hello{T: proto.CtlHello, Proto: 1, Cols: 80, Rows: 24, State: stateAsk(5000)})); err != nil {
		t.Fatal(err)
	}
	next := func() proto.Frame {
		t.Helper()
		select {
		case raw := <-frames:
			f, err := proto.Decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			return f
		case <-time.After(10 * time.Second):
			t.Fatal("timeout waiting for a frame")
		}
		return proto.Frame{}
	}
	var w proto.Welcome
	if f := next(); f.Type != proto.TypeControl || json.Unmarshal(f.Payload, &w) != nil || w.T != proto.CtlWelcome || w.Replay != proto.ReplayState {
		t.Fatalf("the welcome %q", f.Payload)
	}
	var state []byte
	for {
		f := next()
		if f.Type == proto.TypeScrollback {
			state = append(state, f.Payload...)
			continue
		}
		if t2, _ := proto.ParseHeader(f.Payload); f.Type == proto.TypeControl && t2 == proto.CtlReady {
			break
		}
	}
	if !bytes.Contains(state, []byte("words the program printed")) {
		t.Fatalf("the state %q", state)
	}
}

func TestARelayedHelloThatAsksIsWrittenTheState(t *testing.T) {
	y := newStubYard(t)
	local := modelLocal(t, "local-state")
	if _, err := publish(t, y, local); err != nil {
		t.Fatal(err)
	}
	<-y.reg
	<-y.conn
	welcomeOf := func(id string, hello proto.Hello) (map[string]any, []byte) {
		t.Helper()
		y.send(proto.ViewerJoin{T: proto.HostViewerJoin, ViewerID: id, Role: string(session.RoleView), LinkID: "link-1"})
		y.send(proto.ViewerRef{T: proto.HostRelayStart, ViewerID: id})
		y.relay(id, proto.MustControl(hello))
		welcome := relayedJSON(y.wait("the welcome", func(m yardMsg) bool { return m.viewer == id && controlT(m) == proto.CtlWelcome }))
		var replay []byte
		y.wait("the ready", func(m yardMsg) bool {
			if m.viewer == id && m.inner.Type == proto.TypeScrollback {
				replay = append(replay, m.inner.Payload...)
			}
			return m.viewer == id && controlT(m) == proto.CtlReady
		})
		return welcome, replay
	}
	w, state := welcomeOf("guestrelay000031", proto.Hello{T: proto.CtlHello, Proto: proto.ProtoVersion, Name: "Priya", State: stateAsk(1000)})
	if w["replay"] != proto.ReplayState || !bytes.Contains(state, []byte("words the program printed")) {
		t.Fatalf("an asking viewer's welcome %v, state %q", w, state)
	}
	w, raw := welcomeOf("guestrelay000032", proto.Hello{T: proto.CtlHello, Proto: proto.ProtoVersion, Name: "Priya"})
	if _, said := w["replay"]; said || string(raw) != "\x1b[1;32mwords the program printed\x1b[0m\r\n" {
		t.Fatalf("a viewer that did not ask: welcome %v, replay %q", w, raw)
	}
}

// The host's own terminal does not ask for the state: it is sent the raw
// replay, as it was.
func TestTheHostsOwnTerminalDoesNotAsk(t *testing.T) {
	if o := localTerminal(80, 24); o.State != nil {
		t.Fatalf("the host's own terminal asks %+v", o.State)
	}
}
