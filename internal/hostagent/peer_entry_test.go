package hostagent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// Through the host link a viewer's submit asking wantEntry is passed on as
// it came: the peer alone is told submit_entry naming its request and its
// entry's seq, after the entry's own frame; the owner's welcome says
// submitEntry. A submit not asking is told nothing of its entry.
func TestAPeersSubmitIsToldItsEntry(t *testing.T) {
	a, s, _, viewer := relayCredHost(t)
	a.opts.ServerIsOwners = true
	a.transcript.Store(true)
	f := sessiontest.NewFakeProtocol()
	f.ProtocolName, f.IsVerbatim = "claude-stream-json", true
	if err := sessiontest.EnterProtocol(a.local, f.Start()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.local.Stop(context.Background()) })
	const id = "0123456789abcdef"
	p := viewer(id, "")
	control := func(f proto.Frame) map[string]any {
		var m map[string]any
		if f.Type != proto.TypeControl || json.Unmarshal(f.Payload, &m) != nil {
			return nil
		}
		return m
	}
	welcome := relayedTo(t, s, id, func(f proto.Frame) bool { return control(f)["t"] == proto.CtlWelcome })
	if control(welcome)["submitEntry"] != true {
		t.Fatalf("the peer's welcome %s", welcome.Payload)
	}
	promptSeq := func(f proto.Frame, text string) uint64 {
		var m struct {
			T     string `json:"t"`
			Entry struct {
				Seq  uint64 `json:"seq"`
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"entry"`
		}
		if f.Type != proto.TypeTranscript || json.Unmarshal(f.Payload, &m) != nil || m.T != proto.TranscriptEntryT || m.Entry.Kind != session.EntryPrompt || m.Entry.Text != text {
			return 0
		}
		return m.Entry.Seq
	}
	p.handleFrame(proto.Frame{Type: proto.TypeControl, Payload: []byte(`{"t":"submit","text":"Add a route","reqId":"p1","wantEntry":true}`)})
	first := relayedTo(t, s, id, func(f proto.Frame) bool {
		return promptSeq(f, "Add a route") > 0 || control(f)["t"] == proto.CtlSubmitEntry
	})
	seq := promptSeq(first, "Add a route")
	if seq == 0 {
		t.Fatalf("the word came before its entry: %s", first.Payload)
	}
	word := relayedTo(t, s, id, func(f proto.Frame) bool { return control(f)["t"] == proto.CtlSubmitEntry })
	if m := control(word); m["reqId"] != "p1" || uint64(m["seq"].(float64)) != seq {
		t.Fatalf("the word %v for the entry %d", m, seq)
	}
	// Not asking: its entry comes, and its pong after it with no word between.
	p.handleFrame(proto.Frame{Type: proto.TypeControl, Payload: []byte(`{"t":"submit","text":"And a test","reqId":"p2"}`)})
	relayedTo(t, s, id, func(f proto.Frame) bool {
		if control(f)["t"] == proto.CtlSubmitEntry {
			t.Fatalf("a submit not asking was told %s", f.Payload)
		}
		return promptSeq(f, "And a test") > 0
	})
	p.handleFrame(proto.Frame{Type: proto.TypeControl, Payload: []byte(`{"t":"ping","ts":5}`)})
	relayedTo(t, s, id, func(f proto.Frame) bool {
		if control(f)["t"] == proto.CtlSubmitEntry {
			t.Fatalf("a submit not asking was told %s", f.Payload)
		}
		return control(f)["t"] == proto.CtlPong
	})
}
