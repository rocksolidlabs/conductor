package api

import (
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// promptSeqOf is the seq of the prompt entry with text in a TRANSCRIPT
// entry frame, 0 for any other frame.
func promptSeqOf(c chatFrame, text string) uint64 {
	if c.typ != proto.TypeTranscript || c.m == nil || c.m["t"] != proto.TranscriptEntryT {
		return 0
	}
	e, _ := c.m["entry"].(map[string]any)
	if e == nil || e["kind"] != session.EntryPrompt || e["text"] != text {
		return 0
	}
	seq, _ := e["seq"].(float64)
	return uint64(seq)
}

// isEntryWord says c is a submit_entry.
func isEntryWord(c chatFrame) bool { return controlOf(proto.CtlSubmitEntry)(c) }

// A submit asking wantEntry over real sockets: the owner's welcome says
// submitEntry; the sender alone is told submit_entry naming its request
// and its entry's seq, before the entry's own frame on its connection, and
// beside the request's own word; a second viewer is never told; a submit
// not asking, and one refused, are told nothing.
func TestASubmitIsToldItsEntryOverTheSocket(t *testing.T) {
	e := newTestEnv(t, nil)
	id, _, _ := markedChat(t, e)
	_, control, err := e.srv.links.Create(id, session.RoleControl, "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	op := dialViewer(t, e, id, adminToken)
	helloChat(op, ^uint64(0))
	if w := op.until("the operator's welcome", controlOf(proto.CtlWelcome), nil); w.m["submitEntry"] != true {
		t.Fatalf("the welcome %v", w.m)
	}
	op.until("ready", controlOf(proto.CtlReady), nil)
	other := dialViewer(t, e, id, adminToken)
	helloChat(other, ^uint64(0))
	other.until("ready", controlOf(proto.CtlReady), nil)

	op.send(proto.MustControl(proto.Submit{T: proto.CtlSubmit, Text: "Add a route", ReqID: "s1", WantEntry: true}))
	w := op.until("its word", isEntryWord, func(c chatFrame) bool { return promptSeqOf(c, "Add a route") > 0 })
	seq := uint64(w.m["seq"].(float64))
	if w.m["reqId"] != "s1" || seq == 0 {
		t.Fatalf("the word %v", w.m)
	}
	op.until("its entry, after the word", func(c chatFrame) bool { return promptSeqOf(c, "Add a route") == seq }, nil)
	// The second viewer has the entry, and no word: what it is sent after
	// its own pong was queued after anything the submit queued to it.
	other.until("the entry", func(c chatFrame) bool { return promptSeqOf(c, "Add a route") == seq }, isEntryWord)
	other.send(proto.MustControl(proto.Ping{T: proto.CtlPing, TS: 1}))
	other.until("its pong", controlOf(proto.CtlPong), isEntryWord)

	// Not asking: no word.
	op.send(proto.MustControl(proto.Submit{T: proto.CtlSubmit, Text: "And a test", ReqID: "s2"}))
	op.until("the second entry", func(c chatFrame) bool { return promptSeqOf(c, "And a test") > 0 }, isEntryWord)
	op.send(proto.MustControl(proto.Ping{T: proto.CtlPing, TS: 2}))
	op.until("the pong", controlOf(proto.CtlPong), isEntryWord)

	// Refused (a control link asking for the word, not_sent): no word.
	link := dialViewer(t, e, id, control)
	helloChat(link, ^uint64(0))
	link.until("ready", controlOf(proto.CtlReady), nil)
	link.send(proto.MustControl(proto.Submit{T: proto.CtlSubmit, Text: "/compact", ReqID: "l1", Expand: true, WantEntry: true}))
	if c := link.until("the refusal", func(c chatFrame) bool { return c.names("l1") }, isEntryWord); c.m["code"] != proto.ErrCodeNotSent {
		t.Fatalf("the link's refusal %v", c.m)
	}
	link.send(proto.MustControl(proto.Ping{T: proto.CtlPing, TS: 3}))
	link.until("the pong", controlOf(proto.CtlPong), isEntryWord)
}
